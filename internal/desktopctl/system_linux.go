// UNTESTED: compile-checked only, never run on a Linux machine.

package desktopctl

import (
	"context"
	"errors"
	"html"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type linuxSystem struct{}

// NewSystem reads the lock state from logind and the idle time from GNOME.
// Where either is missing it says so, and acting is refused.
func NewSystem() System { return linuxSystem{} }

var idleRe = regexp.MustCompile(`uint64 (\d+)`)

func (linuxSystem) IdleFor(ctx context.Context) (time.Duration, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/gdbus", "call", "--session", "--dest", "org.gnome.Mutter.IdleMonitor",
		"--object-path", "/org/gnome/Mutter/IdleMonitor/Core", "--method", "org.gnome.Mutter.IdleMonitor.GetIdletime")
	cmd.Env = SessionEnv(ctx)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	m := idleRe.FindStringSubmatch(string(out))
	if m == nil {
		return 0, errors.New("no idle time from the desktop")
	}
	ms, err := strconv.ParseInt(m[1], 10, 64)
	return time.Duration(ms) * time.Millisecond, err
}

func (linuxSystem) ScreenLocked(ctx context.Context) (bool, error) {
	id, err := graphicalSession(ctx)
	if err != nil {
		return false, err
	}
	hint, err := loginctl(ctx, "show-session", id, "-p", "LockedHint", "--value")
	if err != nil || (hint != "yes" && hint != "no") {
		return false, errors.New("logind gives no lock state")
	}
	return hint == "yes", nil
}

type zenityAsker struct{}

// NewAsker shows zenity dialogs; without zenity every answer is no. On X11 any
// process of the user can click them: they are not a boundary against one.
func NewAsker() Asker { return zenityAsker{} }

func (zenityAsker) Ask(ctx context.Context, p Prompt) (bool, error) {
	args := []string{"--title=" + p.Title, "--ok-label=" + p.Allow, "--cancel-label=Deny", "--timeout=110"}
	if p.Phrase == "" {
		args = append(args, "--question", "--no-markup", "--default-cancel", "--text="+p.Message)
	} else {
		args = append(args, "--entry", "--text="+html.EscapeString(p.Message))
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/zenity", args...)
	cmd.Env = SessionEnv(ctx)
	out, err := cmd.Output()
	if err != nil {
		return false, err // exit 1 is Deny, 5 a timeout
	}
	return p.Phrase == "" || strings.TrimRight(string(out), "\n") == p.Phrase, nil
}
