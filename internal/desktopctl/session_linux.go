// UNTESTED: compile-checked only, never run on a Linux machine.

package desktopctl

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func loginctl(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/loginctl", args...).Output()
	return strings.TrimSpace(string(out)), err
}

// graphicalSession is the user's graphical session as logind knows it.
func graphicalSession(ctx context.Context) (string, error) {
	id, err := loginctl(ctx, "show-user", strconv.Itoa(os.Getuid()), "-p", "Display", "--value")
	if err == nil && id == "" {
		err = Errorf(CodeUnavailable, "there is no graphical session")
	}
	return id, err
}

// SessionEnv is what a child needs to reach the desktop. It comes from logind
// and fixed paths, never from the helper's own environment: whoever started
// the helper must not choose the display the approval dialogs appear on.
func SessionEnv(ctx context.Context) []string {
	run := "/run/user/" + strconv.Itoa(os.Getuid())
	env := []string{"XDG_RUNTIME_DIR=" + run, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + run + "/bus"}
	id, err := graphicalSession(ctx)
	if err != nil {
		return env
	}
	switch kind, _ := loginctl(ctx, "show-session", id, "-p", "Type", "--value"); kind {
	case "wayland":
		env = append(env, "WAYLAND_DISPLAY=wayland-0")
	case "x11":
		if d, err := loginctl(ctx, "show-session", id, "-p", "Display", "--value"); err == nil && d != "" {
			env = append(env, "DISPLAY="+d)
			home, _ := Home()
			for _, f := range []string{run + "/gdm/Xauthority", home + "/.Xauthority"} {
				if _, err := os.Stat(f); err == nil {
					env = append(env, "XAUTHORITY="+f)
					break
				}
			}
		}
	}
	return env
}
