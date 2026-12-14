package peoplenodes

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/nodes/service"
)

// The Gmail side of people.import_gmail_contacts: list the messages a search
// selects and read only their From and Date headers (format=metadata), never
// a body.

const (
	// gmailImportPage is the most message ids one list call returns.
	gmailImportPage = 500
	// gmailImportWorkers is how many message headers are read at once: well
	// inside Gmail's per-user quota (about 50 metadata reads a second).
	gmailImportWorkers = 4
	// gmailImportAttempts is how often a read is tried when Gmail answers
	// 429 or 5xx.
	gmailImportAttempts = 3
)

// gmailImportBase is the Gmail REST base the import talks to; tests point it
// at an httptest server.
var gmailImportBase = service.GmailAPIBase

// gmailImportRetryDelay is the wait before the n-th retry (n from 1).
var gmailImportRetryDelay = func(n int) time.Duration { return time.Duration(n) * time.Second }

// gmailClient reads one account's mail with its access token.
type gmailClient struct {
	base, token string
}

// get reads base+path, retrying a 429 or 5xx answer a few times.
func (c gmailClient) get(ctx context.Context, path string) (map[string]interface{}, error) {
	var err error
	for attempt := 1; ; attempt++ {
		var data map[string]interface{}
		data, err = service.GmailRequest(ctx, "GET", c.base+path, c.token, nil)
		if err == nil {
			return data, nil
		}
		var httpErr *service.GmailHTTPError
		retry := errors.As(err, &httpErr) && (httpErr.Status == 429 || httpErr.Status >= 500)
		if !retry || attempt >= gmailImportAttempts {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(gmailImportRetryDelay(attempt)):
		}
	}
}

// selfAddress is the account's own address (users.getProfile).
func (c gmailClient) selfAddress(ctx context.Context) (string, error) {
	data, err := c.get(ctx, "/profile")
	if err != nil {
		return "", err
	}
	addr, _ := data["emailAddress"].(string)
	return addr, nil
}

// labelID resolves a label given by id or by name (case-insensitive) to its id.
func (c gmailClient) labelID(ctx context.Context, label string) (string, error) {
	data, err := c.get(ctx, "/labels")
	if err != nil {
		return "", err
	}
	labels, _ := data["labels"].([]interface{})
	byName := ""
	for _, l := range labels {
		lm, _ := l.(map[string]interface{})
		id, _ := lm["id"].(string)
		name, _ := lm["name"].(string)
		if id == label {
			return id, nil
		}
		if byName == "" && strings.EqualFold(name, label) {
			byName = id
		}
	}
	if byName == "" {
		return "", fmt.Errorf("label %q not found in this Gmail account", label)
	}
	return byName, nil
}

// gmailRef is one listed message.
type gmailRef struct {
	ID, ThreadID string
}

// listMessages lists up to max messages matching query and labelID, newest
// first, following nextPageToken.
func (c gmailClient) listMessages(ctx context.Context, query, labelID string, max int) ([]gmailRef, error) {
	var refs []gmailRef
	pageToken := ""
	for len(refs) < max {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v := url.Values{}
		v.Set("maxResults", strconv.Itoa(min(gmailImportPage, max-len(refs))))
		if query != "" {
			v.Set("q", query)
		}
		if labelID != "" {
			v.Set("labelIds", labelID)
		}
		if pageToken != "" {
			v.Set("pageToken", pageToken)
		}
		data, err := c.get(ctx, "/messages?"+v.Encode())
		if err != nil {
			return nil, fmt.Errorf("listing messages: %w", err)
		}
		msgs, _ := data["messages"].([]interface{})
		for _, m := range msgs {
			mm, _ := m.(map[string]interface{})
			id, _ := mm["id"].(string)
			thread, _ := mm["threadId"].(string)
			if id != "" && len(refs) < max {
				refs = append(refs, gmailRef{ID: id, ThreadID: thread})
			}
		}
		pageToken, _ = data["nextPageToken"].(string)
		if pageToken == "" || len(msgs) == 0 {
			break
		}
	}
	return refs, nil
}

// gmailHeaders is what the import reads of one message.
type gmailHeaders struct {
	ThreadID string
	From     string
	At       time.Time
}

// readHeaders reads the From and Date headers of each listed message, a few
// at a time; the first error (or cancellation) stops the rest.
func (c gmailClient) readHeaders(ctx context.Context, refs []gmailRef) ([]gmailHeaders, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([]gmailHeaders, len(refs))
	jobs := make(chan int)
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	for w := 0; w < gmailImportWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				h, err := c.readMessage(ctx, refs[i])
				if err != nil {
					once.Do(func() { firstErr = err; cancel() })
					continue
				}
				out[i] = h
			}
		}()
	}
feed:
	for i := range refs {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (c gmailClient) readMessage(ctx context.Context, ref gmailRef) (gmailHeaders, error) {
	v := url.Values{}
	v.Set("format", "metadata")
	v.Add("metadataHeaders", "From")
	v.Add("metadataHeaders", "Date")
	data, err := c.get(ctx, "/messages/"+url.PathEscape(ref.ID)+"?"+v.Encode())
	if err != nil {
		return gmailHeaders{}, fmt.Errorf("reading message %s: %w", ref.ID, err)
	}
	payload, _ := data["payload"].(map[string]interface{})
	h := gmailHeaders{ThreadID: ref.ThreadID, From: service.GmailHeaderValue(payload, "From")}
	if t, _ := data["threadId"].(string); t != "" {
		h.ThreadID = t
	}
	// internalDate (epoch ms) is when Gmail received it; the Date header is
	// what the sender wrote, used only when internalDate is missing.
	if ms, err := strconv.ParseInt(fmt.Sprint(data["internalDate"]), 10, 64); err == nil && ms > 0 {
		h.At = time.UnixMilli(ms).UTC()
	} else if d, err := mail.ParseDate(service.GmailHeaderValue(payload, "Date")); err == nil {
		h.At = d.UTC()
	}
	return h, nil
}

// parseFrom splits a From header into display name and address.
func parseFrom(from string) (name, addr string) {
	if a, err := mail.ParseAddress(from); err == nil {
		return strings.TrimSpace(a.Name), a.Address
	}
	return "", service.GmailBareAddress(from)
}

// automatedLocalParts are mailbox names that send mail no person answers:
// they are skipped rather than made into contacts. Kept short on purpose;
// a "noreply"/"no-reply" prefix (noreply-billing@) counts too.
var automatedLocalParts = map[string]bool{
	"noreply":       true,
	"no-reply":      true,
	"no_reply":      true,
	"donotreply":    true,
	"do-not-reply":  true,
	"mailer-daemon": true,
	"postmaster":    true,
	"notifications": true,
	"notification":  true,
}

// isAutomatedSender reports whether a normalized address is an automated
// sender (automatedLocalParts).
func isAutomatedSender(addr string) bool {
	local, _, ok := strings.Cut(addr, "@")
	if !ok {
		return false
	}
	local, _, _ = strings.Cut(local, "+")
	return automatedLocalParts[local] || strings.HasPrefix(local, "noreply") || strings.HasPrefix(local, "no-reply")
}
