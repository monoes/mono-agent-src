package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/testhome"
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
	testhome.SetHome(t, t.TempDir())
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
	testhome.SetHome(t, t.TempDir())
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

func TestInitWorkspaceOnceSerializesConcurrentCallers(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	bin, _, _ := stampMonomind(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var inFlight, maxInFlight, totalCalls atomic.Int32
	orig := runMonomindInit
	t.Cleanup(func() { runMonomindInit = orig })
	runMonomindInit = func(ctx context.Context, bin, dir, target string) (*monomind.WorkspaceInit, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		totalCalls.Add(1)
		time.Sleep(120 * time.Millisecond)
		inFlight.Add(-1)
		return orig(ctx, bin, dir, target)
	}

	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := initWorkspaceOnce(context.Background(), bin, dir, "claude")
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent initWorkspaceOnce failed: %v", err)
	}
	if maxInFlight.Load() != 1 {
		t.Fatalf("max concurrent inits = %d, want 1", maxInFlight.Load())
	}
	if totalCalls.Load() != 1 {
		t.Fatalf("total init calls = %d, want 1 (other 5 should reuse stamp after lock)", totalCalls.Load())
	}
}

func TestInitWorkspaceOnceUpgradeTimeoutBacksOff(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	bin, _, version := stampMonomind(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Initial setup at 2.29.9 succeeds and writes the stamp.
	if _, err := initWorkspaceOnce(context.Background(), bin, dir, "claude"); err != nil {
		t.Fatalf("initial setup: %v", err)
	}

	// Upgrade monomind to 2.30.0, and simulate a slow upgrade init that times out.
	if err := os.WriteFile(version, []byte("2.30.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	origNow := initNow
	t.Cleanup(func() { initNow = origNow })
	initNow = func() time.Time { return now }

	var calls atomic.Int32
	origInit := runMonomindInit
	t.Cleanup(func() { runMonomindInit = origInit })
	runMonomindInit = func(ctx context.Context, bin, dir, target string) (*monomind.WorkspaceInit, error) {
		calls.Add(1)
		return nil, context.DeadlineExceeded
	}

	// First call after upgrade attempts init, times out, records backoff, returns existing setup.
	if _, err := initWorkspaceOnce(context.Background(), bin, dir, "claude"); err != nil {
		t.Fatalf("first upgrade call: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls after first timeout = %d, want 1", got)
	}

	// Subsequent calls within the backoff window return immediately without calling init again.
	for i := 0; i < 3; i++ {
		if _, err := initWorkspaceOnce(context.Background(), bin, dir, "claude"); err != nil {
			t.Fatalf("backoff call %d: %v", i, err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls during backoff = %d, want 1", got)
	}

	// After the backoff expires, init is retried and clears backoff on success.
	now = now.Add(upgradeRetryBackoff + time.Second)
	runMonomindInit = func(ctx context.Context, bin, dir, target string) (*monomind.WorkspaceInit, error) {
		calls.Add(1)
		return origInit(ctx, bin, dir, target)
	}
	if _, err := initWorkspaceOnce(context.Background(), bin, dir, "claude"); err != nil {
		t.Fatalf("post-backoff call: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after backoff = %d, want 2", got)
	}
}
