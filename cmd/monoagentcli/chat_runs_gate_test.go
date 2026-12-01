package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/profilegate"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/workflow"
)

// chatShell makes the process the shell of a chat turn: an agent's, with the
// mark the chat sets when it was started without run execution (runs false).
func chatShell(t *testing.T, runs bool) {
	t.Helper()
	asOperatorProcess(t)
	t.Setenv("CLAUDECODE", "1")
	mark := "off"
	if runs {
		mark = ""
	}
	t.Setenv("MONOAGENT_CHAT_RUNS", mark)
}

func chatCLI(t *testing.T, home, dbPath string, args ...string) (string, error) {
	t.Helper()
	var err error
	out := captureStdout(t, func() {
		root := newRootCmd()
		root.SetArgs(append(withTestProfile(args), "--db-path", dbPath))
		err = root.Execute()
	})
	return out, err
}

// A chat started without run execution reaches the CLI through its scoped
// Bash: it must not start a run there that its run_workflow tool refuses.
func TestAChatWithoutRunsCannotRunAWorkflowFromItsShell(t *testing.T) {
	home, cfg := persistTestEnv(t)
	var wf workflow.Workflow
	if err := json.Unmarshal([]byte(runWorkflowSubcmd(t, cfg, "create", "plain")), &wf); err != nil {
		t.Fatal(err)
	}
	runWorkflowSubcmd(t, cfg, "node", "add", wf.ID, "--type", "trigger.manual", "--name", "Start")
	runWorkflowSubcmd(t, cfg, "activate", wf.ID)
	runs := func() (n int) {
		db, err := storage.NewDatabase(cfg.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM workflow_executions WHERE workflow_id = ?`, wf.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	chatShell(t, false)
	for _, args := range [][]string{
		{"workflow", "run", wf.ID, "--timeout", "30s"},
		{"workflow", "run", wf.ID, "--no-wait"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err == nil || !strings.Contains(err.Error(), "without run execution") {
			t.Errorf("%v: err = %v\n%s", args, err, out)
		}
	}
	if n := runs(); n != 0 {
		t.Fatalf("a chat without runs started %d runs", n)
	}
	// Looking is not running.
	for _, args := range [][]string{
		{"workflow", "list"},
		{"workflow", "run", wf.ID, "--dry-run"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err != nil {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
	if n := runs(); n != 0 {
		t.Fatalf("a dry run started %d runs", n)
	}

	// With the opt-in the chat's shell runs it as before.
	chatShell(t, true)
	if out, err := chatCLI(t, home, cfg.DBPath, "workflow", "run", wf.ID, "--timeout", "30s"); err != nil {
		t.Fatalf("a chat with runs: %v\n%s", err, out)
	}
	if n := runs(); n != 1 {
		t.Fatalf("a chat with runs started %d runs, want 1", n)
	}
	// Switching off is not running either.
	chatShell(t, false)
	if out, err := chatCLI(t, home, cfg.DBPath, "workflow", "deactivate", wf.ID); err != nil {
		t.Errorf("deactivate: %v\n%s", err, out)
	}
}

// Whatever can start, wake or arm a run is refused to a chat without run
// execution, before it opens or starts anything, and so is every change: its
// shell only reads and stops.
func TestAChatWithoutRunsIsRefusedEveryRunVerb(t *testing.T) {
	home, cfg := persistTestEnv(t)
	chatShell(t, false)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	for _, args := range [][]string{
		{"workflow", "retry", "x"},
		{"workflow", "evaluate", "x"},
		{"workflow", "templates", "run", "x"},
		{"workflow", "activate", "x"},
		{"workflow", "create", "armed", "--active"},
		{"workflow", "save", "--file", "x.json"},
		{"workflow", "import", "--file", "x.json"},
		{"workflow", "generate", "x"},
		{"workflow", "versions", "restore", "x", "1"},
		{"node", "run", "core.set"},
		{"org", "run", "x"},
		{"org", "serve"},
		{"org", "resume", "x"},
		{"org", "send", "x", "--body", "hi"},
		{"org", "chat", "send", "x", "--", "hi"},
		{"org", "answer", "x", "q", "yes"},
		{"org", "chat", "answer", "x", "q", "--", "yes"},
		{"org", "chat", "dismiss", "x", "q"},
		{"org", "group", "start", "x"},
		{"org", "deny", "x", "role", "act"},
		{"org", "gate-reject", "x", "gate-1"},
		{"org", "chat", "deny", "x", "gate-1"},
		{"org", "create-json", "x", "--json", "{}"},
		{"org", "reload", "x"},
		{"daemon"},
		{"record", "replay", "x"},
		{"automation", "test", "x"},
		{"mcp", "--allow-mutations"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err == nil || !strings.Contains(err.Error(), "without run execution") {
			t.Errorf("%v: err = %v\n%s", args, err, out)
		}
	}
	for _, args := range [][]string{
		{"workflow", "list"},
		{"workflow", "templates", "list"},
		{"workflow", "deactivate", "x"},
		{"org", "list"},
		{"org", "stop", "x"},
		{"org", "pause", "x"},
		{"org", "serve", "--stop"},
		{"org", "group", "status", "x"},
		{"org", "group", "stop", "x"},
		{"ref", "tasks"},
		{"version"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err != nil && strings.Contains(err.Error(), "without run execution") {
			t.Errorf("%v is refused: %v\n%s", args, err, out)
		}
	}
}

// Every command is classified for a chat without run execution: allowed
// because it only reads or stops (operator.ChatNoRunsCommand), or listed as
// refused. A new command fails here until someone decides which it is. The
// gate refuses it meanwhile.
func TestEveryCommandIsClassifiedForAChatWithoutRuns(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "chat_runs_refused.txt"))
	if err != nil {
		t.Fatal(err)
	}
	refused := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			refused[line] = true
		}
	}
	seen := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			walk(sub)
		}
		if !c.HasParent() || c.Annotations[profilegate.GroupAnnotation] == "true" || (c.Run == nil && c.RunE == nil) {
			return
		}
		path := strings.TrimPrefix(c.CommandPath(), "monoagentcli ")
		seen[path] = true
		flag, allowed := operator.ChatNoRunsCommand(path)
		switch {
		case allowed && refused[path]:
			t.Errorf("%q is both allowed and listed as refused", path)
		case !allowed && !refused[path]:
			t.Errorf("%q is not classified for a chat without run execution: add it to operator.chatNoRunsCommands only if it "+
				"reads or stops something, else to testdata/chat_runs_refused.txt", path)
		case flag != "" && c.Flags().Lookup(flag) == nil:
			t.Errorf("%q has no --%s", path, flag)
		}
	}
	walk(newRootCmd())
	// A renamed command must not leave its allowance behind.
	for _, path := range operator.ChatNoRunsCommands() {
		if !seen[path] {
			t.Errorf("%q is allowed but names no command", path)
		}
	}
}
