package doomsday

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

// `run --desktop` / `start --desktop`: full desktop control for the run, given
// once by the person at the desktop helper's own dialog. This side only asks.

// DesktopLauncher reaches the desktop helper.
type DesktopLauncher interface {
	Check(ctx context.Context, in desktopctl.Launch) (desktopctl.LaunchInfo, error)
	Grant(ctx context.Context, in desktopctl.Launch) (string, error)
	Bind(ctx context.Context, id string, run desktopctl.GrantRun) error
	End(ctx context.Context) error
}

const defaultSecretUses = 10

type desktopFlags struct {
	on        bool
	passwords []string
	secrets   []string
	uses      int
}

func (f *desktopFlags) add(c *cobra.Command) {
	c.Flags().BoolVar(&f.on, "desktop", false, "Give the run full control of this Mac (one dialog with a typed phrase; macOS, needs the desktop helper)")
	c.Flags().StringSliceVar(&f.passwords, "desktop-password-app", nil, "With --desktop: also open this password manager app")
	c.Flags().StringArrayVar(&f.secrets, "desktop-secret", nil, "With --desktop: vault entry the helper may type into password fields (never shown to the model); needs the secrets_vault line")
	c.Flags().IntVar(&f.uses, "desktop-secret-uses", defaultSecretUses, "With --desktop-secret: how often each may be typed")
}

// desktopPlan is a checked wish for a grant.
type desktopPlan struct {
	in    desktopctl.Launch
	id    string
	given bool
}

// desktopCheck runs before anything is made. nil: no --desktop.
func (d Deps) desktopCheck(cmd *cobra.Command, f desktopFlags, profile string, ch Charter) (*desktopPlan, error) {
	if !f.on {
		if len(f.passwords) > 0 || len(f.secrets) > 0 {
			return nil, clicore.InvalidInput("--desktop-password-app and --desktop-secret go with --desktop")
		}
		return nil, nil
	}
	switch {
	case d.Desktop == nil:
		return nil, clicore.InvalidInput("this install has no desktop control, so nothing was started")
	case len(f.secrets) > 0 && !slices.Contains(ch.Lines, LineSecrets):
		return nil, clicore.InvalidInput("--desktop-secret needs the %s line lifted", LineSecrets)
	case f.uses < 1:
		return nil, clicore.InvalidInput("--desktop-secret-uses is at least 1")
	}
	budget := "no ceiling"
	if !ch.Limits.NoCeiling {
		budget = fmt.Sprintf("$%g", float64(ch.Limits.BudgetMicro)/1e6)
	}
	p := &desktopPlan{in: desktopctl.Launch{Profile: profile, Goal: ch.Goal, Budget: budget, Passwords: f.passwords, Secrets: f.secrets, SecretUses: f.uses}}
	info, err := d.Desktop.Check(cmd.Context(), p.in)
	if err != nil {
		return nil, clicore.InvalidInput("%v", err)
	}
	for _, n := range info.Notes {
		fmt.Fprintln(cmd.ErrOrStderr(), "desktop: "+n)
	}
	return p, nil
}

// ask puts the dialog up. A refusal starts nothing.
func (d Deps) ask(cmd *cobra.Command, p *desktopPlan) error {
	if p == nil {
		return nil
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "desktop: answer the dialog on your screen (type the phrase it shows)")
	id, err := d.Desktop.Grant(cmd.Context(), p.in)
	if err != nil {
		return clicore.InvalidInput("no desktop grant, so nothing was started: %v", err)
	}
	p.id, p.given = id, true
	return nil
}

// settle binds a given grant to the run that started, and ends it otherwise.
func (d Deps) settle(cmd *cobra.Command, e Engine, p *desktopPlan, startErr error) {
	if p == nil || !p.given {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), 30*time.Second)
	defer cancel()
	err := startErr
	if err == nil {
		var st Status
		switch st, err = e.Status(ctx); {
		case err == nil && !st.Active:
			err = fmt.Errorf("no run is active")
		case err == nil:
			err = d.Desktop.Bind(ctx, p.id, desktopctl.GrantRun{Profile: p.in.Profile, Charter: st.CharterID, Generation: st.Generation})
		}
	}
	if err == nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "desktop: full grant given to this run; `monoagentcli desktop stop` ends it")
		return
	}
	_ = d.Desktop.End(ctx)
	if startErr == nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: the run started WITHOUT desktop control: %v\n", err)
	}
}
