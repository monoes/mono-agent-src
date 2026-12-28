package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/credhttp"
	"github.com/monoes/mono-agent/internal/workflow"
)

// httpClient is a package-level HTTP client with a 60-second timeout. Its
// requests carry the connection's token, so a redirect elsewhere gets none
// of it (credhttp).
var httpClient = credhttp.Client(&http.Client{Timeout: 60 * time.Second})

// transferHTTPClient is a package-level HTTP client for bulk uploads and
// downloads (YouTube, Google Drive). It intentionally omits Client.Timeout so
// transfers taking longer than 60 seconds can finish; connect, TLS handshake,
// and response-header timeouts still bound stalled connections, and callers
// cancel via ctx. Like httpClient, redirects drop Authorization via credhttp.
var transferHTTPClient = credhttp.Client(&http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
})

const maxResumableUploadAttempts = 5

// parseResumableRange parses a Google resumable-upload Range response header
// (e.g. "bytes=0-1048575") and returns the next byte offset to send (end+1).
func parseResumableRange(hdr string) (int64, bool) {
	hdr = strings.TrimSpace(hdr)
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, false
	}
	parts := strings.SplitN(strings.TrimPrefix(hdr, "bytes="), "-", 2)
	if len(parts) != 2 {
		return 0, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < 0 {
		return 0, false
	}
	return end + 1, true
}

// googleResumableUpload performs a streamed Google API resumable upload
// (used by both YouTube Data API v3 and Google Drive API v3). It initiates
// the session with httpClient, then streams the file from disk via
// transferHTTPClient (no total timeout, bounded by ctx) and resumes via
// Content-Range queries on transient interruptions.
func googleResumableUpload(ctx context.Context, initURL, accessToken string, metadata map[string]interface{}, filePath, mimeType string) (map[string]interface{}, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	totalSize := info.Size()

	metaBody, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("marshaling metadata: %w", err)
	}

	initReq, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, bytes.NewReader(metaBody))
	if err != nil {
		return nil, fmt.Errorf("creating upload session request: %w", err)
	}
	initReq.Header.Set("Authorization", "Bearer "+accessToken)
	initReq.Header.Set("Content-Type", "application/json; charset=UTF-8")
	initReq.Header.Set("X-Upload-Content-Type", mimeType)
	initReq.Header.Set("X-Upload-Content-Length", strconv.FormatInt(totalSize, 10))

	initResp, err := httpClient.Do(initReq)
	if err != nil {
		return nil, fmt.Errorf("initiating upload session: %w", err)
	}
	initRespBody, _ := readBodyCapped(initResp.Body)
	initResp.Body.Close()
	if initResp.StatusCode < 200 || initResp.StatusCode >= 300 {
		return nil, fmt.Errorf("initiating upload session: HTTP %d: %s", initResp.StatusCode, errorBodyEcho(initRespBody))
	}
	sessionURL := initResp.Header.Get("Location")
	if sessionURL == "" {
		return nil, fmt.Errorf("upload session did not return a Location header")
	}
	if ref, err := url.Parse(sessionURL); err == nil && !ref.IsAbs() {
		sessionURL = initReq.URL.ResolveReference(ref).String()
	}

	if totalSize == 0 {
		putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURL, nil)
		if err != nil {
			return nil, fmt.Errorf("creating upload request: %w", err)
		}
		putReq.ContentLength = 0
		putReq.Header.Set("Content-Type", mimeType)
		resp, err := transferHTTPClient.Do(putReq)
		if err != nil {
			return nil, fmt.Errorf("uploading file: %w", err)
		}
		respBody, readErr := readBodyCapped(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("reading upload response: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("uploading file: HTTP %d: %s", resp.StatusCode, errorBodyEcho(respBody))
		}
		var result map[string]interface{}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parsing upload response: %w", err)
		}
		return result, nil
	}

	var offset int64
	var lastErr error
	for attempt := 0; attempt < maxResumableUploadAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		section := io.NewSectionReader(f, offset, totalSize-offset)
		putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURL, section)
		if err != nil {
			return nil, fmt.Errorf("creating upload request: %w", err)
		}
		putReq.ContentLength = totalSize - offset
		putReq.Header.Set("Content-Type", mimeType)
		putReq.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, totalSize-1, totalSize))

		var retryDelay time.Duration
		resp, err := transferHTTPClient.Do(putReq)
		if err == nil {
			respBody, readErr := readBodyCapped(resp.Body)
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				if readErr != nil {
					lastErr = fmt.Errorf("reading upload response: %w", readErr)
				} else {
					var result map[string]interface{}
					if err := json.Unmarshal(respBody, &result); err != nil {
						return nil, fmt.Errorf("parsing upload response: %w", err)
					}
					return result, nil
				}
			} else if resp.StatusCode == http.StatusPermanentRedirect {
				if next, ok := parseResumableRange(resp.Header.Get("Range")); ok && next > offset && next <= totalSize {
					offset = next
					continue
				}
				return nil, fmt.Errorf("uploading file: HTTP 308 without advancing Range header")
			} else if resp.StatusCode >= 400 && resp.StatusCode < 500 &&
				resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests {
				return nil, fmt.Errorf("uploading file: HTTP %d: %s", resp.StatusCode, errorBodyEcho(respBody))
			} else {
				retryDelay = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
				lastErr = &httpStatusError{code: resp.StatusCode, body: errorBodyEcho(respBody), retryAfter: retryDelay, prefix: "uploading file: "}
			}
		} else {
			lastErr = fmt.Errorf("uploading file: %w", sanitizeURLInErr(err))
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt == maxResumableUploadAttempts-1 {
			break
		}
		if retryDelay == 0 {
			retryDelay = time.Duration(100*(1<<attempt)) * time.Millisecond
		}
		if err := serviceRetrySleep(ctx, retryDelay); err != nil {
			return nil, err
		}

		// Query upload status to resume from the last committed byte.
		statusReq, qerr := http.NewRequestWithContext(ctx, http.MethodPut, sessionURL, nil)
		if qerr != nil {
			return nil, lastErr
		}
		statusReq.ContentLength = 0
		statusReq.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", totalSize))
		statusResp, serr := httpClient.Do(statusReq)
		if serr != nil {
			continue
		}
		sBody, _ := readBodyCapped(statusResp.Body)
		statusResp.Body.Close()
		if statusResp.StatusCode >= 200 && statusResp.StatusCode < 300 {
			var result map[string]interface{}
			if err := json.Unmarshal(sBody, &result); err != nil {
				return nil, fmt.Errorf("parsing upload response: %w", err)
			}
			return result, nil
		}
		if statusResp.StatusCode == http.StatusPermanentRedirect {
			if next, ok := parseResumableRange(statusResp.Header.Get("Range")); ok && next <= totalSize {
				offset = next
			} else {
				offset = 0
			}
			continue
		}
		if statusResp.StatusCode == http.StatusNotFound || statusResp.StatusCode == http.StatusGone {
			return nil, fmt.Errorf("upload session expired: HTTP %d: %s", statusResp.StatusCode, errorBodyEcho(sBody))
		}
	}
	return nil, lastErr
}

