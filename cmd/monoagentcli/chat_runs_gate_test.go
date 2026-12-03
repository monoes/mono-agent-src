package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/org"
	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/cli/profilegate"
	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/profiledir"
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

// chatTestEnv is persistTestEnv with the database where the command line
// looks by default, which is the one a chat's shell may use.
func chatTestEnv(t *testing.T) (string, *globalConfig) {
	t.Helper()
	home, cfg := persistTestEnv(t)
	cfg.DBPath = filepath.Join(home, ".monoagent", "monoagent.db")
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		t.Fatal(err)
	}
	writeMigratedDB(t, cfg.DBPath) // with the profile 'default' the tests name
	return home, cfg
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
	home, cfg := chatTestEnv(t)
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
	other := filepath.Join(t.TempDir(), "other.db")
	if out, err := chatCLI(t, home, other, "workflow", "list"); err == nil || !strings.Contains(err.Error(), "without run execution") {
		t.Errorf("another database: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"workflow", "export", wf.ID},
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
// execution, before it opens or starts anything.
func TestAChatWithoutRunsIsRefusedEveryRunVerb(t *testing.T) {
	home, cfg := chatTestEnv(t)
	chatShell(t, false)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	for _, args := range [][]string{
		{"workflow", "retry", "x"},
		{"workflow", "evaluate", "x"},
		{"workflow", "templates", "run", "x"},
		{"workflow", "activate", "x"},
		{"workflow", "generate", "x"},
		{"workflow", "migrate"},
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
		{"org", "group", "init", "x"},
		{"workflow", "export", "x", "--output", "x.json"},
		{"workflow", "list", "--log-file", "x.log"},
		{"org", "deny", "x", "role", "act"},
		{"org", "gate-reject", "x", "gate-1"},
		{"org", "chat", "deny", "x", "gate-1"},
		{"org", "reload", "x"},
		{"org", "legacy", "move", "x"},
		{"org", "automation-role", "add", "x", "--alias", "a", "--reports-to", "boss"},
		{"org", "automation-role", "rotate", "x", "--role", "r"},
		{"org", "run", "x", "--dry-run=false"},
		{"org", "serve", "--stop", "--stop=false"},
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
		case slices.Contains(operator.ChatNoRunsClassTwice(), path):
			t.Errorf("%q is classified both as a read and as a write", path)
		case allowed && refused[path]:
			t.Errorf("%q is both allowed and listed as refused", path)
		case !allowed && !refused[path]:
			t.Errorf("%q is not classified for a chat without run execution: add it to operator.chatNoRunsReads if it only reads "+
				"or stops, to chatNoRunsWrites only if what it changes can't start, arm or wake a run, else to testdata/chat_runs_refused.txt", path)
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

// A chat without run execution still builds through its shell what it could
// before, and nothing it builds is switched on.
func TestAChatWithoutRunsStillBuildsFromItsShell(t *testing.T) {
	home, cfg := chatTestEnv(t)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	prev := orgenv.SigningOn
	t.Cleanup(func() { orgenv.SigningOn = prev })
	orgenv.SigningOn = func(context.Context, string) bool { return true }
	chatShell(t, false)
	do := func(args ...string) string {
		t.Helper()
		out, err := chatCLI(t, home, cfg.DBPath, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	id := func(out string) string {
		t.Helper()
		var v struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(out), &v); err != nil || v.ID == "" {
			t.Fatalf("no id in %q (%v)", out, err)
		}
		return v.ID
	}
	file := func(name, doc string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	wf := id(do("workflow", "create", "built", "--json"))
	start := id(do("workflow", "node", "add", wf, "--type", "trigger.manual", "--name", "Start", "--json"))
	set := id(do("workflow", "node", "add", wf, "--type", "core.set", "--name", "Set", "--json"))
	do("workflow", "connect", wf, "--from", start+":main", "--to", set+":main")
	do("workflow", "node", "set", wf, set, "--name", "Renamed")
	do("workflow", "node", "remove", wf, set)
	do("workflow", "validate", wf)
	armed := `{"name":%q,"is_active":true,"nodes":[{"id":"t","type":"trigger.schedule","name":"S","config":{"cron":"* * * * *"}}],"connections":[]}`
	do("workflow", "save", "--file", file("save.json", fmt.Sprintf(armed, "saved")))
	do("workflow", "import", "--file", file("import.json", fmt.Sprintf(armed, "imported")))
	do("workflow", "create", "asked-active", "--active")
	do("workflow", "templates", "use", workflow.ListTemplates()[0].ID)
	do("workflow", "delete", wf, "--yes")

	do("org", "create-json", "team", "--json", `{"name":"team","goal":"g","status":"stopped","schedule":"1h","roles":[{"id":"boss","title":"Boss","type":"coordinator","reports_to":null}]}`)
	do("org", "rename", "team", "crew")

	db, err := storage.NewDatabase(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var total, active int
	if err := db.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(is_active), 0) FROM workflows`).Scan(&total, &active); err != nil {
		t.Fatal(err)
	}
	if total < 4 || active != 0 {
		t.Errorf("%d workflows, %d switched on; want at least 4 and none", total, active)
	}
	files, err := filepath.Glob(filepath.Join(home, ".monoagent", "workflows", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflow files (%v)", err)
	}
	for _, f := range files {
		var doc struct {
			IsActive bool `json:"is_active"`
		}
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &doc) != nil || doc.IsActive {
			t.Errorf("%s: switched on or unreadable (%v)", f, err)
		}
	}

	// Where monomind runs unsigned orgs, writing one is refused.
	orgenv.SigningOn = func(context.Context, string) bool { return false }
	if out, err := chatCLI(t, home, cfg.DBPath, "org", "create-json", "old", "--json", `{"name":"old"}`); err == nil || !strings.Contains(err.Error(), "without run execution") {
		t.Errorf("create-json on an old monomind: %v\n%s", err, out)
	}
}

// An org a chat without run execution rewrites must be stopped, and wait for
// the user's signature before it runs again.
func TestAChatWithoutRunsRewritesNoRunningOrOldOrg(t *testing.T) {
	home, cfg := chatTestEnv(t)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	prev := orgenv.SigningOn
	t.Cleanup(func() { orgenv.SigningOn = prev })
	signing := true
	orgenv.SigningOn = func(context.Context, string) bool { return signing }
	run := func(args ...string) error {
		_, err := chatCLI(t, home, cfg.DBPath, args...)
		return err
	}
	doc := `{"name":"team","goal":"g","status":"stopped","schedule":null,"roles":[{"id":"boss","title":"Boss","type":"coordinator","reports_to":null}]}`
	chatShell(t, false)
	if err := run("org", "create-json", "team", "--json", doc); err != nil {
		t.Fatal(err)
	}
	db, err := storage.NewDatabase(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	root := profiledir.Root(db.DB, "default")
	db.Close()
	writes := [][]string{
		{"org", "create-json", "team", "--json", doc},
		{"org", "rename", "team", "crew"},
		{"org", "reconcile"},
		{"org", "automation", "add", "team", "--workflow", "w", "--alias", "a"},
		{"org", "automation", "remove", "team", "--alias", "a"},
		{"org", "automation-role", "remove", "team", "--role", "r"},
		{"org", "grant", "remove", "team", "--role", "r", "--automation", "a"},
	}
	refused := func(why string) {
		t.Helper()
		for _, args := range writes {
			if err := run(args...); err == nil || !strings.Contains(err.Error(), "without run execution") {
				t.Errorf("%s: %v: %v", why, args, err)
			}
		}
	}
	signing = false
	refused("an old monomind")
	signing = true
	state := filepath.Join(root, ".monomind", "orgs", "team", "runtime.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(fmt.Sprintf(`{"status":"running","pid":%d}`, os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a running org")
	// With runs the same writes are not refused by this rule.
	chatShell(t, true)
	if err := run("org", "create-json", "team", "--json", doc); err != nil {
		t.Errorf("with runs: %v", err)
	}
}

// A renamed org command must not drop out of the document rule.
func TestEveryOrgDocumentWriteOfAChatExists(t *testing.T) {
	root := newRootCmd()
	for _, path := range org.ChatOrgDocumentWrites() {
		full := "org " + path
		c, _, err := root.Find(strings.Fields(full))
		if err != nil || c.CommandPath() != "monoagentcli "+full || c.RunE == nil {
			t.Errorf("%q names no command", full)
		}
		if _, ok := operator.ChatNoRunsCommand(full); !ok {
			t.Errorf("%q is refused anyway, or not classified", full)
		}
	}
}

// The logger opens --log-file before any command is judged: for a chat without
// run execution it is not opened at all, so nothing is appended to it.
func TestAChatWithoutRunsOpensNoLogFile(t *testing.T) {
	_, cfg := chatTestEnv(t)
	path := filepath.Join(t.TempDir(), "named.log")
	args := []string{"--profile", "default", "workflow", "list", "--db-path", cfg.DBPath, "--log-level", "debug"}
	for _, flag := range [][]string{{"--log-file", path}, {"--log-file=" + path}} {
		chatShell(t, false)
		var out, errOut bytes.Buffer
		captureStdout(t, func() {
			if code := run(append(append([]string(nil), args...), flag...), &out, &errOut); code == 0 {
				t.Errorf("%v: exit 0", flag)
			}
		})
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%v: the file was opened (%v)", flag, err)
		}
	}
	logging.Init(nil, func(string) string { return "" }, os.Stderr)
}
