package chat

import (
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/operator"
)

// A tools turn without run execution gets the shell of one with it
// (chatBashPrefixes) minus whatever can start, arm or wake a run. The command
// line refuses the same from such a turn's shell (operator.EnvChatRuns), for a
// runtime that does not hold its shell to these prefixes.

// chatMonomindOrgWithoutRuns are the `monomind org` subcommands such a turn
// keeps: not run, serve, resume, resume-from, supervisor, test-loop, inbox,
// deny, gate-reject or reload, which start or wake an org, nor mark-complete
// and migrate, which can let a scheduled one start. Skills and memory are for
// looking only, as a running org reads both: not `skills import`, and no
// `memory` at all, whose org name comes before rollback and promote, where a
// prefix can't tell them from the reads (`monoagentcli org memory` shows an
// org's statistics).
var chatMonomindOrgWithoutRuns = []string{
	"approvals", "branch", "costs", "decisions", "delete", "events", "flow", "gates", "list", "logs",
	"pause", "questions", "replay", "report", "skills list", "skills search", "skills show", "status", "stop",
	"validate", "watch",
}

// chatShellPrefixes are the Bash commands of a tools turn.
func chatShellPrefixes(runs bool) []string {
	if runs {
		return chatBashPrefixes
	}
	out := []string{"monoagentcli workflow --help"}
	for _, s := range chatMonomindOrgWithoutRuns {
		out = append(out, "monomind org "+s)
	}
	for _, p := range operator.ChatNoRunsCommands() {
		cmd := "monoagentcli " + p
		// A command allowed only with a flag is admitted with the flag
		// first; the command line checks the flag's value.
		if flag, _ := operator.ChatNoRunsCommand(p); flag != "" {
			cmd += " --" + flag
		}
		// Never more than the shell of a turn with runs.
		if slices.ContainsFunc(chatBashPrefixes, func(all string) bool { return cmd == all || strings.HasPrefix(cmd, all+" ") }) {
			out = append(out, cmd)
		}
	}
	return out
}

// chatNoRunsNote follows chatBashPrompt in such a turn: what its shell lacks.
var chatNoRunsNote = strings.Join([]string{
	"This chat was started without run execution, so that shell cannot start, arm, answer or wake anything.",
	"Denied: the workflow subcommands run, retry, evaluate, activate, templates run, generate and migrate; the org subcommands run, serve, resume, send, answer, deny, gate-reject, chat send, chat answer, chat dismiss, chat deny, group start, group init, reload, legacy move, automation-role add and automation-role rotate; and approving anything.",
	"A dry run is allowed with --dry-run directly after \"run\", and so is \"serve --stop\" in that order.",
	"Building and editing inactive workflows and orgs works as described above. A subcommand comes directly after \"workflow\" or \"org\", before any flag.",
	"The flags --db-path, --log-file and --output of \"workflow export\" are denied: an export goes to stdout.",
	"A running org cannot be changed, and with a monomind older than 2.21 no org can be written.",
	"An org's memory and skills are for looking only: skills only list, search and show (no import), and for memory only \"monoagentcli org memory <name>\" (statistics).",
	"set_workflow_active can only switch a workflow off.",
	"Do not look for another way: tell the user to restart the chat with runs enabled, or to do it themselves.",
}, " ")
