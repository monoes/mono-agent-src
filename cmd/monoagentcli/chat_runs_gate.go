package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/profilegate"
	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/operator"
)

// chatUntrustedSource reports the untrusted-content source when the current
// chat turn has read external/untrusted data (either from a prior turn via
// MONOAGENT_CHAT_UNTRUSTED or mid-turn via MONOAGENT_CHAT_UNTRUSTED_FILE).
func chatUntrustedSource() string {
	if s := strings.TrimSpace(os.Getenv("MONOAGENT_CHAT_UNTRUSTED")); s != "" {
		return s
	}
	if p := strings.TrimSpace(os.Getenv("MONOAGENT_CHAT_UNTRUSTED_FILE")); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(data)); s != "" {
				return s
			}
		}
	}
	return ""
}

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
		if allowed && (operator.ChatWithoutRuns() || chatUntrustedSource() != "") {
			if f := forbiddenChatFlag(cmd, path); f != "" {
				return errInvalidInput("%q with --%s is refused: this chat was started without run execution, so its shell writes "+
					"no file it names and acts only on the default database. Leave --%s out", path, f, f)
			}
		}
		if !allowed {
			if src := chatUntrustedSource(); src != "" {
				return errInvalidInput("%q is refused: this chat has read untrusted content (%s), so write and run commands are blocked "+
					"against prompt injection. Ask the user to confirm in a fresh turn or run it in their own terminal", path, src)
			}
			if operator.ChatWithoutRuns() {
				return errInvalidInput("%q is refused: this chat was started without run execution, and this command starts, arms or wakes "+
					"a run, or has not been cleared for such a chat. Ask the user to restart the chat with runs enabled (CLI: --tools "+
					"monoagent,runs; app: the run-execution setting) or to run it in their own terminal", path)
			}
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
