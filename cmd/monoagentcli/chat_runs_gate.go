package main

import (
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/profilegate"
	"github.com/monoes/mono-agent/internal/logging"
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
		if allowed && operator.ChatWithoutRuns() {
			if f := forbiddenChatFlag(cmd, path); f != "" {
				return errInvalidInput("%q with --%s is refused: this chat was started without run execution, so its shell writes "+
					"no file it names and acts only on the default database. Leave --%s out", path, f, f)
			}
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

// forbiddenChatFlag names the flag of operator.ChatNoRunsForbiddenFlags the
// call sets, or "". Naming the default database is not setting another one.
func forbiddenChatFlag(cmd *cobra.Command, path string) string {
	for _, name := range operator.ChatNoRunsForbiddenFlags(path) {
		f := cmd.Flag(name)
		if f == nil || !f.Changed {
			continue
		}
		if name == "db-path" && filepath.Clean(expandPath(f.Value.String())) == filepath.Clean(expandPath(f.DefValue)) {
			continue
		}
		return name
	}
	return ""
}

// chatLogArgs is args as the logger may read them: a chat without run execution
// gets no --log-file opened (the command is refused right after).
func chatLogArgs(args []string) []string {
	if _, given := logging.FileFlag(args); !given || !operator.ChatWithoutRuns() {
		return args
	}
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--log-file":
			i++
		case !strings.HasPrefix(args[i], "--log-file="):
			out = append(out, args[i])
		}
	}
	return out
}
