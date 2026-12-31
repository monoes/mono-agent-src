package desktop

import (
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// lend and reclaim are the boss's: the helper refuses anyone whose process is
// not the run's boss turn, so they need no check here.
func (d Deps) lend() *cobra.Command {
	var apps []string
	c := &cobra.Command{Use: "lend CONVERSATION", Short: "Boss of an open-ended run: lend your desktop grant to one child session",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.grant(cmd, desktopctl.GrantArgs{Action: desktopctl.GrantLend, Conversation: args[0], Apps: apps})
		}}
	c.Flags().StringSliceVar(&apps, "app", nil, "Lend only these apps (default: everything you have)")
	return c
}

func (d Deps) reclaim() *cobra.Command {
	return &cobra.Command{Use: "reclaim", Short: "Boss of an open-ended run: take the lent desktop back", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return d.grant(cmd, desktopctl.GrantArgs{Action: desktopctl.GrantReclaim})
		}}
}

func (d Deps) grant(cmd *cobra.Command, a desktopctl.GrantArgs) error {
	res, err := d.call(cmd.Context(), false, desktopctl.Request{Op: desktopctl.OpRunGrant, Grant: a})
	if err != nil {
		return err
	}
	return d.emit(cmd.OutOrStdout(), res.Grant, func() { sayGrant(cmd, res.Grant) })
}

func sayGrant(cmd *cobra.Command, g *desktopctl.GrantInfo) {
	if g == nil {
		return
	}
	you, lent := g.You, g.LentTo
	if you == "" {
		you = "not part of it"
	}
	if lent == "" {
		lent = "nobody"
	}
	say(cmd.OutOrStdout(), "full desktop grant: run %s/%d (bound: %t), you: %s, lent to: %s", g.Run.Profile, g.Run.Generation, g.Bound, you, lent)
}
