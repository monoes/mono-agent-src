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
	"monoagentcli org group start x",
	"monoagentcli org deny x r a",
	"monoagentcli org gate-reject x gate-1",
	"monoagentcli org chat deny x gate-1",
	"monoagentcli org create-json x --json {}",
	"monoagentcli org reload x",
	"monoagentcli workflow create x",
	"monoagentcli workflow save --file x",
	"monoagentcli workflow import --file x",
	"monoagentcli workflow generate x",
	"monoagentcli workflow versions restore x 1",
	"monoagentcli workflow versions prune x",
	"monomind org deny x r a",
	"monomind org gate-reject x g",
	"monomind org reload x",
	"monomind org memory rollback x r",
	"monomind org delete x",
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
	// It still reads and stops.
	for _, c := range []string{
		"monoagentcli workflow list", "monoagentcli workflow get abc", "monoagentcli workflow node list abc",
		"monoagentcli workflow templates list", "monoagentcli workflow executions abc", "monoagentcli workflow deactivate abc",
		"monoagentcli org list", "monoagentcli org chat history x", "monoagentcli org stop x", "monoagentcli org group status x",
		"monoagentcli org group stop x", "monomind org list", "monomind org stop x",
	} {
		if !admits(prefixes, c) {
			t.Errorf("the shell denies %q", c)
		}
	}
	// The commands the prompt names are ones it admits.
	for _, c := range promptCommand.FindAllString(chatNoRunsBashPrompt("/home/u/project", "p"), -1) {
		if !admits(prefixes, c) {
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

// Where monomind runs unsigned orgs, a live daemon starts a new scheduled one
// by itself: a chat without run execution does not create one there.
func TestChatWithoutRunsCannotScheduleAnOrgThatNeedsNoSignature(t *testing.T) {
	_, tools := runsRigTools(t)
	prev := orgenv.SigningOn
	t.Cleanup(func() { orgenv.SigningOn = prev })
	create := func(runs, signing bool, name, schedule string) error {
		orgenv.SigningOn = func(context.Context, string) bool { return signing }
		mt := tools(runs)
		mt.SetOrgProjectRoot(t.TempDir())
		_, err := mt.Execute("create_org", fmt.Sprintf(`{"name":%q,"goal":"g","schedule":%q}`, name, schedule))
		return err
	}
	if err := create(false, false, "timed", "1h"); err == nil || !strings.Contains(err.Error(), noRunsRefusal) {
		t.Errorf("a scheduled org without runs: %v", err)
	}
	for name, err := range map[string]error{
		"without a schedule":               create(false, false, "plain", ""),
		"with runs":                        create(true, false, "ran", "1h"),
		"waiting for the user's signature": create(false, true, "signed", "1h"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
