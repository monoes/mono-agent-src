package dynorg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveTreeKeepsDetachedHeadWithUnreachableCommit(t *testing.T) {
	ctx := context.Background()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitRun(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v in %s: %v", args, dir, err)
		}
		return strings.TrimSpace(out)
	}
	runGit(repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "add", "a.txt")
	runGit(repo, "-c", "user.name=test", "-c", "user.email=test@localhost", "-c", "commit.gpgsign=false", "commit", "-m", "init")

	base := filepath.Join(repo, WorktreeDirName)
	wt := filepath.Join(base, "w1")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "worktree", "add", "-b", "worker-branch", wt)

	// Detach HEAD in the worktree and make a commit not on any local branch.
	runGit(wt, "checkout", "--detach", "HEAD")
	if err := os.WriteFile(filepath.Join(wt, "work.txt"), []byte("important\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(wt, "add", "work.txt")
	runGit(wt, "-c", "user.name=test", "-c", "user.email=test@localhost", "-c", "commit.gpgsign=false", "commit", "-m", "detached work")

	res := removeTree(ctx, repo, base, wt, "worker-branch")
	if res.Removed {
		t.Fatalf("expected detached-HEAD worktree with unreachable commit to be kept, got Removed=true: %+v", res)
	}
	if !strings.Contains(res.Error, "detached HEAD") {
		t.Fatalf("expected error mentioning detached HEAD, got: %q", res.Error)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree directory was deleted: %v", err)
	}
}
