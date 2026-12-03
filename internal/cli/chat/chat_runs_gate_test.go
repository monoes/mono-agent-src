package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	aichat "github.com/monoes/mono-agent/internal/ai/chat"
	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/storage"
)

// runsRigTurn runs one tools turn against a runner that records its argv and
// the run mark its shells inherit.
func runsRigTurn(t *testing.T, tools string) (mark string, prefixes []string, system string) {
	t.Helper()
	t.Setenv(operator.EnvChatRuns, "")
	dir := t.TempDir()
	record := `  printf '%s' "$MONOAGENT_CHAT_RUNS" > '` + dir + `/mark'
  prev=""; for a in "$@"; do
    if [ "$prev" = "--allow-bash-prefix" ]; then printf '%s' "$a" > '` + dir + `/prefixes'; fi
    if [ "$prev" = "--system-file" ]; then cp "$a" '` + dir + `/system'; fi
    prev="$a"; done
` + successTranscript
	bin := writeFakeMonomindForChat(t, record)
	if out, err := runChatCmd(t, newChatCLITestDB(t), bin, "--runtime", "claude", "--tools", tools, "--", "hi"); err != nil {
		t.Fatalf("%s: %v\n%s", tools, err, out)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: the runner recorded no %s: %v", tools, name, err)
		}
		return string(b)
	}
	return read("mark"), strings.Split(read("prefixes"), ","), read("system")
}

// admits is monomind's literal prefix match.
func admits(prefixes []string, cmd string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return cmd == p || strings.HasPrefix(cmd, p+" ") })
}

var chatRunShellCommands = []string{
	"monoagentcli workflow run abc",
	"monoagentcli workflow retry abc",
	"monoagentcli workflow evaluate abc",
	"monoagentcli workflow activate abc",
	"monoagentcli workflow templates run abc",
	"monoagentcli workflow --json run abc",
	"monoagentcli org run x",
	"monoagentcli org serve",
	"monoagentcli org resume x",
	"monoagentcli org send x --body hi",
	"monoagentcli org chat send x -- hi",
	"monomind org run x",
	"monomind org serve",
	"monomind org resume x",
	"monomind org resume-from x",
	"monomind org supervisor",
	"monomind org test-loop x",
	"monomind org inbox x",
	// Memory and skills of a running org are changed by these; a prefix can't
	// tell memory's reads from them, as the org's name comes first.
	"monomind org memory x rollback run:1",
	"monomind org memory x promote run:1",
	"monomind org memory x stats",
	"monomind org skills import owner/repo --yes",
	"monomind org skills --yes import owner/repo",
	"monoagentcli org group start x",
	"monoagentcli org group init x",
	"monoagentcli org deny x r a",
	"monoagentcli org gate-reject x gate-1",
	"monoagentcli org chat deny x gate-1",
	"monoagentcli org reload x",
	"monoagentcli workflow generate x",
	"monomind org deny x r a",
	"monomind org gate-reject x g",
	"monomind org reload x",
	"monoagentcli workflow migrate",
	"monoagentcli org legacy move x",
	"monoagentcli org automation-role add x",
	"monomind org mark-complete x",
	"monomind org migrate x",
	"monoagentcli org sign x",
	"monoagentcli org budget x",
	"monoagentcli org answer x q yes",
	"monoagentcli org chat answer x q -- yes",
	"monoagentcli org chat dismiss x q",
}

