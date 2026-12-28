package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIRequest_Retries429WithRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`slow down`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var slept []time.Duration
	oldSleep := serviceRetrySleep
	serviceRetrySleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	defer func() { serviceRetrySleep = oldSleep }()

	res, err := apiRequest(context.Background(), http.MethodPost, srv.URL+"/endpoint", "tok", map[string]interface{}{"a": 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res["ok"] != true || calls.Load() != 2 {
		t.Fatalf("res=%v calls=%d", res, calls.Load())
	}
	if len(slept) != 1 || slept[0] != 3*time.Second {
		t.Fatalf("slept=%v, want [3s]", slept)
	}
}

func TestAPIRequest_SanitizesQueryOnTransportError(t *testing.T) {
	oldSleep := serviceRetrySleep
	serviceRetrySleep = func(context.Context, time.Duration) error { return nil }
	defer func() { serviceRetrySleep = oldSleep }()

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := srv.URL
	srv.Close()

	const secret = "leaked-api-token-xyz"
	_, err := apiRequest(context.Background(), http.MethodPost, closedURL+"/api?key="+secret, "", nil)
	if err == nil {
		t.Fatal("expected error on closed server")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "key=") {
		t.Fatalf("error leaked query string: %v", err)
	}
}
