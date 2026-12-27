package data

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestWriteBinaryFile_MissingOrNonStringFieldPreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(dst, []byte("precious"), 0644); err != nil {
		t.Fatal(err)
	}

	node := &WriteBinaryFileNode{}

	// Missing field must error and leave existing file intact.
	_, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{{JSON: map[string]interface{}{"other": "data"}}},
	}, map[string]interface{}{
		"file_path": dst,
		"field":     "pdf_bytes",
		"encoding":  "utf8",
	})
	if err == nil {
		t.Fatal("expected error when field is missing, got nil")
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "precious" {
		t.Fatalf("existing file was modified on missing field: got %q, want %q", string(got), "precious")
	}

	// Non-string field (number) must error and leave existing file intact.
	_, err = node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{{JSON: map[string]interface{}{"pdf_bytes": 12345}}},
	}, map[string]interface{}{
		"file_path": dst,
		"field":     "pdf_bytes",
		"encoding":  "utf8",
	})
	if err == nil {
		t.Fatal("expected error when field is not a string, got nil")
	}
	got, _ = os.ReadFile(dst)
	if string(got) != "precious" {
		t.Fatalf("existing file was modified on non-string field: got %q, want %q", string(got), "precious")
	}

	// Explicit empty string is allowed.
	out, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{{JSON: map[string]interface{}{"pdf_bytes": ""}}},
	}, map[string]interface{}{
		"file_path": dst,
		"field":     "pdf_bytes",
		"encoding":  "utf8",
	})
	if err != nil {
		t.Fatalf("explicit empty string should succeed: %v", err)
	}
	if len(out[0].Items) != 1 || out[0].Items[0].JSON["bytes_written"] != 0 {
		t.Fatalf("unexpected output for empty string: %v", out[0].Items)
	}
	got, _ = os.ReadFile(dst)
	if len(got) != 0 {
		t.Fatalf("expected empty file, got %q", string(got))
	}
}

func TestWriteBinaryFile_AllItemsWithPerItemPath(t *testing.T) {
	dir := t.TempDir()
	node := &WriteBinaryFileNode{}

	in := workflow.NodeInput{
		Items: []workflow.Item{
			{JSON: map[string]interface{}{"name": "one", "payload": base64.StdEncoding.EncodeToString([]byte("first"))}},
			{JSON: map[string]interface{}{"name": "two", "payload": base64.StdEncoding.EncodeToString([]byte("second"))}},
			{JSON: map[string]interface{}{"name": "three", "payload": base64.StdEncoding.EncodeToString([]byte("third"))}},
		},
	}

	out, err := node.Execute(context.Background(), in, map[string]interface{}{
		"file_path": filepath.Join(dir, "{{ $json.name }}.bin"),
		"field":     "payload",
		"encoding":  "base64",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out[0].Items) != 3 {
		t.Fatalf("output items = %d, want 3", len(out[0].Items))
	}

	wantFiles := map[string]string{
		"one.bin":   "first",
		"two.bin":   "second",
		"three.bin": "third",
	}
	for name, want := range wantFiles {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", name, string(got), want)
		}
	}

	// Ensure no leftover temp files in dir.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".monoagent-write-") {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}
