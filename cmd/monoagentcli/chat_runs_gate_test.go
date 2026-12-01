package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/monomind"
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

// Every command that starts something running is refused to a chat without
// run execution, before it opens or starts anything; the calls of them that
// start nothing are not.
func TestAChatWithoutRunsIsRefusedEveryRunVerb(t *testing.T) {
	home, cfg := persistTestEnv(t)
	flow := filepath.Join(t.TempDir(), "wf.json")
	if err := os.WriteFile(flow, []byte(`{"name":"armed","is_active":true,"nodes":[],"connections":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	chatShell(t, false)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	for _, args := range [][]string{
		{"workflow", "retry", "x"},
		{"workflow", "evaluate", "x"},
		{"workflow", "templates", "run", "x"},
		{"workflow", "activate", "x"},
		{"node", "run", "core.set"},
		{"org", "run", "x"},
		{"org", "serve"},
		{"org", "resume", "x"},
		{"org", "send", "x", "--body", "hi"},
		{"org", "chat", "send", "x", "--", "hi"},
		{"org", "answer", "x", "q", "yes"},
		{"org", "chat", "answer", "x", "q", "--", "yes"},
		{"org", "chat", "dismiss", "x", "q"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err == nil || !strings.Contains(err.Error(), "without run execution") {
			t.Errorf("%v: err = %v\n%s", args, err, out)
		}
	}
	for _, args := range [][]string{
		{"workflow", "create", "blank"},
		{"workflow", "templates", "list"},
		{"org", "serve", "--stop"},
	} {
		if out, err := chatCLI(t, home, cfg.DBPath, args...); err != nil && strings.Contains(err.Error(), "without run execution") {
			t.Errorf("%v is refused: %v\n%s", args, err, out)
		}
	}
	// A new workflow can't be created switched on either (an agent's never is).
	for _, args := range [][]string{
		{"workflow", "create", "armed", "--active"},
		{"workflow", "save", "--file", flow},
		{"workflow", "import", "--file", flow},
	} {
		out, err := chatCLI(t, home, cfg.DBPath, args...)
		t.Logf("%v: err = %v\n%s", args, err, out)
	}
	db, err := storage.NewDatabase(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var active int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM workflows WHERE is_active = 1`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Errorf("a chat without runs left %d workflows switched on", active)
	}
}

// A renamed command must not drop out of the gate unnoticed.
func TestChatRunCommandsExist(t *testing.T) {
	root := newRootCmd()
	for path, flag := range chatRunCommands {
		c, _, err := root.Find(strings.Fields(path))
		if err != nil || c.CommandPath() != "monoagentcli "+path || c.RunE == nil {
			t.Errorf("%q names no command that runs", path)
			continue
		}
		if flag != "" && c.Flags().Lookup(flag) == nil {
			t.Errorf("%q has no --%s", path, flag)
		}
	}
}

// Where monomind runs unsigned orgs, a live daemon starts a new scheduled one
// by itself: a chat without run execution does not create one there.
func TestAChatWithoutRunsCannotCreateAScheduledOrgThatNeedsNoSignature(t *testing.T) {
	home, cfg := persistTestEnv(t)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	prev := orgenv.SigningOn
	t.Cleanup(func() { orgenv.SigningOn = prev })
	chatShell(t, false)
	create := func(signing bool, name, schedule string) error {
		orgenv.SigningOn = func(context.Context, string) bool { return signing }
		_, err := chatCLI(t, home, cfg.DBPath, "org", "create-json", name, "--json",
			fmt.Sprintf(`{"name":%q,"goal":"g","status":"stopped","schedule":%s,"roles":[]}`, name, schedule))
		return err
	}
	refused := func(err error) bool { return err != nil && strings.Contains(err.Error(), "without run execution") }
	if err := create(false, "timed", `"1h"`); !refused(err) {
		t.Errorf("a scheduled org: %v", err)
	}
	if err := create(false, "plain", `null`); refused(err) {
		t.Errorf("an org without a schedule: %v", err)
	}
	if err := create(true, "waits", `"1h"`); refused(err) {
		t.Errorf("an org that waits for the user's signature: %v", err)
	}
	chatShell(t, true)
	if err := create(false, "ran", `"1h"`); refused(err) {
		t.Errorf("a chat with runs: %v", err)
	}
}
