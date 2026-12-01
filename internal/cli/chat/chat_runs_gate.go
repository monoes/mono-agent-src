package chat

import (
	"slices"
	"strings"
)

// A tools turn without run execution gets a narrower shell than the one with
// it (chatBashPrefixes): nothing that starts a workflow, a node or an org, or
// sends a message that can trigger an automation. The command line refuses the
// same from such a turn's shell (operator.EnvChatRuns), for a runtime that
// does not hold its shell to these prefixes.

// chatWorkflowSubcommandsWithoutRuns are the `monoagentcli workflow`
// subcommands such a turn may run: not run, retry, evaluate, activate or
// templates run. A new subcommand is denied until it is listed.
var chatWorkflowSubcommandsWithoutRuns = []string{
	"apply-fix", "cancel", "check-keys", "connect", "convert", "create", "deactivate", "delete", "disconnect",
	"evaluations", "execution", "executions", "export", "generate", "get", "import", "inputs", "list", "migrate",
	"node", "save", "save-draft", "search", "templates list", "templates search", "templates show", "templates use",
	"validate", "versions",
}

// chatRunningOrgPrefixes are the org commands of chatBashPrefixes such a turn
// loses. `org chat` keeps the subcommands that start or wake nothing.
var chatRunningOrgPrefixes = []string{
	"monoagentcli org answer", "monoagentcli org chat", "monoagentcli org resume", "monoagentcli org run", "monoagentcli org send",
	"monoagentcli org serve",
	"monomind org inbox", "monomind org resume", "monomind org resume-from", "monomind org run", "monomind org serve",
	"monomind org supervisor", "monomind org test-loop",
}

// chatShellPrefixes are the Bash commands of a tools turn.
func chatShellPrefixes(runs bool) []string {
	if runs {
		return chatBashPrefixes
	}
	var out []string
	for _, p := range chatBashPrefixes {
		if p != "monoagentcli workflow" && !slices.Contains(chatRunningOrgPrefixes, p) {
			out = append(out, p)
		}
	}
	for _, s := range []string{"approve", "deny", "history"} {
		out = append(out, "monoagentcli org chat "+s)
	}
	for _, s := range chatWorkflowSubcommandsWithoutRuns {
		out = append(out, "monoagentcli workflow "+s)
	}
	return out
}

// chatNoRunsBashPrompt tells such a turn what its shell lacks.
var chatNoRunsBashPrompt = strings.Join([]string{
	"This chat was started without run execution, so its shell cannot start anything:",
	"the workflow subcommands run, retry, evaluate, activate and templates run, and the org subcommands run, serve, resume, send, answer, chat send, chat answer and chat dismiss are denied.",
	"set_workflow_active can only switch a workflow off.",
	"A workflow subcommand comes directly after \"workflow\", before any flag.",
	"Do not look for another way: tell the user to restart the chat with runs enabled, or to run it themselves.",
}, " ")
