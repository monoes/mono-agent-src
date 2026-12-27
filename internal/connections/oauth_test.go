package connections

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestBuildAuthURL verifies that buildAuthURL produces a well-formed URL
// containing the expected query parameters without making network calls.
func TestBuildAuthURL(t *testing.T) {
	cfg := OAuthConfig{
		AuthURL:  "https://example.com/oauth/authorize",
		TokenURL: "https://example.com/oauth/token",
		ClientID: "test-client",
		Scopes:   []string{"read", "write"},
	}

	got, err := buildAuthURL(cfg, "http://localhost:9876/callback", "teststate", "")
	if err != nil {
		t.Fatalf("buildAuthURL returned error: %v", err)
	}

	if !strings.Contains(got, "client_id=test-client") {
		t.Errorf("URL missing client_id=test-client; got: %s", got)
	}
	if !strings.Contains(got, "state=teststate") {
		t.Errorf("URL missing state=teststate; got: %s", got)
	}
	if !strings.Contains(got, "scope=") {
		t.Errorf("URL missing scope param; got: %s", got)
	}
	if !strings.Contains(got, "response_type=code") {
		t.Errorf("missing response_type=code: %s", got)
	}
}

// TestRandomStateUnique verifies that randomState returns distinct values
// and that each is at least 16 characters long.
func TestRandomStateUnique(t *testing.T) {
	s1, err := randomState()
	if err != nil {
		t.Fatalf("randomState (1st call) error: %v", err)
	}
	s2, err := randomState()
	if err != nil {
		t.Fatalf("randomState (2nd call) error: %v", err)
	}

	if s1 == s2 {
		t.Errorf("randomState returned the same value twice: %q", s1)
	}
	if len(s1) < 16 {
		t.Errorf("randomState s1 too short: len=%d, value=%q", len(s1), s1)
	}
	if len(s2) < 16 {
		t.Errorf("randomState s2 too short: len=%d, value=%q", len(s2), s2)
	}
}

func TestRunOAuthFlowIgnoresStrayStateAndFailsOnBusyPort(t *testing.T) {
	setBrowserRefusal(t, "")
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-ok", "token_type": "Bearer"})
	}))
	defer tokenSrv.Close()

	// 1. Stray request with wrong state gets 400 and does NOT abort the flow;
	// the real redirect afterwards succeeds.
	port := freePort(t)
	strayStatusCh := make(chan int, 1)
	oldBrowser := oauthBrowser
	oauthBrowser = func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		goodState := u.Query().Get("state")
		go func() {
			resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/callback?state=wrong-state&code=bad", port))
			if err == nil {
				strayStatusCh <- resp.StatusCode
				resp.Body.Close()
			}
			resp2, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/callback?state=%s&code=good-code", port, url.QueryEscape(goodState)))
			if err == nil {
				resp2.Body.Close()
			}
		}()
		return nil
	}
	t.Cleanup(func() { oauthBrowser = oldBrowser })

	cfg := OAuthConfig{
		AuthURL:      "https://provider.invalid/authorize",
		TokenURL:     tokenSrv.URL + "/token",
		ClientID:     "cid",
		CallbackPort: port,
	}
	res, err := RunOAuthFlow(context.Background(), cfg, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("RunOAuthFlow failed after stray callback: %v", err)
	}
	if res.AccessToken != "tok-ok" {
		t.Errorf("access_token = %q, want tok-ok", res.AccessToken)
	}
	if code := <-strayStatusCh; code != http.StatusBadRequest {
		t.Errorf("stray callback status = %d, want 400", code)
	}

	// 2. Busy port fails before opening the browser.
	busyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port
	browserOpened := false
	oauthBrowser = func(string) error {
		browserOpened = true
		return nil
	}
	cfg.CallbackPort = busyPort
	if _, err := RunOAuthFlow(context.Background(), cfg, time.Second, nil); err == nil {
		t.Fatal("expected error on busy port, got nil")
	}
	if browserOpened {
		t.Error("browser was opened despite busy callback port")
	}
}
