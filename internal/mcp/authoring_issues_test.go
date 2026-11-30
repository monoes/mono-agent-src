package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/testhome"
)

// Authoring tools report the problems of what they wrote, with the connections
// that would fit.
func TestAuthoringToolsReportIssues(t *testing.T) {
	keyring.MockInit()
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	slack := seedMCPConnection(t, s, testProfile, "slack", "xoxb-secret-value")
	github := seedMCPConnection(t, s, testProfile, "github", "ghp-secret-value")
	created, err := callNamed(t, s, "workflow_create", map[string]interface{}{"name": "built"})
	var made struct {
		ID string `json:"workflow_id"`
	}
	if err != nil || json.Unmarshal([]byte(created), &made) != nil || made.ID == "" {
		t.Fatalf("workflow_create: %v %s", err, created)
	}
	id := made.ID

	issuesOf := func(text string) (codes []string, all string) {
		var out struct {
			Issues []struct {
				Code string `json:"code"`
				Hint string `json:"hint"`
			} `json:"issues"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil || out.Issues == nil {
			t.Fatalf("no issues in %s (%v)", text, err)
		}
		for _, is := range out.Issues {
			codes = append(codes, is.Code)
			all += is.Hint + "\n"
		}
		return codes, all
	}
	for cred, want := range map[string]string{"gone-1": issueUnknownCredential, github: issueCredentialPlatform, slack: "", "slack": "", "": "needs_setup"} {
		text, err := callNamed(t, s, "workflow_node_add", map[string]interface{}{"workflow_id": id, "node_type": "comm.slack", "name": "Post " + cred,
			"config": map[string]interface{}{"credential_id": cred, "operation": "post_message", "channel": "#a", "text": "t"}})
		if err != nil {
			t.Fatal(err)
		}
		codes, hints := issuesOf(text)
		got := strings.Join(codes, ",")
		if want == "" && (strings.Contains(got, "credential") || strings.Contains(got, "needs_setup")) {
			t.Errorf("credential %s: %s", cred, text)
		}
		if want != "" && (!strings.Contains(got, want) || !strings.Contains(hints, slack) || strings.Contains(hints, "secret-value")) {
			t.Errorf("credential %q: issues %s, hints %s", cred, got, hints)
		}
	}
	text, err := callNamed(t, s, "workflow_save", map[string]interface{}{"workflow": map[string]interface{}{"name": "saved", "nodes": []interface{}{
		map[string]interface{}{"id": "a", "node_type": "core.nope", "name": "A"}}}})
	if codes, _ := issuesOf(text); err != nil || !strings.Contains(strings.Join(codes, ","), "unknown_node_type") {
		t.Errorf("workflow_save: %v %s", err, text)
	}
}
