package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/resources"
	"github.com/monoes/mono-agent/internal/testhome"
)

func seedMCPConnection(t *testing.T, s *Server, profile, platform, token string) string {
	t.Helper()
	rt, err := s.runtime()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connections.NewManager(rt.db.DB); err != nil {
		t.Fatal(err)
	}
	c := &connections.Connection{ProfileID: profile, Platform: platform, Method: connections.MethodAPIKey, Label: platform + " of " + profile,
		Status: "active", Data: map[string]interface{}{"access_token": token}}
	if err := connections.NewStore(rt.db.DB).Save(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

// An agent sees the profile's connections, never a credential, and none of
// another profile's.
func TestConnectionToolsAreProfileScopedAndCarryNoCredential(t *testing.T) {
	keyring.MockInit()
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	mine := seedMCPConnection(t, s, testProfile, "slack", "xoxb-mine-secret")
	if _, err := s.rt.db.DB.Exec(`INSERT INTO profiles (id, name, created_at) VALUES ('other','Other','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	theirs := seedMCPConnection(t, s, "other", "slack", "xoxb-their-secret")
	github := seedMCPConnection(t, s, testProfile, "github", "ghp-secret-value")

	for tool, args := range map[string]map[string]interface{}{
		"connection_list":     {},
		"connection_for_node": {"type": "comm.slack"},
	} {
		text, err := callNamed(t, s, tool, args)
		if err != nil || !strings.Contains(text, mine) || strings.Contains(text, theirs) || strings.Contains(text, "secret") {
			t.Errorf("%s: %v\n%s", tool, err, text)
		}
		if tool == "connection_for_node" && (strings.Contains(text, github) || !strings.Contains(text, `"platform": "slack"`)) {
			t.Errorf("%s: %s", tool, text)
		}
	}
	for _, tool := range []string{"connection_test", "connection_resources"} {
		_, err := callNamed(t, s, tool, map[string]interface{}{"id": theirs, "platform": "slack", "type": "channels"})
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s of another profile's connection: %v", tool, err)
		}
	}
	// Both use the credential at its service: mutations must be allowed.
	ro := newTestServerAllowMutations(t, false)
	for _, tool := range []string{"connection_test", "connection_resources"} {
		if _, err := callNamed(t, ro, tool, map[string]interface{}{"id": mine}); err == nil || !strings.Contains(err.Error(), "allow-mutations") {
			t.Errorf("%s without mutations: %v", tool, err)
		}
	}

	// A provider that echoes the token back does not get it to the agent.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad token "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer srv.Close()
	prev := newResourcesClient
	newResourcesClient = func() *resources.Client {
		return &resources.Client{HTTP: srv.Client(), Endpoints: resources.Endpoints{Slack: srv.URL}}
	}
	t.Cleanup(func() { newResourcesClient = prev })
	text, err := callNamed(t, s, "connection_resources", map[string]interface{}{"id": mine, "platform": "slack", "type": "channels"})
	if err == nil || strings.Contains(err.Error()+text, "xoxb-mine-secret") {
		t.Errorf("resources: %v\n%s", err, text)
	}
}

// Validation says when credential_id names no connection of the profile, or
// another platform's, and which would do.
func TestValidateReportsCredentialProblems(t *testing.T) {
	keyring.MockInit()
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	slack := seedMCPConnection(t, s, testProfile, "slack", "xoxb-secret-value")
	github := seedMCPConnection(t, s, testProfile, "github", "ghp-secret-value")
	node := func(id, cred string) map[string]interface{} {
		config := map[string]interface{}{"operation": "post_message", "channel": "#a", "text": "t"}
		if cred != "" {
			config["credential_id"] = cred
		}
		return map[string]interface{}{"id": id, "type": "comm.slack", "name": id, "config": config}
	}
	text, err := callNamed(t, s, "workflow_validate", map[string]interface{}{"workflow": map[string]interface{}{"id": "w", "name": "w", "nodes": []interface{}{
		node("gone", "gone-1"), node("other", github), node("byid", slack), node("byname", "slack"), node("none", ""),
	}}})
	var out struct {
		Issues []struct {
			NodeID string `json:"node_id"`
			Code   string `json:"code"`
			Hint   string `json:"hint"`
		} `json:"issues"`
	}
	if err != nil || json.Unmarshal([]byte(text), &out) != nil || strings.Contains(text, "secret-value") {
		t.Fatalf("validate: %v\n%s", err, text)
	}
	got := map[string]string{}
	for _, is := range out.Issues {
		if is.Code == issueUnknownCredential || is.Code == issueCredentialPlatform || is.Code == "needs_setup" {
			got[is.NodeID] = is.Code
			if !strings.Contains(is.Hint, slack) {
				t.Errorf("node %s: the hint names no candidate: %q", is.NodeID, is.Hint)
			}
		}
	}
	want := map[string]string{"gone": issueUnknownCredential, "other": issueCredentialPlatform, "none": "needs_setup"}
	if len(got) != len(want) || got["gone"] != want["gone"] || got["other"] != want["other"] || got["none"] != want["none"] {
		t.Errorf("issues = %v, want %v", got, want)
	}
}
