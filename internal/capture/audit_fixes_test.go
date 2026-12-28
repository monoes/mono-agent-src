package capture

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditDuplicateChunkNearMaxBytesAndEmptyChunk(t *testing.T) {
	a := NewAssembler(Options{MaxBytes: 10, SpoolDir: t.TempDir()})
	// 8 bytes out of 10-byte cap: retransmitting chunk 0 must not blow the 10-byte budget.
	c0 := map[string]any{
		"chunk": map[string]any{"index": 0, "total": 2, "of": ArtifactReadable},
		"bytes": base64.StdEncoding.EncodeToString([]byte("12345678")),
	}
	if _, err := a.Accept("dup-cap", c0); err != nil {
		t.Fatalf("chunk 0: %v", err)
	}
	if _, err := a.Accept("dup-cap", c0); err != nil {
		t.Fatalf("retransmitted chunk 0 near MaxBytes failed: %v", err)
	}
	c1 := map[string]any{
		"chunk": map[string]any{"index": 1, "total": 2, "of": ArtifactReadable},
		"bytes": base64.StdEncoding.EncodeToString([]byte("")), // 0-byte chunk
	}
	if _, err := a.Accept("dup-cap", c1); err != nil {
		t.Fatalf("empty chunk 1: %v", err)
	}
	env, err := a.Accept("dup-cap", map[string]any{
		"meta":      map[string]any{"url": "https://a.test"},
		"final":     true,
		"artifacts": []any{map[string]any{"name": ArtifactReadable, "chunked": true, "chunks": 2}},
	})
	if err != nil {
		t.Fatalf("final: %v", err)
	}
	defer env.Cleanup()
	w := testWriter(t)
	if _, err := w.Write(env); err != nil {
		t.Fatalf("Write with 0-byte chunk: %v", err)
	}
}

func TestAuditListSkipsDotTempFiles(t *testing.T) {
	inbox := filepath.Join(t.TempDir(), "inbox")
	dir := seed(t, inbox, "https://example.com/a", "A", "2026-09-21T08:00:00Z")
	if err := os.WriteFile(filepath.Join(dir, ".summary.json.tmp-123"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := List(inbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries", len(entries))
	}
	for _, a := range entries[0].Artifacts {
		if strings.HasPrefix(a, ".") {
			t.Errorf("dot temp file leaked into Artifacts: %v", entries[0].Artifacts)
		}
	}
}
