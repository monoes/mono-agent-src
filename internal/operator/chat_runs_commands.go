package operator

import "slices"

// chatNoRunsCommands are the commands a chat without run execution may call,
// by their path below `monoagentcli`: they read, or they stop something. The
// value names the one flag without which the command is refused, or is empty.
// Every other command is refused, also one added later: it starts, wakes or
// arms a run, changes something, or nobody has looked at it yet. A new command
// goes here or into cmd/monoagentcli/testdata/chat_runs_refused.txt.
var chatNoRunsCommands = map[string]string{
	"version": "", "task digest": "",
	"ref": "", "ref account": "", "ref api": "", "ref browser": "", "ref commands": "", "ref connections": "",
	"ref crawling": "", "ref examples": "", "ref expressions": "", "ref node": "", "ref nodes": "", "ref org": "",
	"ref publication": "", "ref tasks": "", "ref templates": "",

	"workflow cancel": "", "workflow check-keys": "", "workflow convert": "", "workflow deactivate": "",
	"workflow evaluations": "", "workflow execution": "", "workflow executions": "", "workflow export": "",
	"workflow get": "", "workflow inputs": "", "workflow list": "", "workflow node list": "", "workflow search": "",
	"workflow templates list": "", "workflow templates show": "", "workflow validate": "", "workflow versions": "",
	"workflow versions show": "", "workflow run": "dry-run",

	"org approvals": "", "org automation list": "", "org automation unassigned": "", "org autonomy decisions": "",
	"org autonomy needs-you": "", "org autonomy pause": "", "org autonomy show": "", "org budget": "",
	"org chat history": "", "org costs": "", "org decisions": "", "org documents": "", "org effective-tools": "",
	"org estimate": "", "org events": "", "org flow": "", "org gates": "", "org grant list": "", "org group init": "",
	"org group status": "", "org group stop": "", "org legacy list": "", "org list": "", "org logs": "", "org memory": "",
	"org pause": "", "org pending": "", "org proposal list": "", "org proposal show": "", "org questions": "",
	"org queued": "", "org report": "", "org schedule-audit": "", "org sections-runtimes": "", "org status": "",
	"org stop": "", "org summary": "", "org validate": "", "org run": "dry-run", "org serve": "stop",
}

// ChatNoRunsCommand reports whether a chat without run execution may call the
// command at path, and the flag it needs to ("" for none).
func ChatNoRunsCommand(path string) (flag string, allowed bool) {
	flag, allowed = chatNoRunsCommands[path]
	return flag, allowed
}

// ChatNoRunsCommands lists the paths of ChatNoRunsCommand's commands, sorted.
func ChatNoRunsCommands() []string {
	out := make([]string, 0, len(chatNoRunsCommands))
	for p := range chatNoRunsCommands {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}
