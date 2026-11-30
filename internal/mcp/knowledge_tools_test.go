package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/testhome"
)

// Documents saved over MCP are listed and read back in sections, with secrets
// and reply links hidden, and reading them arms the injection gate; the
// knowledge graph answers through monomind.
func TestKnowledgeTools(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the fake monomind is a shell script")
	}
	home := t.TempDir()
	testhome.SetHome(t, home)
	bin := filepath.Join(t.TempDir(), "monomind")
	token := strings.Repeat("A", 43)
	payload, _ := json.Marshal(`{"success":true,"results":[{"name":"Ada","description":"https://x.test/reply/` + token + `"}]}`)
	script := "#!/bin/sh\ncat <<'JSON'\n" + `{"result":{"content":[{"text":` + string(payload) + "}]}}\nJSON\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(monomind.EnvOverride, bin)

	s := newTestServerAllowMutations(t, true)
	body := "line one\napi_key=sk-live-abcdefgh12345678abcdefgh\nreply at https://x.test/reply/" + token + "\n"
	var saved struct {
		ID string `json:"vault_document_id"`
	}
	callInto(t, s, "document_save", map[string]interface{}{"filename": "notes.md", "content": body}, &saved)
	if saved.ID == "" {
		t.Fatal("document_save returned no id")
	}
	list := callInto(t, s, "document_list", map[string]interface{}{"query": "notes", "source": "documents"}, nil)
	if !strings.Contains(list, saved.ID) || !strings.Contains(list, `"kind": "document"`) {
		t.Fatalf("document_list: %s", list)
	}
	got := callInto(t, s, "document_get", map[string]interface{}{"id": saved.ID}, nil)
	if !strings.Contains(got, "line one") || strings.Contains(got, token) || strings.Contains(got, "abcdefgh12345678") {
		t.Fatalf("document_get: %s", got)
	}
	got = callInto(t, s, "document_get", map[string]interface{}{"id": saved.ID, "offset": 5, "limit": 3}, nil)
	if !strings.Contains(got, `"text": "one"`) || !strings.Contains(got, `"next_offset": 8`) {
		t.Fatalf("a section: %s", got)
	}
	// What was read is untrusted: no durable write follows it.
	wantErr(t, s, "document_save", map[string]interface{}{"filename": "after.md", "content": "x"}, "refused")
	wantErr(t, s, "document_get", map[string]interface{}{"id": saved.ID, "part": "readable"}, "not a captured page")
	wantErr(t, s, "document_get", map[string]interface{}{"id": "doc-999"}, "not found")

	graph := callInto(t, s, "memory_search", map[string]interface{}{"query": "Ada"}, nil)
	if !strings.Contains(graph, "Ada") || strings.Contains(graph, token) {
		t.Fatalf("memory_search: %s", graph)
	}

	// The read-only server serves the reads and not the save.
	ro := newTestServer(t)
	wantErr(t, ro, "document_save", map[string]interface{}{"filename": "n.md", "content": "x"}, "--allow-mutations")
	callInto(t, ro, "document_list", map[string]interface{}{}, nil)
}
