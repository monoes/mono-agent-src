package chat

import (
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/operator"
)

// A tools turn without run execution gets a shell that only reads and stops,
// instead of the one with it (chatBashPrefixes). The command line refuses the
// rest from such a turn's shell too (operator.EnvChatRuns), for a runtime
// that does not hold its shell to these prefixes.

// chatMonomindOrgReadsAndStops are the `monomind org` subcommands such a turn
// may run. Nothing that starts, answers, approves, denies or changes an org;
// "memory" stays out because its rollback and promote follow the org's name,
// where a prefix can't tell them from stats.
var chatMonomindOrgReadsAndStops = []string{
	"approvals", "costs", "decisions", "events", "flow", "gates", "list", "logs", "pause", "questions", "replay", "report", "status", "stop", "validate", "watch",
}

// chatShellPrefixes are the Bash commands of a tools turn.
func chatShellPrefixes(runs bool) []string {
	if runs {
		return chatBashPrefixes
	}
	var out []string
	for _, s := range chatMonomindOrgReadsAndStops {
		out = append(out, "monomind org "+s)
	}
	for _, p := range operator.ChatNoRunsCommands() {
		flag, _ := operator.ChatNoRunsCommand(p)
		// A command allowed only with a flag stays out: a prefix can't demand
		// it. So does "workflow versions", whose prefix would admit restore
		// and prune.
		if flag == "" && p != "workflow versions" && (strings.HasPrefix(p, "org ") || strings.HasPrefix(p, "workflow ")) {
			out = append(out, "monoagentcli "+p)
		}
	}
	return out
}

// chatNoRunsBashPrompt stands in for chatBashPrompt in such a turn.
func chatNoRunsBashPrompt(projectRoot, profileID string) string {
	return fmt.Sprintf(`You also have Bash access that only reads and stops: this chat was started without run execution. Each call must be ONE plain command (no pipes, "&&", ";" or redirection), and a command outside the list below is denied. Do not look for another way: to build or change something use your tools; to run, start, answer or approve something, tell the user to restart the chat with runs enabled or to do it themselves.

Allowed, with the subcommand directly after "org" or "workflow", before any flag:
- orgs: "monoagentcli org list|summary|status|report|logs|events|flow|costs|budget|decisions|gates|approvals|questions|pending|queued|documents|memory|validate|effective-tools <name> --project %q", "org chat history", "org grant list", "org proposal list|show", "org group status", and to stop: "org stop", "org pause", "org group stop", "org autonomy pause".
- workflows: "monoagentcli workflow list|get|inputs|validate|search|executions|execution|evaluations|export --profile %s", "workflow node list", "workflow templates list|show", "workflow versions show", and to stop: "workflow cancel", "workflow deactivate".

set_workflow_active can only switch a workflow off.`, projectRoot, profileID)
}
