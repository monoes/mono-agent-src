package main

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/operator"
)

// chatRunCommands are the commands that start something running (a workflow, a
// node, an org, a message that can trigger an automation, or the answer that
// wakes a waiting org). The value names the flag that makes a call start
// nothing, or is empty.
var chatRunCommands = map[string]string{
	"workflow run":           "dry-run",
	"workflow retry":         "",
	"workflow evaluate":      "",
	"workflow templates run": "",
	"workflow activate":      "",
	"node run":               "",
	"org run":                "dry-run",
	"org serve":              "stop",
	"org resume":             "",
	"org send":               "",
	"org chat send":          "",
	"org answer":             "",
	"org chat answer":        "",
	"org chat dismiss":       "",
}

// installChatRunsGate refuses chatRunCommands to a chat turn that was started
// without run execution (operator.ChatWithoutRuns): its scoped shell must not
// do what its run_workflow tool refuses.
func installChatRunsGate(root *cobra.Command) {
	for path, harmless := range chatRunCommands {
		c, _, err := root.Find(strings.Fields(path))
		if err != nil || c.CommandPath() != root.Name()+" "+path || c.RunE == nil {
			continue // TestChatRunCommandsExist holds the table to the tree
		}
		run := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			startsNothing := false
			if harmless != "" {
				startsNothing, _ = cmd.Flags().GetBool(harmless)
			}
			if !startsNothing && operator.ChatWithoutRuns() {
				return errInvalidInput("%q is refused: this chat was started without run execution. Ask the user to restart the chat "+
					"with runs enabled (CLI: --tools monoagent,runs; app: the run-execution setting), or to run it in their own terminal", path)
			}
			return run(cmd, args)
		}
	}
}
