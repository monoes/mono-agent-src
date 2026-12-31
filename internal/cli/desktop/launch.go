package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Launcher asks for the full desktop grant of an open-ended run, from the
// user's own `doomsday run|start --desktop`. It decides nothing: the helper
// shows the dialog and the person answers it.
type Launcher struct {
	Deps Deps
	// Keeper starts the coder host if none runs and returns its pid.
	Keeper func() (int, error)
	// ReadVault reads a vault entry, to hand it to the helper.
	ReadVault func(ctx context.Context, name string) (string, error)
}

// Check runs the launch checks and reports every problem at once. Nothing is
// made and nothing is shown.
func (l *Launcher) Check(ctx context.Context, in desktopctl.Launch) (desktopctl.LaunchInfo, error) {
	var info desktopctl.LaunchInfo
	res, err := l.Deps.call(ctx, true, desktopctl.Request{Op: desktopctl.OpStatus})
	if err != nil {
		return info, fmt.Errorf("desktop launch check: %w", err)
	}
	s := res.Status
	var bad []string
	if !s.RunGrants {
		bad = append(bad, "the installed desktop helper has no run grants: build and install it again (desktop setup)")
	}
	if s.Stopped {
		bad = append(bad, "desktop control is stopped: run `monoagentcli desktop resume`")
	}
	if s.DriverError != "" {
		bad = append(bad, "the driver failed its check: "+s.DriverError)
	} else if s.Control != "granted" {
		bad = append(bad, "the helper does not have the macOS permission to control apps: see `monoagentcli desktop doctor`")
	}
	if s.ScreenLocked {
		bad = append(bad, "the screen is locked: unlock it")
	}
	if s.Grant != nil {
		bad = append(bad, "a run already holds a desktop grant: stop that run first")
	}
	if _, err := l.Keeper(); err != nil {
		bad = append(bad, "the coder host cannot keep the grant: "+err.Error())
	}
	if _, err := l.secrets(ctx, in); err != nil {
		bad = append(bad, err.Error())
	}
	if len(bad) > 0 {
		return info, errors.New("the desktop grant cannot be given, so nothing was started:\n  - " + strings.Join(bad, "\n  - "))
	}
	if s.ScreenRecording != "granted" {
		info.Notes = append(info.Notes, "screen recording is not granted: agents get window text but no screenshots")
	}
	if s.Dev {
		info.Notes = append(info.Notes, "DEVELOPMENT helper: your own processes can replace it, so the grant is weaker protected")
	}
	return info, nil
}

func (l *Launcher) secrets(ctx context.Context, in desktopctl.Launch) ([]desktopctl.GrantSecret, error) {
	var out []desktopctl.GrantSecret
	for _, name := range in.Secrets {
		v, err := l.ReadVault(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("vault entry %q: %w", name, err)
		}
		out = append(out, desktopctl.GrantSecret{Name: name, Value: v, Uses: in.SecretUses})
	}
	return out, nil
}

// Grant shows the helper's dialog and returns the grant's id.
func (l *Launcher) Grant(ctx context.Context, in desktopctl.Launch) (string, error) {
	pid, err := l.Keeper()
	if err != nil {
		return "", err
	}
	secrets, err := l.secrets(ctx, in)
	if err != nil {
		return "", err
	}
	res, err := l.Deps.call(ctx, true, desktopctl.Request{Op: desktopctl.OpRunGrant, Grant: desktopctl.GrantArgs{Action: desktopctl.GrantRequest,
		Profile: in.Profile, Goal: in.Goal, Budget: in.Budget, KeeperPID: pid, Passwords: in.Passwords, Secrets: secrets}})
	if err != nil {
		return "", err
	}
	if res.Grant == nil {
		return "", errors.New("the helper gave no grant")
	}
	return res.Grant.ID, nil
}

// Bind ties the grant to the run that started. Only the process that asked for
// the grant can.
func (l *Launcher) Bind(ctx context.Context, id string, run desktopctl.GrantRun) error {
	_, err := l.Deps.call(ctx, false, desktopctl.Request{Op: desktopctl.OpRunGrant, Grant: desktopctl.GrantArgs{Action: desktopctl.GrantBind, ID: id, Run: run}})
	return err
}

// End ends the grant; with no helper running there is none.
func (l *Launcher) End(ctx context.Context) error {
	_, err := l.Deps.call(ctx, false, desktopctl.Request{Op: desktopctl.OpRunGrant, Grant: desktopctl.GrantArgs{Action: desktopctl.GrantEnd}})
	return err
}
