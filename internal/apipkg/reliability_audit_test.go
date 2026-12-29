package apipkg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSend_Retries429WithRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var slept []time.Duration
	oldSleep := sendRetrySleep
	sendRetrySleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	defer func() { sendRetrySleep = oldSleep }()

	pkg := &Package{ID: "testpkg", BaseURL: srv.URL}
	op := &Operation{Method: http.MethodPost, Path: "/items"}
	r := &opRun{pkg: pkg, op: op, scope: Scope{}}

	resp, err := r.send(context.Background(), pageParams{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.status != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("status=%d calls=%d, want 200 and 2 calls", resp.status, calls.Load())
	}
	if len(slept) != 1 || slept[0] != 2*time.Second {
		t.Fatalf("slept=%v, want [2s]", slept)
	}
}

func TestSend_Exhausted429SurfacesRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`rate limited`))
	}))
	defer srv.Close()

	oldSleep := sendRetrySleep
	sendRetrySleep = func(context.Context, time.Duration) error { return nil }
	defer func() { sendRetrySleep = oldSleep }()

	r := &opRun{
		pkg:   &Package{ID: "testpkg", BaseURL: srv.URL},
		op:    &Operation{Method: http.MethodGet, Path: "/items"},
		scope: Scope{},
	}
	_, err := r.send(context.Background(), pageParams{})
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	var ra interface{ RetryAfter() time.Duration }
	if !errors.As(err, &ra) || ra.RetryAfter() != 5*time.Second {
		t.Fatalf("expected RetryAfter() == 5s, got err=%v", err)
	}
}

func TestSend_Retries503OnGETNotOnPOST(t *testing.T) {
	oldSleep := sendRetrySleep
	sendRetrySleep = func(context.Context, time.Duration) error { return nil }
	defer func() { sendRetrySleep = oldSleep }()

	var getCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && getCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	rGet := &opRun{pkg: &Package{ID: "p", BaseURL: srv.URL}, op: &Operation{Method: http.MethodGet, Path: "/"}, scope: Scope{}}
	if _, err := rGet.send(context.Background(), pageParams{}); err != nil {
		t.Fatalf("GET should recover from single 503: %v", err)
	}
	if getCalls.Load() != 2 {
		t.Fatalf("GET calls = %d, want 2", getCalls.Load())
	}

	var postCalls atomic.Int32
	srvPost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		postCalls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srvPost.Close()

	rPost := &opRun{pkg: &Package{ID: "p", BaseURL: srvPost.URL}, op: &Operation{Method: http.MethodPost, Path: "/"}, scope: Scope{}}
	if _, err := rPost.send(context.Background(), pageParams{}); err == nil {
		t.Fatal("expected error on POST 503")
	}
	if postCalls.Load() != 1 {
		t.Fatalf("POST must not retry 503: calls = %d, want 1", postCalls.Load())
	}
}

func TestSend_SanitizesQueryKeyOnTransportError(t *testing.T) {
	oldSleep := sendRetrySleep
	sendRetrySleep = func(context.Context, time.Duration) error { return nil }
	defer func() { sendRetrySleep = oldSleep }()

	// Closed server guarantees a transport error with *url.Error carrying the full URL.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := srv.URL
	srv.Close()

	const secret = "super-secret-query-key-999"
	r := &opRun{
		pkg: &Package{ID: "p", BaseURL: closedURL},
		op:  &Operation{Method: http.MethodPost, Path: "/v1/data?api_key=" + secret},
		scope: Scope{
			Cred: map[string]any{"api_key": secret},
		},
	}
	_, err := r.send(context.Background(), pageParams{})
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "api_key=") {
		t.Fatalf("transport error leaked query/secret: %v", err)
	}
}
