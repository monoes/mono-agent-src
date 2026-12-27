package httpapi

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// serveGuarded serves a test server on a loopback listener and returns its port.
func serveGuarded(t *testing.T, s *Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.Serve(ctx, ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func getWithHost(t *testing.T, port, host, path string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestRebindingHostIsRefusedOnEveryRoute(t *testing.T) {
	s := newTestServer(t, true)
	port := serveGuarded(t, s)
	paths := []string{"/health", "/healthz", "/nodes", "/profiles/default/workflows", "/profiles/default/hil", "/profiles/nope/workflows", "/v1/models", "/nothing"}
	for _, bad := range []string{"evil.example:" + port, "evil.example", "127.0.0.1.evil.example:" + port, "127.0.0.1", "127.0.0.1:1", "192.168.1.5:" + port} {
		for _, p := range paths {
			if got := getWithHost(t, port, bad, p); got != http.StatusMisdirectedRequest {
				t.Errorf("Host %q GET %s: status %d, want 421", bad, p, got)
			}
		}
	}
}

func TestLegitimateHostIsServed(t *testing.T) {
	s := newTestServer(t, false)
	port := serveGuarded(t, s)
	for _, ok := range []string{"127.0.0.1:" + port, "localhost:" + port, "LocalHost:" + port, "[::1]:" + port} {
		if got := getWithHost(t, port, ok, "/health"); got != http.StatusOK {
			t.Errorf("Host %q /health: status %d, want 200", ok, got)
		}
	}
	// Past the guard the usual door applies: a profile route without a token is 401, not 421.
	if got := getWithHost(t, port, "127.0.0.1:"+port, "/profiles/default/workflows"); got != http.StatusUnauthorized {
		t.Errorf("profile route without a token: %d, want 401", got)
	}
}

func TestConfiguredHostIsAllowedOnlyWhenListed(t *testing.T) {
	s := newTestServer(t, false)
	s.opts.AllowedHosts = []string{"Agent.Internal:9322"}
	port := serveGuarded(t, s)
	if got := getWithHost(t, port, "agent.internal:9322", "/health"); got != http.StatusOK {
		t.Errorf("listed host: %d, want 200", got)
	}
	if got := getWithHost(t, port, "other.internal:9322", "/health"); got != http.StatusMisdirectedRequest {
		t.Errorf("unlisted host: %d, want 421", got)
	}
}

func TestEnvListedHostAndWildcardBind(t *testing.T) {
	t.Setenv(allowedHostsEnv, "nas.lan:9322, ,10.0.0.7:9322")
	got := allowedHosts("[::]:9322", configuredHosts(Options{}))
	for _, want := range []string{"nas.lan:9322", "10.0.0.7:9322", "127.0.0.1:9322", "localhost:9322", "[::1]:9322"} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	for _, bad := range []string{"[::]:9322", "0.0.0.0:9322", "evil.example:9322"} {
		if got[bad] {
			t.Errorf("%q must not be allowed", bad)
		}
	}
}

func TestNonLoopbackWarning(t *testing.T) {
	w := nonLoopbackWarning("0.0.0.0:9322", nil)
	for _, want := range []string{"0.0.0.0:9322", "421", allowedHostsEnv + "=host[:port]"} {
		if !strings.Contains(w, want) {
			t.Errorf("warning %q lacks %q", w, want)
		}
	}
	if nonLoopbackWarning("[::]:9322", nil) == "" {
		t.Error("no warning for a wildcard bind")
	}
	if nonLoopbackWarning("127.0.0.1:9322", nil) != "" || nonLoopbackWarning("[::1]:9322", nil) != "" {
		t.Error("warning on a loopback bind")
	}
	if nonLoopbackWarning("0.0.0.0:9322", []string{"nas.lan:9322"}) != "" {
		t.Error("warning although hosts are configured")
	}
}

func TestServeWarnsOnceOnNonLoopbackBind(t *testing.T) {
	s := newTestServer(t, false)
	var buf bytes.Buffer
	s.warnOut = &buf
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skip("cannot bind a wildcard address")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.Serve(ctx, ln); close(done) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	if n := strings.Count(buf.String(), "get 421"); n != 1 {
		t.Errorf("want one 421 warning, got %d in %q", n, buf.String())
	}
}

func TestRefusalBodyNamesTheSetting(t *testing.T) {
	s := newTestServer(t, false)
	port := serveGuarded(t, s)
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+"/health", nil)
	req.Host = "evil.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	body := string(b)
	for _, want := range []string{allowedHostsEnv + "=host[:port]", "example.com", "443"} {
		if !strings.Contains(body, want) {
			t.Errorf("421 body %q lacks %q", body, want)
		}
	}
}

func TestLoopbackHostGuardAllowsBareReverseProxyHost(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("bare host behind TLS proxy on 443", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "api.example.com")
		h := LoopbackHostGuard("127.0.0.1:9444", okHandler)

		for _, tc := range []struct {
			host string
			want int
		}{
			{"api.example.com", http.StatusOK},
			{"API.EXAMPLE.COM", http.StatusOK},
			{"127.0.0.1:9444", http.StatusOK},
			{"localhost:9444", http.StatusOK},
			{"api.example.com:443", http.StatusMisdirectedRequest},
			{"evil.example", http.StatusMisdirectedRequest},
		} {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9444/v1/models", nil)
			req.Host = tc.host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("Host %q: status %d, want %d (body: %s)", tc.host, rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusMisdirectedRequest && !strings.Contains(rec.Body.String(), allowedHostsEnv+"=host[:port]") {
				t.Errorf("Host %q: 421 body %q lacks %s=host[:port]", tc.host, rec.Body.String(), allowedHostsEnv)
			}
		}
	})

	t.Run("both bare host and host:port listed", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "api.example.com, api.example.com:443")
		h := LoopbackHostGuard("127.0.0.1:9444", okHandler)
		for _, host := range []string{"api.example.com", "api.example.com:443"} {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9444/v1/models", nil)
			req.Host = host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("Host %q: status %d, want 200", host, rec.Code)
			}
		}
	})

	t.Run("off-loopback bind does not filter Host", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "")
		h := LoopbackHostGuard("0.0.0.0:9444", okHandler)
		req := httptest.NewRequest(http.MethodGet, "http://0.0.0.0:9444/v1/models", nil)
		req.Host = "any.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("off-loopback bind: status %d, want 200", rec.Code)
		}
	})
}

