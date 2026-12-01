package main

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/profilegate"
	"github.com/monoes/mono-agent/internal/operator"
)

// installChatRunsGate refuses a chat turn that was started without run
// execution (operator.ChatWithoutRuns) every command but those that read, stop
// or change something that starts nothing (operator.ChatNoRunsCommand): its
// shell must not do what its tools refuse. A group, which only prints its help,
// is left alone.
func installChatRunsGate(root *cobra.Command) {
	for _, c := range root.Commands() {
		gateChatRuns(c, root.Name()+" ")
	}
}

func gateChatRuns(c *cobra.Command, rootPrefix string) {
	for _, sub := range c.Commands() {
		gateChatRuns(sub, rootPrefix)
	}
	if c.Annotations[profilegate.GroupAnnotation] == "true" || (c.Run == nil && c.RunE == nil) {
		return
	}
	run, runE := c.Run, c.RunE
	c.Run, c.RunE = nil, func(cmd *cobra.Command, args []string) error {
		path := strings.TrimPrefix(cmd.CommandPath(), rootPrefix)
		flag, allowed := operator.ChatNoRunsCommand(path)
		if allowed && flag != "" {
			allowed, _ = cmd.Flags().GetBool(flag)
		}
		if !allowed && operator.ChatWithoutRuns() {
			return errInvalidInput("%q is refused: this chat was started without run execution, and this command starts, arms or wakes "+
				"a run, or has not been cleared for such a chat. Ask the user to restart the chat with runs enabled (CLI: --tools "+
				"monoagent,runs; app: the run-execution setting) or to run it in their own terminal", path)
		}
		if runE != nil {
			return runE(cmd, args)
		}
		run(cmd, args)
		return nil
	}
}
