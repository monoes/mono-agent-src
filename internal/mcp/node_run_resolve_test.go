package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/secrets"
)

// node_run resolves a node's config as the engine does for a node of a
// workflow the user hasn't approved.
func TestNodeRunEvaluatesExpressionsAsAWorkflowStepDoes(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	text, err := callNamed(t, s, "node_run", map[string]interface{}{"type": "data.crypto",
		"config": map[string]interface{}{"operation": "{{ $json.op }}", "type": "SHA256", "value": "{{ $json.word }}"},
		"input":  map[string]interface{}{"op": "hash", "word": "hello"}})
	sum := sha256.Sum256([]byte("hello"))
	if err != nil || !strings.Contains(text, hex.EncodeToString(sum[:])) {
		t.Fatalf("node_run: %v\n%s", err, text)
	}
}

// A reference in a field the node does not resolve itself follows the
// profile's agent access, as in a run: off, the step is refused; on, the node
// gets the value and the result never shows it.
func TestNodeRunResolvesASecretOnlyUnderAgentAccess(t *testing.T) {
	keyring.MockInit()
	s := newTestServerAllowMutations(t, true)
	rt, err := s.runtime()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := secrets.Add(ctx, rt.db.DB, testProfile, "secret", "kept", map[string]string{"secret": "vsecret-777"}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha256.New, []byte("vsecret-777"))
	h.Write([]byte("v"))
	want := hex.EncodeToString(h.Sum(nil))
	args := map[string]interface{}{"type": "data.crypto", "input": map[string]interface{}{"note": "x"},
		"config": map[string]interface{}{"operation": "hmac", "type": "SHA256", "secret": "@secret:kept", "value": "v"}}

	text, err := callNamed(t, s, "node_run", args)
	if err == nil || !strings.Contains(err.Error(), "@secret:kept is not read from the vault") || strings.Contains(text, want) {
		t.Fatalf("without agent access: %v\n%s", err, text)
	}
	if err := secrets.SetAgentAccess(ctx, rt.db.DB, testProfile, true); err != nil {
		t.Fatal(err)
	}
	text, err = callNamed(t, s, "node_run", args)
	if err != nil || !strings.Contains(text, want) || strings.Contains(text, "vsecret-777") {
		t.Fatalf("under agent access: %v\n%s", err, text)
	}
	rows, err := secrets.AgentAccessAudit(ctx, rt.db.DB, testProfile)
	if err != nil || len(rows) != 1 {
		t.Fatalf("audit: %v, %d rows", err, len(rows))
	}
	// A grant that names other entries only does not cover this one.
	if err := secrets.SetAgentAccessGrant(ctx, rt.db.DB, testProfile, secrets.AccessGrant{AnyHost: true, Secrets: []string{"other"}}); err != nil {
		t.Fatal(err)
	}
	if text, err = callNamed(t, s, "node_run", args); err == nil || strings.Contains(text, want) {
		t.Fatalf("outside the grant: %v\n%s", err, text)
	}
}
