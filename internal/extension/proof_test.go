package extension

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/rs/zerolog"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBridge is a loopback listener on an ephemeral port that answers the
// status shape, computing its proof with proofKey (or not at all), and
// records every request in order.
type fakeBridge struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []recordedReq
}

type recordedReq struct {
	method, path, query, token string
}

func newFakeBridge(t *testing.T, proof func(nonce, port string) string) *fakeBridge {
	f := &fakeBridge{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, recordedReq{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get(tokenHeader)})
		f.mu.Unlock()
		if r.URL.Path == healthPath {
			st := Status{Service: ServiceName, Status: StatusWaiting}
			if n := r.URL.Query().Get(nonceParam); n != "" && proof != nil {
				u, _ := url.Parse(f.URL)
				st.Proof = proof(n, u.Port())
			}
			_ = json.NewEncoder(w).Encode(st)
			return
		}
		_ = json.NewEncoder(w).Encode(Response{ID: "x", Success: true})
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeBridge) tokenSeen() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if r.token != "" {
			return true
		}
	}
	return false
}

func relayOnce(base string) error {
	_, err := NewRemoteSender(base).SendCommand(&Command{Type: CmdCreateTab}, time.Second)
	return err
}

func TestProof_VerificationTable(t *testing.T) {
	withTempHome(t)
	token, err := generateToken()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var recorded []string // proofs the right-token bridge gave for earlier nonces
	right := func(n, port string) string {
		p := proofFor(token, n, healthPath, "127.0.0.1", port)
		mu.Lock()
		recorded = append(recorded, p)
		mu.Unlock()
		return p
	}
	// a proof for another endpoint path / another port, with the right token
	otherPath := func(n, port string) string { return proofFor(token, n, "/monoagent/relay", "127.0.0.1", port) }
	otherPort := func(n, port string) string { return proofFor(token, n, healthPath, "127.0.0.1", "1") }
	cases := []struct {
		name    string
		proof   func(n, port string) string
		wantErr error // nil: relays; else what stops it
	}{
		{"right token", right, nil},
		{"wrong token", func(n, port string) string { return proofFor("not-the-token", n, healthPath, "127.0.0.1", port) }, ErrBridgeBadProof},
		{"proof for another path", otherPath, ErrBridgeBadProof},
		{"proof for another port (a forwarded answer)", otherPort, ErrBridgeBadProof},
		{"replayed proof (a stale nonce's)", func(n, port string) string {
			mu.Lock()
			defer mu.Unlock()
			if len(recorded) == 0 {
				return proofFor(token, "00000000000000000000000000000000", healthPath, "127.0.0.1", port)
			}
			return recorded[0]
		}, ErrBridgeBadProof},
		{"missing proof (an old bridge or a squatter)", nil, ErrBridgeNoProof},
		{"garbage proof", func(n, port string) string { return "zz" }, ErrBridgeBadProof},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeBridge(t, c.proof)
			// the replay case needs an earlier genuine exchange recorded
			if strings.HasPrefix(c.name, "replayed") {
				g := newFakeBridge(t, right)
				_ = relayOnce(g.URL)
			}
			err := relayOnce(f.URL)
			if c.wantErr == nil {
				if err != nil {
					t.Fatalf("a bridge that holds the token: %v", err)
				}
				if !f.tokenSeen() {
					t.Fatal("proof verified but the token never went out")
				}
				return
			}
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if f.tokenSeen() {
				t.Fatal("the token reached a listener that did not prove it holds it")
			}
			if Probe(f.URL) {
				t.Error("Probe accepts a listener that did not prove it holds the token")
			}
		})
	}
}

func TestProof_ProoflessListenerIsNeverSentTheTokenOnAnyPort(t *testing.T) {
	withTempHome(t)
	_, _ = generateToken()
	f := newFakeBridge(t, nil)
	err := relayOnce(f.URL)
	if !errors.Is(err, ErrBridgeNoProof) || !strings.Contains(err.Error(), BridgeRestartAdvice(runtime.GOOS)) || !strings.Contains(err.Error(), "bridge on "+strings.TrimPrefix(f.URL, "http://127.0.0.1:")) {
		t.Fatalf("err = %v, want the actionable old-bridge error naming the port", err)
	}
	if f.tokenSeen() {
		t.Fatal("the token reached a proof-less listener")
	}
}

func TestProof_TokenNeverGoesBeforeTheProofVerifies(t *testing.T) {
	withTempHome(t)
	token, _ := generateToken()
	f := newFakeBridge(t, func(n, port string) string { return proofFor(token, n, healthPath, "127.0.0.1", port) })
	if err := relayOnce(f.URL); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.reqs) < 2 {
		t.Fatalf("requests = %+v", f.reqs)
	}
	first := f.reqs[0]
	if first.method != http.MethodGet || first.path != healthPath || !strings.HasPrefix(first.query, nonceParam+"=") || first.token != "" {
		t.Fatalf("the first request must be the status request with a nonce and no token, got %+v", first)
	}
	if f.reqs[1].path != "/monoagent/relay" || f.reqs[1].token != token {
		t.Fatalf("second request = %+v", f.reqs[1])
	}
	firstQuery := f.reqs[0].query
	f.mu.Unlock()
	// fresh nonce per probe
	_ = relayOnce(f.URL)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reqs) < 3 || firstQuery == f.reqs[2].query {
		t.Error("the nonce repeats between probes")
	}
}

