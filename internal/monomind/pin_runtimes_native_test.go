package monomind

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsNativeRuntime(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "codex.cmd")
	native := filepath.Join(dir, "node_modules", "@openai", "codex", "node_modules", "@openai",
		"codex-win32-x64", "vendor", "x86_64-pc-windows-msvc", "bin", "codex.exe")
	if got := windowsNativeRuntime("codex", shim); got != shim {
		t.Fatalf("no native file: got %q, want the shim", got)
	}
	if err := os.MkdirAll(filepath.Dir(native), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(native, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"codex", "CODEX.CMD", "codex.bat"} {
		if got := windowsNativeRuntime("codex", filepath.Join(dir, s)); got != native {
			t.Errorf("%s: got %q, want %q", s, got, native)
		}
	}
	if got := windowsNativeRuntime("kimi", shim); got != shim {
		t.Errorf("other runtime changed: %q", got)
	}
	other := filepath.Join(dir, "codex.exe")
	if got := windowsNativeRuntime("codex", other); got != other {
		t.Errorf("exe changed: %q", got)
	}
}