// Response-size caps: no service-API response body is ever read unbounded,
// and a non-2xx body echoed into an error message is capped far tighter so
// a hostile or misbehaving endpoint can't balloon memory or flood logs.
const (
	maxResponseBody  = 64 << 20 // 64 MiB cap on any response body read
	maxErrorBodyEcho = 64 << 10 // 64 KiB of a non-2xx body echoed into an error
)

// readBodyCapped reads at most maxResponseBody bytes from r.
func readBodyCapped(r io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, maxResponseBody))
}

// errorBodyEcho returns the body text for an error message, capped at
// maxErrorBodyEcho bytes with a truncation marker.
func errorBodyEcho(b []byte) string {
	if len(b) > maxErrorBodyEcho {
		return string(b[:maxErrorBodyEcho]) + fmt.Sprintf("…(%d bytes truncated)", len(b)-maxErrorBodyEcho)
	}
	return string(b)
}

// maxListPages caps every paginated list loop (Airtable offset, Notion
// has_more, Jira startAt/isLast, Linear pageInfo, HubSpot after, GitHub
// Link header) so a runaway cursor can't loop forever. When the cap hits,
// items get pagination_truncated=true so truncation is never silent.
const maxListPages = 10

// flagTruncated marks every item with pagination_truncated=true — set on
// the items a paginated list returns when the maxListPages cap stopped it
// before the source ran out of results.
func flagTruncated(items []workflow.Item) {
	for i := range items {
		if items[i].JSON == nil {
			items[i].JSON = map[string]interface{}{}
		}
		items[i].JSON["pagination_truncated"] = true
	}
}

const (
	maxServiceRetries = 2
	maxRetryAfterWait = 30 * time.Second
)

// serviceRetrySleep sleeps d or until ctx is done. Swapped in tests to keep them fast.
var serviceRetrySleep = func(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type httpStatusError struct {
	prefix     string
	code       int
	body       string
	retryAfter time.Duration
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("%sHTTP %d: %s", e.prefix, e.code, e.body)
}
func (e *httpStatusError) RetryAfter() time.Duration { return e.retryAfter }

func parseRetryAfter(hdr string, now time.Time) time.Duration {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(hdr, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		d := time.Duration(secs * float64(time.Second))
		if d > maxRetryAfterWait {
			return maxRetryAfterWait
		}
		return d
	}
	if t, err := http.ParseTime(hdr); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0
		}
		if d > maxRetryAfterWait {
			return maxRetryAfterWait
		}
		return d
	}
	return 0
}