func TestProof_ServerAnswersOnlyAWellFormedNonceAndNeverTheToken(t *testing.T) {
	srv, base := startPairingTestServer(t)
	token, _ := loadToken()
	get := func(q string) (int, string) {
		resp, err := http.Get(base + healthPath + q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	_ = srv
	for _, bad := range []string{"?nonce=", "?nonce=abc", "?nonce=" + strings.Repeat("a", 65), "?nonce=" + strings.Repeat("g", 32), "?nonce=%00%00%00%00%00%00%00%00%00%00%00%00%00%00%00%00"} {
		if code, body := get(bad); code != http.StatusBadRequest || strings.Contains(body, "proof") {
			t.Errorf("%s: %d %q, want a plain 400", bad, code, body)
		}
	}
	nonce := strings.Repeat("ab", 16)
	code, body := get("?nonce=" + nonce)
	if code != 200 || strings.Contains(body, token) {
		t.Fatalf("%d, body leaks the token or fails: %q", code, body)
	}
	var st Status
	_ = json.Unmarshal([]byte(body), &st)
	u, _ := url.Parse(base)
	if st.Proof != proofFor(token, nonce, healthPath, "127.0.0.1", u.Port()) {
		t.Errorf("proof = %q", st.Proof)
	}
	if code, body := get(""); code != 200 || strings.Contains(body, "proof") {
		t.Errorf("no nonce asked, yet %d %q (old clients and the side panel must see the old answer)", code, body)
	}
	if !Probe(base) {
		t.Error("Probe rejects a real bridge")
	}
}

func TestPortOverride_IgnoredWithAWarningUnlessOperator(t *testing.T) {
	t.Cleanup(func() { SetPortEnvPolicy(nil) })
	t.Setenv(ExtensionPortEnv, FallbackExtensionPort) // a default port: ignored, as before
	SetPortEnvPolicy(func() bool { return true })
	if got := PortOverride(); got != FallbackExtensionPort {
		t.Fatalf("the operator's override = %q", got)
	}
	SetPortEnvPolicy(func() bool { return false })
	warnPortOnce = sync.Once{}
	r, w, _ := os.Pipe()
	old := os.Stderr
	os.Stderr = w
	got := PortOverride()
	os.Stderr = old
	w.Close()
	msg, _ := io.ReadAll(r)
	if got != "" {
		t.Fatalf("a non-operator's override = %q, want it ignored", got)
	}
	if !strings.Contains(string(msg), "ignoring "+ExtensionPortEnv) {
		t.Errorf("no warning on stderr: %q", msg)
	}
	if err := PortRefusal(); err != nil {
		t.Errorf("a default port is refused: %v", err)
	}
	if addr, err := resolveListenAddr("127.0.0.1:9222"); err != nil || addr != "127.0.0.1:9222" {
		t.Errorf("a non-operator's bind = %q, %v: the override must not apply", addr, err)
	}
}

// A process that may not choose the port and names a custom one gets no bridge
// at all: nothing is bound and nothing is sent, so it cannot reach the user's
// bridge on the default ports in place of the one it asked for.
func TestPortRefusal(t *testing.T) {
	t.Cleanup(func() { SetPortEnvPolicy(nil) })
	for _, c := range []struct {
		env      string
		operator bool
		refused  bool
	}{
		{"", false, false}, {"  ", false, false}, {"9222", false, false}, {" 9323 ", false, false},
		{"9431", true, false}, {"junk", true, false},
		{"9431", false, true}, {"1", false, true}, {"junk", false, true},
	} {
		t.Setenv(ExtensionPortEnv, c.env)
		SetPortEnvPolicy(func() bool { return c.operator })
		err := PortRefusal()
		if (err != nil) != c.refused || errors.Is(err, ErrPortRefused) != c.refused {
			t.Errorf("env %q operator %v: %v, want refused=%v", c.env, c.operator, err, c.refused)
		}
		if c.refused && (!strings.Contains(err.Error(), c.env) || !strings.Contains(err.Error(), "your own terminal")) {
			t.Errorf("unclear refusal: %v", err)
		}
	}

	if _, err := CurrentToken(); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer ts.Close()
	t.Setenv(ExtensionPortEnv, "9431")
	SetPortEnvPolicy(func() bool { return false })
	senders := map[string]func() error{
		"FetchStatus":       func() error { _, err := FetchStatus(ts.URL); return err },
		"RequestPairingURL": func() error { _, err := RequestPairingURL(ts.URL); return err },
		"relay": func() error {
			_, err := NewRemoteSender(ts.URL).SendCommand(&Command{Type: CmdCreateTab}, time.Second)
			return err
		},
		"bind": func() error { _, err := listenCandidates("127.0.0.1:9222"); return err },
		"serve": func() error {
			srv := NewServer("127.0.0.1:0", zerolog.Nop())
			return srv.Start(context.Background())
		},
	}
	for name, send := range senders {
		if err := send(); !errors.Is(err, ErrPortRefused) {
			t.Errorf("%s: %v, want the refusal", name, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d request(s) reached a listener", n)
	}
}

func TestBridgeRestartAdviceByOS(t *testing.T) {
	const linux = "restart it: `systemctl --user restart monoagent-bridge` (or `monoagentcli update` restarts it)"
	if got := BridgeRestartAdvice("linux"); got != linux {
		t.Errorf("linux = %q", got)
	}
	for _, goos := range []string{"darwin", "windows"} {
		got := BridgeRestartAdvice(goos)
		if strings.Contains(got, "systemctl") || !strings.Contains(got, "monoagentcli extension serve") {
			t.Errorf("%s = %q", goos, got)
		}
	}
}

func TestBridgeRestartAdviceNonLinuxExactAndUnknown(t *testing.T) {
	const want = "restart it: stop it and start `monoagentcli extension serve` again"
	for _, goos := range []string{"darwin", "windows", "freebsd", ""} {
		if got := BridgeRestartAdvice(goos); got != want {
			t.Errorf("%q = %q", goos, got)
		}
	}
}