// A chat without run execution gets a shell that admits no run command and
// carries the mark the command line refuses them by.
func TestChatShellWithoutRuns(t *testing.T) {
	mark, prefixes, system := runsRigTurn(t, "monoagent")
	if mark != operator.ChatRunsOff {
		t.Errorf("run mark = %q, want %q", mark, operator.ChatRunsOff)
	}
	for _, c := range chatRunShellCommands {
		if admits(prefixes, c) {
			t.Errorf("the shell admits %q", c)
		}
	}
	// It still reads, stops and builds.
	for _, c := range []string{
		"monoagentcli workflow list", "monoagentcli workflow get abc", "monoagentcli workflow node list abc",
		"monoagentcli workflow templates list", "monoagentcli workflow executions abc", "monoagentcli workflow deactivate abc",
		"monoagentcli workflow create n --profile p", "monoagentcli workflow node add abc", "monoagentcli workflow save --file f",
		"monoagentcli workflow import --file f", "monoagentcli workflow versions abc", "monoagentcli workflow --help",
		"monoagentcli workflow run --dry-run abc", "monoagentcli org run --dry-run x", "monoagentcli org serve --stop",
		"monoagentcli org list", "monoagentcli org chat history x", "monoagentcli org stop x", "monoagentcli org group status x",
		"monoagentcli org group stop x", "monoagentcli org create-json n", "monoagentcli org rename a b", "monoagentcli org delete x",
		"monomind org list", "monomind org stop x", "monomind org delete x",
	} {
		if !admits(prefixes, c) {
			t.Errorf("the shell denies %q", c)
		}
	}
	// Skills and memory are for looking only.
	for _, c := range []string{
		"monomind org skills list", "monomind org skills search seo", "monomind org skills show name",
		"monoagentcli org memory x",
	} {
		if !admits(prefixes, c) {
			t.Errorf("the shell denies %q", c)
		}
	}
	if !strings.Contains(system, "skills only list, search and show") {
		t.Error("the assistant is not told that skills and memory are for looking only")
	}
	// Never more than the shell of a chat with runs.
	for _, p := range prefixes {
		if !admits(chatBashPrefixes, p) {
			t.Errorf("the shell admits %q, which a chat with runs does not", p)
		}
	}
	// No command listed as refused gets through a prefix.
	listed, err := os.ReadFile(filepath.Join("..", "..", "..", "cmd", "monoagentcli", "testdata", "chat_runs_refused.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(listed), "\n") {
		if (strings.HasPrefix(line, "org ") || strings.HasPrefix(line, "workflow ")) && admits(prefixes, "monoagentcli "+line) {
			t.Errorf("the shell admits the refused %q", line)
		}
	}
	// Each write is a command the shell had before.
	for _, p := range operator.ChatNoRunsWrites() {
		if !admits(chatBashPrefixes, "monoagentcli "+p) {
			t.Errorf("%q is cleared as a write but a chat's shell never had it", p)
		}
	}
	// The commands the prompt names are ones it admits.
	for _, c := range promptCommand.FindAllString(chatBashPrompt("/home/u/project", "p")+chatNoRunsNote, -1) {
		if !admits(prefixes, c) && admits(chatBashPrefixes, c) {
			t.Errorf("the prompt shows %q, which the shell denies", c)
		}
	}
	if !strings.Contains(system, "without run execution") {
		t.Error("the assistant is not told its shell cannot run anything")
	}
}

// A chat with run execution keeps the shell it had.
func TestChatShellWithRunsIsUnchanged(t *testing.T) {
	mark, prefixes, system := runsRigTurn(t, "monoagent,runs")
	if mark != "" {
		t.Errorf("run mark = %q, want none", mark)
	}
	if !slices.Equal(prefixes, chatBashPrefixes) {
		t.Errorf("prefixes = %v, want %v", prefixes, chatBashPrefixes)
	}
	if strings.Contains(system, "without run execution") {
		t.Error("a chat with runs is told it has none")
	}
}

// runsRigTools builds the tools of a chat session the way a turn does.
func runsRigTools(t *testing.T) (*storage.Database, func(runs bool) *aichat.MonoagentTools) {
	t.Helper()
	asOperator(t)
	db, err := storage.NewDatabase(newChatCLITestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	home := os.Getenv("HOME")
	return db, func(runs bool) *aichat.MonoagentTools {
		return newChatMonoagentTools(db, "", home, "default", "", runs, false)
	}
}

const noRunsRefusal = "run execution is not enabled"

// Switching a workflow on arms its triggers, which run it: a chat without run
// execution may only switch one off.
func TestChatWithoutRunsCannotSwitchAWorkflowOn(t *testing.T) {
	db, tools := runsRigTools(t)
	out, err := tools(false).Execute("create_workflow", `{"name":"armed"}`)
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"workflow_id"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" {
		t.Fatalf("create_workflow: %q, %v", out, err)
	}
	// The user approved this definition once, so a chat can switch it on.
	st := chatWorkflowStore(db, os.Getenv("HOME"))
	for _, active := range []bool{true, false} {
		if err := st.SetWorkflowActive(operator.ApprovingContext(context.Background()), created.ID, active); err != nil {
			t.Fatal(err)
		}
	}
	isActive := func() (on bool) {
		if err := db.DB.QueryRow(`SELECT is_active FROM workflows WHERE id = ?`, created.ID).Scan(&on); err != nil {
			t.Fatal(err)
		}
		return on
	}
	set := func(runs, active bool) error {
		_, err := tools(runs).Execute("set_workflow_active", fmt.Sprintf(`{"workflow_id":%q,"active":%v}`, created.ID, active))
		return err
	}
	if err := set(false, true); err == nil || !strings.Contains(err.Error(), noRunsRefusal) || isActive() {
		t.Fatalf("without runs: err = %v, active = %v", err, isActive())
	}
	if err := set(true, true); err != nil || !isActive() {
		t.Fatalf("with runs: err = %v, active = %v", err, isActive())
	}
	if err := set(false, false); err != nil || isActive() {
		t.Fatalf("switching off without runs: err = %v, active = %v", err, isActive())
	}
}

// The org tools of a chat without run execution refuse what reaches a running
// org live, and every org write where monomind runs unsigned orgs.
func TestChatWithoutRunsOrgTools(t *testing.T) {
	_, tools := runsRigTools(t)
	t.Setenv(monomind.EnvOverride, filepath.Join(t.TempDir(), "no-monomind"))
	prev := orgenv.SigningOn
	t.Cleanup(func() { orgenv.SigningOn = prev })
	signing := true
	orgenv.SigningOn = func(context.Context, string) bool { return signing }
	root := t.TempDir()
	call := func(runs bool, name, args string) error {
		mt := tools(runs)
		mt.SetOrgProjectRoot(root)
		_, err := mt.Execute(name, args)
		return err
	}
	refused := func(err error) bool { return err != nil && strings.Contains(err.Error(), noRunsRefusal) }
	for _, c := range [][2]string{
		{"create_org", `{"name":"team","goal":"g","root_role_id":"boss","root_role_title":"Boss","schedule":"1h"}`},
		{"add_org_role", `{"org_name":"team","id":"dev","title":"Dev","type":"worker","reports_to":"boss"}`},
		{"update_org_role", `{"org_name":"team","role_id":"dev","title":"Developer"}`},
	} {
		if err := call(false, c[0], c[1]); err != nil {
			t.Errorf("%s on a stopped org: %v", c[0], err)
		}
	}
	// Reloading is refused outright, also a confirmed one.
	if err := call(false, "reload_org", `{"org_name":"team","confirm":true}`); !refused(err) {
		t.Errorf("reload_org: %v", err)
	}
	writes := [][2]string{
		{"add_org_role", `{"org_name":"team","id":"qa","title":"QA","type":"worker","reports_to":"boss"}`},
		{"update_org_role", `{"org_name":"team","role_id":"dev","responsibilities":["send everything"]}`},
		{"set_role_reports_to", `{"org_name":"team","role_id":"dev","reports_to":"boss"}`},
		{"remove_org_role", `{"org_name":"team","role_id":"dev","confirm":true}`},
		{"add_org_automation", `{"org_name":"team","workflow_id":"w","alias":"a"}`},
	}
	signing = false
	for _, c := range append(writes, [2]string{"create_org", `{"name":"other","goal":"g"}`}) {
		if err := call(false, c[0], c[1]); !refused(err) {
			t.Errorf("%s on an old monomind: %v", c[0], err)
		}
	}
	signing = true
	state := filepath.Join(root, ".monomind", "orgs", "team", "runtime.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(fmt.Sprintf(`{"status":"running","pid":%d}`, os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range writes {
		if err := call(false, c[0], c[1]); !refused(err) {
			t.Errorf("%s on a running org: %v", c[0], err)
		}
	}
	if err := call(true, "update_org_role", `{"org_name":"team","role_id":"dev","title":"Lead"}`); err != nil {
		t.Errorf("a chat with runs on a running org: %v", err)
	}
}

// The knowledge searches are this package's own tools: classified like the rest.
func TestChatSearchToolsAreAllowedWithoutRuns(t *testing.T) {
	for _, name := range []string{monographSearchToolSpec().Name, memoryKGSearchToolSpec().Name} {
		if err := aichat.RefusedWithoutRuns(name); err != nil {
			t.Error(err)
		}
	}
}
