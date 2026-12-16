package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stampMonomind is a monomind that logs its inits and, like `init --if-missing`,
// writes CLAUDE.md and .mcp.json only when absent. version is read from a file.
func stampMonomind(t *testing.T) (bin, log, version string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	d := t.TempDir()
	bin, log, version = filepath.Join(d, "monomind"), filepath.Join(d, "inits"), filepath.Join(d, "version")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '{"v":1,"version":"%s","capabilities":["agent-exec","agent-scan","org-json-v1"]}\n' "$(cat ` + version + `)"
  exit 0
fi
echo init >> ` + log + `
[ -f CLAUDE.md ] || echo hi > CLAUDE.md
[ -f .mcp.json ] || echo '{}' > .mcp.json
printf '{"created":["CLAUDE.md"],"skipped":["platform claude: .mcp.json","memory: 1 seeded"]}\n'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(version, []byte("2.29.9"), 0o644); err != nil {
		t.Fatal(err)
	}
	return bin, log, version
}

func TestInitWorkspaceOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin, log, version := stampMonomind(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(target string, wantInits int, why string) {
		t.Helper()
		if _, err := initWorkspaceOnce(context.Background(), bin, dir, target); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		b, _ := os.ReadFile(log)
		if got := strings.Count(string(b), "init"); got != wantInits {
			t.Fatalf("%s: %d inits, want %d", why, got, wantInits)
		}
	}
	run("claude", 1, "first setup")
	run("claude", 1, "same version, files there")
	run("codex", 2, "another target")
	if err := os.Remove(filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	run("claude", 3, "a setup file was removed")
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal("not repaired")
	}
	run("claude", 3, "repaired")
	if err := os.WriteFile(version, []byte("2.30.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("claude", 4, "monomind upgraded")
}

func TestInitWorkspaceOnceRefusesBinaryInFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin, log, _ := stampMonomind(t)
	dir := t.TempDir()
	if _, err := initWorkspaceOnce(context.Background(), bin, dir, "claude"); err != nil {
		t.Fatal(err)
	}
	// stamped, but the binary is now the folder's own: still refused
	if _, err := initWorkspaceOnce(context.Background(), bin, filepath.Dir(bin), "claude"); err == nil {
		t.Fatal("a binary inside the folder was accepted")
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "init") != 1 {
		t.Fatalf("ran: %s", b)
	}
}

func TestPreferOfflineMCP(t *testing.T) {
	const pinned = `{"mcpServers":{"monomind":{"command":"npx","args":["-y","--package=@monoes/monomindcli@2.29.9","monomind","mcp","start"],"env":{"a":"<&>"}},"other":{"command":"x"}}}`
	dir := t.TempDir()
	path := filepath.Join(dir, ".mcp.json")
	apply := func(in string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := preferOfflineMCP(dir); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	got := apply(pinned)
	for _, want := range []string{`"npm_config_prefer_offline": "true"`, "@monoes/monomindcli@2.29.9", `"a": "<&>"`, `"other"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for name, in := range map[string]string{
		"floating":    `{"mcpServers":{"monomind":{"command":"npx","args":["-y","monomind@latest","mcp","start"]}}}`,
		"custom":      strings.Replace(pinned, `"npx"`, `"my-npx"`, 1),
		"already set": strings.Replace(pinned, `"a":"<&>"`, `"npm_config_prefer_offline":"false"`, 1),
	} {
		if got := apply(in); got != in {
			t.Errorf("%s entry rewritten: %s", name, got)
		}
	}
}
