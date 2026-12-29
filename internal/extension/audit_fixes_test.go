package extension

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/rs/zerolog"
)

func TestAuditRestrictedBrowserCanListOnlyAllowedProfiles(t *testing.T) {
	srv, _, wsURL, _ := startStatusTestServer(t)
	srv.SetProfileSource(func(context.Context) ([]profiledir.Profile, error) {
		return []profiledir.Profile{
			{ID: "p-a", Name: "Allowed", Default: false},
			{ID: "p-b", Name: "Secret", Default: true},
		}, nil
	})
	tok, _ := mintRestricted(t, instA, "p-a")
	conn := dialToken(t, wsURL, tok, instA, "p-a")
	waitBrowsers(t, srv, 1)

	r := askOver(t, conn, "pl-1", MethodProfileList, nil)
	if !r.OK {
		t.Fatalf("restricted browser profile.list refused: %+v", r)
	}
	blob, _ := json.Marshal(r.Data)
	var list ProfileList
	if err := json.Unmarshal(blob, &list); err != nil {
		t.Fatalf("unmarshal ProfileList: %v", err)
	}
	if len(list.Profiles) != 1 || list.Profiles[0].ID != "p-a" {
		t.Fatalf("restricted browser saw profiles %+v, want only p-a", list.Profiles)
	}
	if list.Default != "p-a" {
		t.Fatalf("Default = %q, want p-a", list.Default)
	}
}

func TestAuditServeBinding4403IncludesDisallowedProfileAndCommand(t *testing.T) {
	srv, _, wsURL, _ := startStatusTestServer(t)
	tok, browserID := mintRestricted(t, instA, "p-a")
	conn := dialToken(t, wsURL, tok, instA, "p-a")
	waitBrowsers(t, srv, 1)

	if err := conn.WriteJSON(map[string]any{"kind": "binding", "profiles": []string{"p-a", "p-secret"}}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := conn.ReadMessage()
	if err == nil {
		t.Fatal("expected 4403 close error")
	}
	if !strings.Contains(err.Error(), "p-secret") || !strings.Contains(err.Error(), browserID) || !strings.Contains(err.Error(), "browsers allow") {
		t.Fatalf("close error = %v, want browser id %q, profile p-secret, and browsers allow command", err, browserID)
	}
}

func TestAuditHealthEmitsSharedProofAlongsideBrowserProof(t *testing.T) {
	srv, baseURL, _, _ := startStatusTestServer(t)
	mintPaired(t, instA)
	nonce := "0123456789abcdef0123456789abcdef"
	resp, err := http.Get(baseURL + healthPath + "?nonce=" + nonce + "&instance=" + url.QueryEscape(instA))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.Proof == "" || st.SharedProof == "" {
		t.Fatalf("expected both Proof and SharedProof, got Proof=%q SharedProof=%q", st.Proof, st.SharedProof)
	}
	if st.Proof == st.SharedProof {
		t.Fatal("expected per-browser Proof and SharedProof to differ")
	}
	u, _ := url.Parse(baseURL)
	wantShared := proofFor(srv.token, nonce, healthPath, u.Hostname(), u.Port())
	if st.SharedProof != wantShared {
		t.Fatalf("SharedProof = %q, want %q", st.SharedProof, wantShared)
	}
}

func TestAuditCdpInspectorDetachedClearsClientTabs(t *testing.T) {
	srv := NewServer("127.0.0.1:0", zerolog.Nop())
	c := newCdpClient(nil)
	c.target = Target{Instance: "inst-1"}
	c.rememberTab(42)
	srv.addCdpClient(c)

	srv.fanoutCdpEvent(&extConn{id: "inst-1"}, &Response{
		Type: CdpEventType,
		Data: map[string]any{
			"tabId":  float64(42),
			"method": "Inspector.detached",
			"params": map[string]any{"reason": "canceled_by_user"},
		},
	})
	if c.hasTab(42) {
		t.Fatal("Inspector.detached must clear tab 42 from client.tabs")
	}
}
