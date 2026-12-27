package workflowio

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
)

func TestRecordImportPreservesCorruptIndex(t *testing.T) {
	home := t.TempDir()
	testhome.SetHome(t, home)
	dir := filepath.Join(home, ".monoagent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	idxPath := filepath.Join(dir, "workflow-imports.json")
	corrupt := []byte("{not valid json")
	if err := os.WriteFile(idxPath, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}

	recordImport(importIndexEntry{ID: "wf-1", Name: "Test", Source: "stdin", Hash: "abc"})

	got, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if string(got) != string(corrupt) {
		t.Fatalf("corrupt index was overwritten with %q, want preserved", string(got))
	}
}

func TestRecordImportPreservesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	home := t.TempDir()
	testhome.SetHome(t, home)
	dir := filepath.Join(home, ".monoagent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(home, "real-imports.json")
	if err := os.WriteFile(realPath, []byte("[]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	idxPath := filepath.Join(dir, "workflow-imports.json")
	if err := os.Symlink(realPath, idxPath); err != nil {
		t.Fatal(err)
	}

	recordImport(importIndexEntry{ID: "wf-1", Name: "Test", Source: "stdin", Hash: "abc"})

	fi, err := os.Lstat(idxPath)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s was replaced with a regular file instead of preserving the symlink", idxPath)
	}
	if idx := loadImportIndex(); len(idx) != 1 || idx[0].ID != "wf-1" {
		t.Fatalf("loadImportIndex = %+v, want 1 entry wf-1", idx)
	}
}
