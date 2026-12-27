package integrations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEditJSONObjectPreservesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	dir := t.TempDir()
	dotfiles := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(dotfiles, "settings.json")
	if err := os.WriteFile(realPath, []byte(`{"existing": true}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "settings.json")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}

	err := editJSONObject(linkPath, func(root map[string]json.RawMessage) error {
		root["added"] = json.RawMessage(`"ok"`)
		return nil
	})
	if err != nil {
		t.Fatalf("editJSONObject: %v", err)
	}

	fi, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("Lstat link: %v", err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s was replaced with a regular file instead of preserving the symlink", linkPath)
	}
	b, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal target: %v", err)
	}
	if got["existing"] != true || got["added"] != "ok" {
		t.Fatalf("target content = %v, want existing=true and added=ok", got)
	}
}
