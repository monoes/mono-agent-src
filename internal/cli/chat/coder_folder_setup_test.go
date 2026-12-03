package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func addedVia(t *testing.T, dbPath, dir string) folderSetup {
	t.Helper()
	out, code := runCoderCLI(t, dbPath, "workspace", "added", "--cwd", dir)
	if code != 0 {
		t.Fatalf("workspace added: exit %d %s", code, out)
	}
	var s folderSetup
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return s
}

func setUpOwn(t *testing.T, dir string) {
	t.Helper()
	if _, err := initOwnFolder(context.Background(), &bytes.Buffer{}, dir, "claude"); err != nil {
		t.Fatal(err)
	}
}

// What a setup added to the user's own folder is kept, for the app to show
// whichever command ran the setup (`coder workspace added`).
func TestCoderWorkspaceAddedReportsWhatTheSetupAdded(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dbPath := newChatCLITestDB(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	ownRun(t, dir, "init", "-q")
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	os.WriteFile(filepath.Join(dir, ".claude", "mine.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("bin\n"), 0o644)

	if s := addedVia(t, dbPath, dir); s.At != "" || len(s.Added)+len(s.Inside) != 0 {
		t.Fatalf("before any setup: %+v", s)
	}
	fakeSetup(t, []string{"CLAUDE.md", ".monomind/config.yaml", ".claude/settings.json"}, testBlock,
		[]string{".claude/settings.json"})
	setUpOwn(t, dir)
	s := addedVia(t, dbPath, dir)
	if !slices.Equal(s.Added, []string{".monomind/", "CLAUDE.md"}) || !slices.Equal(s.Inside, []string{".claude/settings.json"}) ||
		!s.Git || !s.Hidden || s.Shared || s.Gitignore != ignoreMoved || s.Target != "claude" || s.At == "" ||
		s.Exclude != filepath.Join(dir, ".git", "info", "exclude") {
		t.Fatalf("after the setup: %+v", s)
	}

	// a later chat on the folder adds nothing: the record, and what the user dismissed, stays
	setUpOwn(t, dir)
	if again := addedVia(t, dbPath, dir); again.At != s.At || !slices.Equal(again.Added, s.Added) {
		t.Errorf("a setup that added nothing changed the record: %+v", again)
	}
	// one that adds more extends it
	fakeSetup(t, []string{"AGENTS.md"}, "", nil)
	setUpOwn(t, dir)
	if more := addedVia(t, dbPath, dir); more.At == s.At || !slices.Equal(more.Added, []string{".monomind/", "AGENTS.md", "CLAUDE.md"}) || len(more.Inside) != 1 {
		t.Errorf("after more was added: %+v", more)
	}
	// what the user has removed since is not listed
	for _, p := range []string{"CLAUDE.md", "AGENTS.md", ".monomind", ".claude/settings.json"} {
		if err := os.RemoveAll(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	if gone := addedVia(t, dbPath, dir); gone.At != "" || len(gone.Added)+len(gone.Inside) != 0 {
		t.Errorf("after removal: %+v", gone)
	}
}

// Outside git nothing is hidden, and what the setup reports inside folders that
// were there is listed; monoagent's own folders are not recorded.
func TestCoderWorkspaceAddedOutsideGitAndOwnState(t *testing.T) {
	dbPath := newChatCLITestDB(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("bin\n"), 0o644)
	fakeSetup(t, []string{".claude/skills/a/SKILL.md", ".claude/skills/b", ".claude/settings.json"}, testBlock,
		[]string{".claude/skills", ".claude/skills/a/SKILL.md", ".claude/skills/b", ".claude/settings.json", "../outside", "memory: seeded"})
	setUpOwn(t, dir)
	s := addedVia(t, dbPath, dir)
	if len(s.Added) != 0 || !slices.Equal(s.Inside, []string{".claude/settings.json", ".claude/skills/"}) || s.Git || s.Hidden || s.Gitignore != ignoreLeft {
		t.Fatalf("outside git: %+v", s)
	}

	home, _ := os.UserHomeDir()
	own := filepath.Join(home, ".monoagent", "profiles", "p")
	os.MkdirAll(own, 0o755)
	own, _ = filepath.EvalSymlinks(own)
	fakeSetup(t, []string{"CLAUDE.md"}, "", nil)
	setUpOwn(t, own)
	if s := addedVia(t, dbPath, own); s.At != "" {
		t.Errorf("monoagent's own folder was recorded: %+v", s)
	}
}
