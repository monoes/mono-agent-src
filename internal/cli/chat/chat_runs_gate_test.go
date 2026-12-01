package chat

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/operator"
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
	// It still reads and builds.
	for _, c := range []string{
		"monoagentcli workflow list", "monoagentcli workflow get abc", "monoagentcli workflow create n --profile p",
		"monoagentcli workflow node list abc", "monoagentcli workflow templates list", "monoagentcli workflow executions abc",
		"monoagentcli org list", "monoagentcli org create-json n", "monoagentcli org chat history x", "monomind org list",
	} {
		if !admits(prefixes, c) {
			t.Errorf("the shell denies %q", c)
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
