package vmbox

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Skip(string(out))
		}
	}
	return dir
}

func TestCopyInSendsABundleAndPatchIsOnlyWritten(t *testing.T) {
	d := repo(t)
	if err := os.WriteFile(filepath.Join(d, ".env"), []byte("SECRET=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fake{on: func(a []string, out io.Writer) error {
		if strings.Contains(strings.Join(a, " "), " diff ") {
			_, _ = io.WriteString(out, "diff --git a/x b/x\n")
		}
		return nil
	}}
	base, err := CopyIn(context.Background(), f, "vm", d)
	if err != nil || len(base) < 40 {
		t.Fatal(base, err)
	}
	i := f.index(t, "exec --interactive vm tee /tmp/repo.bundle")
	if !strings.HasPrefix(f.stdin[i], "# v2 git bundle") || strings.Contains(f.stdin[i], "SECRET") {
		t.Fatalf("not a clean bundle: %.40q", f.stdin[i])
	}
	f.index(t, "exec vm git clone --quiet /tmp/repo.bundle /work/repo")
	for _, l := range f.lines() {
		if strings.Contains(l, d) {
			t.Fatalf("a host path reached the guest: %s", l)
		}
	}
	out := filepath.Join(t.TempDir(), "p.patch")
	if err := TakePatch(context.Background(), f, "vm", base, out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "diff --git a/x b/x\n" {
		t.Fatalf("%q", b)
	}
	if err := TakePatch(context.Background(), f, "vm", base, out); err == nil {
		t.Fatal("overwrote a file")
	}
	if err := TakePatch(context.Background(), f, "vm", "--output=/x", out+"2"); err == nil {
		t.Fatal("bad base accepted")
	}
}
