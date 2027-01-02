package operator

import "slices"

// A chat without run execution may call the commands of the two maps below, by
// their path under `monoagentcli`, and no other: whatever starts, arms or
// wakes a run, sends something or grants itself one is refused, and so is a
// command added later until someone has looked at it. A new command goes into
// one of the maps or into cmd/monoagentcli/testdata/chat_runs_refused.txt. The
// value names the one flag without which the command is refused, or is empty.
//
// chatNoRunsReads read, or stop something.
var chatNoRunsReads = map[string]string{
	"version": "", "task digest": "",
	"desktop apps": "", "desktop doctor": "", "desktop see": "", "desktop watch": "", "desktop status": "", "desktop stop": "", "desktop reclaim": "",
	"desktop replay save": "", "desktop replay show": "",
	"desktop vm apps": "", "desktop vm down": "", "desktop vm status": "",
	"instructions get": "", "context show": "",
	"ref": "", "ref account": "", "ref api": "", "ref browser": "", "ref commands": "", "ref connections": "",
	"ref crawling": "", "ref desktop": "", "ref examples": "", "ref expressions": "", "ref node": "", "ref nodes": "", "ref org": "",
	"ref publication": "", "ref tasks": "", "ref templates": "",

	"workflow cancel": "", "workflow check-keys": "", "workflow convert": "", "workflow deactivate": "",
	"workflow evaluations": "", "workflow execution": "", "workflow executions": "", "workflow export": "",
	"workflow get": "", "workflow inputs": "", "workflow list": "", "workflow node list": "", "workflow search": "",
	"workflow templates list": "", "workflow templates show": "", "workflow validate": "", "workflow versions": "",
	"workflow versions show": "", "workflow run": "dry-run",

	"org approvals": "", "org automation list": "", "org automation unassigned": "", "org autonomy decisions": "",
	"org autonomy needs-you": "", "org autonomy pause": "", "org autonomy show": "", "org budget": "",
	"org chat history": "", "org costs": "", "org decisions": "", "org documents": "", "org effective-tools": "",
	"org estimate": "", "org events": "", "org flow": "", "org gates": "", "org grant list": "", "org group status": "",
	"org group stop": "", "org legacy list": "", "org list": "", "org logs": "", "org memory": "", "org pause": "",
	"org pending": "", "org proposal list": "", "org proposal show": "", "org questions": "", "org queued": "",
	"org reconcile-doc": "", "org report": "", "org schedule-audit": "", "org sections-runtimes": "", "org status": "",
	"org stop": "", "org summary": "", "org validate": "", "org run": "dry-run", "org serve": "stop",
}

// chatNoRunsWrites change something that starts nothing by itself: a new or
// inactive workflow (an agent's change never switches one on, and its change of
// an active one is refused by the workflow store's own rule), an org's
// definition, or taking something away from an org. Each is a command the
// chat's shell had before; those that write an org's document have a further
// condition (internal/cli/org).
var chatNoRunsWrites = map[string]string{
	"workflow connect": "", "workflow create": "", "workflow delete": "", "workflow disconnect": "",
	"workflow import": "", "workflow node add": "", "workflow node remove": "", "workflow node set": "",
	"workflow save": "", "workflow templates use": "", "workflow versions prune": "", "workflow versions restore": "",

	"org automation add": "", "org automation remove": "", "org automation-role remove": "", "org create-json": "",
	"org delete": "", "org grant remove": "", "org reconcile": "", "org rename": "",
}

// ChatNoRunsForbiddenFlags are the flags with which even an allowed command is
// refused: each makes it write a file the caller names, or (--db-path) act on a
// database other than the one that holds the workflows' state.
func ChatNoRunsForbiddenFlags(path string) []string {
	flags := []string{"db-path", "log-file"}
	if path == "workflow export" {
		flags = append(flags, "output")
	}
	return flags
}

// ChatNoRunsCommand reports whether a chat without run execution may call the
// command at path, and the flag it needs to ("" for none).
func ChatNoRunsCommand(path string) (flag string, allowed bool) {
	if flag, allowed = chatNoRunsReads[path]; !allowed {
		flag, allowed = chatNoRunsWrites[path]
	}
	return flag, allowed
}

// ChatNoRunsCommands lists the paths of ChatNoRunsCommand's commands, sorted.
func ChatNoRunsCommands() []string {
	out := ChatNoRunsWrites()
	for p := range chatNoRunsReads {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// ChatNoRunsWrites lists the paths of the writes among them, sorted.
func ChatNoRunsWrites() []string {
	out := make([]string, 0, len(chatNoRunsWrites))
	for p := range chatNoRunsWrites {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// ChatNoRunsClassTwice lists the paths in both maps (a test wants none).
func ChatNoRunsClassTwice() []string {
	var out []string
	for p := range chatNoRunsWrites {
		if _, ok := chatNoRunsReads[p]; ok {
			out = append(out, p)
		}
	}
	return out
}