func stripURLQueryAndUser(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[redacted-url]"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

func sanitizeURLInErr(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return &url.Error{
			Op:  urlErr.Op,
			URL: stripURLQueryAndUser(urlErr.URL),
			Err: urlErr.Err,
		}
	}
	return err
}

func isIdempotentHTTP(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// doServiceJSON executes a JSON service request with automatic 429 Retry-After
// retries (and transient 502/503/504 retries on idempotent methods), capped
// body reads, and sanitized URLs in transport errors.
func doServiceJSON(ctx context.Context, method, rawURL, token string, body interface{}) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		req, err := buildRequest(ctx, method, rawURL, token, body)
		if err != nil {
			return nil, err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			if ctx.Err() == nil && attempt < maxServiceRetries && isIdempotentHTTP(method) {
				backoff := time.Duration(250*(1<<attempt)) * time.Millisecond
				if sleepErr := serviceRetrySleep(ctx, backoff); sleepErr == nil {
					continue
				}
			}
			return nil, fmt.Errorf("HTTP %s %s: %w", method, stripURLQueryAndUser(rawURL), sanitizeURLInErr(err))
		}
		respBytes, readErr := readBodyCapped(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("reading response body: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			ra := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
			retryable := resp.StatusCode == http.StatusTooManyRequests ||
				(isIdempotentHTTP(method) && (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout))
			if retryable && attempt < maxServiceRetries {
				delay := ra
				if delay == 0 {
					delay = time.Duration(250*(1<<attempt)) * time.Millisecond
				}
				if sleepErr := serviceRetrySleep(ctx, delay); sleepErr == nil {
					continue
				}
				return nil, fmt.Errorf("HTTP %s %s: %w", method, stripURLQueryAndUser(rawURL), ctx.Err())
			}
			return nil, &httpStatusError{code: resp.StatusCode, body: errorBodyEcho(respBytes), retryAfter: ra}
		}
		return respBytes, nil
	}
}

// apiRequest makes an authenticated HTTP request and returns a parsed JSON object response.
// method: GET/POST/PUT/PATCH/DELETE
// url: full URL
// token: Bearer token (empty = no auth header added)
// body: request body (marshaled to JSON, nil = no body)
// Returns parsed response body as map[string]interface{}.
// For non-2xx responses, returns error with status code and body.
func apiRequest(ctx context.Context, method, url, token string, body interface{}) (map[string]interface{}, error) {
	respBytes, err := doServiceJSON(ctx, method, url, token, body)
	if err != nil {
		return nil, err
	}

	if len(respBytes) == 0 {
		return map[string]interface{}{}, nil
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("parsing JSON response: %w (body: %s)", err, errorBodyEcho(respBytes))
	}
	return result, nil
}

// apiRequestList is like apiRequest but returns []interface{} for array responses.
func apiRequestList(ctx context.Context, method, url, token string, body interface{}) ([]interface{}, error) {
	respBytes, err := doServiceJSON(ctx, method, url, token, body)
	if err != nil {
		return nil, err
	}

	if len(respBytes) == 0 {
		return []interface{}{}, nil
	}

	var result []interface{}
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("parsing JSON array response: %w (body: %s)", err, errorBodyEcho(respBytes))
	}
	return result, nil
}

// buildRequest creates an http.Request with optional bearer token and JSON body.
func buildRequest(ctx context.Context, method, url, token string, body interface{}) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshaling request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	return req, nil
}

// strVal safely extracts a string from a config map.
func strVal(config map[string]interface{}, key string) string {
	v, _ := config[key].(string)
	return v
}

// intVal safely extracts an int from a config map (JSON numbers are float64;
// template expressions resolve to strings).
func intVal(config map[string]interface{}, key string) int {
	return numVal(config[key])
}

// numVal safely extracts an int from a raw JSON value (JSON numbers are float64;
// template expressions resolve to strings).
func numVal(v interface{}) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	return 0
}

// boolVal safely extracts a bool from a config map (accepting bool or
// template-resolved string "true"/"false").
func boolVal(config map[string]interface{}, key string) bool {
	switch v := config[key].(type) {
	case bool:
		return v
	case string:
		if parsed, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			return parsed
		}
	}
	return false
}

// mapVal safely extracts a map from a config map.
func mapVal(config map[string]interface{}, key string) map[string]interface{} {
	v, _ := config[key].(map[string]interface{})
	return v
}

// sliceVal safely extracts a []interface{} from a config map.
func sliceVal(config map[string]interface{}, key string) []interface{} {
	v, _ := config[key].([]interface{})
	return v
}

// strSliceVal safely extracts a []string from a config map.
func strSliceVal(config map[string]interface{}, key string) []string {
	raw, ok := config[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