func TestLoopbackAllowedHosts(t *testing.T) {
	t.Run("loopback default sorted", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "")
		got := LoopbackAllowedHosts("127.0.0.1:9444")
		want := []string{"127.0.0.1:9444", "[::1]:9444", "localhost:9444"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("LoopbackAllowedHosts = %v, want %v", got, want)
		}
	})

	t.Run("loopback with configured extras sorted and deduplicated", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "Z.example.com, a.example.com:8443 , , A.EXAMPLE.COM:8443")
		got := LoopbackAllowedHosts("127.0.0.1:9444")
		want := []string{"127.0.0.1:9444", "[::1]:9444", "a.example.com:8443", "localhost:9444", "z.example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("LoopbackAllowedHosts = %v, want %v", got, want)
		}
	})

	t.Run("off-loopback returns nil", func(t *testing.T) {
		t.Setenv(allowedHostsEnv, "example.com")
		if got := LoopbackAllowedHosts("0.0.0.0:9444"); got != nil {
			t.Errorf("LoopbackAllowedHosts(0.0.0.0:9444) = %v, want nil", got)
		}
		if got := LoopbackAllowedHosts("[::]:9444"); got != nil {
			t.Errorf("LoopbackAllowedHosts([::]:9444) = %v, want nil", got)
		}
	})
}

func TestNonLoopbackPlaintextWarning(t *testing.T) {
	if w := nonLoopbackPlaintextWarning("127.0.0.1:9322"); w != "" {
		t.Errorf("unexpected plaintext warning on loopback: %q", w)
	}
	if w := nonLoopbackPlaintextWarning("[::1]:9322"); w != "" {
		t.Errorf("unexpected plaintext warning on IPv6 loopback: %q", w)
	}
	w := nonLoopbackPlaintextWarning("0.0.0.0:9322")
	for _, want := range []string{"0.0.0.0:9322", "plain HTTP", "unencrypted"} {
		if !strings.Contains(w, want) {
			t.Errorf("plaintext warning %q lacks %q", w, want)
		}
	}
}

func TestServeWarnsPlaintextEvenWithAllowedHosts(t *testing.T) {
	s := newTestServer(t, false)
	s.opts.AllowedHosts = []string{"nas.lan:9322"}
	var buf bytes.Buffer
	s.warnOut = &buf
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skip("cannot bind a wildcard address")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = s.Serve(ctx, ln); close(done) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(buf.String(), "plain HTTP") {
		t.Errorf("expected plaintext warning even with AllowedHosts set, got %q", buf.String())
	}
}
