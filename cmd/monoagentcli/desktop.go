package main

import (
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/desktop"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

// installDesktopHint makes a technical failure of a browser command (never a
// refusal) point at desktop control.
func installDesktopHint(cmd *cobra.Command) {
	if run := cmd.RunE; run != nil {
		cmd.RunE = func(c *cobra.Command, args []string) error { return desktopctl.WithHint(run(c, args)) }
	}
	for _, sub := range cmd.Commands() {
		installDesktopHint(sub)
	}
}

func newDesktopCmd(cfg *globalConfig) *cobra.Command {
	return desktop.NewCommand(desktop.Deps{
		JSON:            func() bool { return cfg.JSONOutput },
		RequireOperator: cfg.requireOperatorFor("desktop"),
	})
}
