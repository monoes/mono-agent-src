// wails-app/app_desktop_real.go
//
// desktopHelper over the real helper: a file check for "installed", the helper's
// own report for its grants.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/setup"
)

type realDesktopHelper struct{}

// desktopHome is where the helper is looked for; tests point it away from
// this machine's install.
var desktopHome = desktopctl.Home

// Variables for tests.
var (
	desktopExecutable = os.Executable
	runAsAdmin        = osascriptAsAdmin
)

// Bundled is Contents/Helpers of the app bundle this program runs in (macOS).
func (realDesktopHelper) Bundled() string {
	exe, err := desktopExecutable()
	if err != nil || runtime.GOOS != "darwin" {
		return ""
	}
	app := filepath.Join(filepath.Dir(exe), "..", "Helpers", desktopctl.HelperName+".app")
	if fi, err := os.Stat(filepath.Join(app, "Contents", "MacOS", desktopctl.HelperExe)); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return app
}

func (h realDesktopHelper) Install(ctx context.Context, everything bool) error {
	tmp, err := os.MkdirTemp("", "monoagent-helper-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	command, err := setup.PackagedInstall(h.Bundled(), tmp, everything)
	if err != nil {
		return err
	}
	if err := runAsAdmin(ctx, command); err != nil {
		return err
	}
	// A helper that was running is the old one.
	_ = exec.CommandContext(ctx, "/usr/bin/pkill", "-f", desktopctl.HelperExe).Run()
	return nil
}

// osascriptAsAdmin runs command as root after macOS's own password dialog. The
// command is an argument of the script, never part of its text.
func osascriptAsAdmin(ctx context.Context, command string) error {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `on run argv
do shell script (item 1 of argv) with prompt "MonoAgent wants to install its desktop control helper." with administrator privileges
end run`, command).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the helper was not installed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (realDesktopHelper) app() (string, bool) {
	home, err := desktopHome()
	if err != nil {
		return "", false
	}
	path, _, ok := desktopctl.InstalledApp(home)
	return path, ok
}

func (h realDesktopHelper) Installed() bool { _, ok := h.app(); return ok }

func (h realDesktopHelper) Path() string { p, _ := h.app(); return p }

func (realDesktopHelper) call(ctx context.Context, op string) (desktopctl.Response, error) {
	c, err := desktopctl.NewClient(true)
	if err != nil {
		return desktopctl.Response{}, err
	}
	return c.Call(ctx, desktopctl.Request{Op: op})
}

func (h realDesktopHelper) Status(ctx context.Context) (desktopStatus, error) {
	if !h.Installed() {
		return desktopStatus{}, errNoDesktopHelper
	}
	res, err := h.call(ctx, desktopctl.OpStatus)
	if err != nil {
		return desktopStatus{}, err
	}
	s := res.Status
	if s.DriverError != "" {
		return desktopStatus{}, errors.New(s.DriverError)
	}
	return desktopStatus{ScreenRecording: s.ScreenRecording == "granted", Control: s.Control == "granted", InputMonitoring: s.StopKey == desktopctl.StopKeyOn, ScreenLocked: s.ScreenLocked}, nil
}

func (h realDesktopHelper) Restart(ctx context.Context) error {
	p, ok := h.app()
	if !ok {
		return errNoDesktopHelper
	}
	exe := filepath.Join(p, "Contents", "MacOS", desktopctl.HelperExe)
	err := exec.CommandContext(ctx, "/usr/bin/pkill", "-f", regexp.QuoteMeta(exe)).Run()
	var gone *exec.ExitError
	if errors.As(err, &gone) && gone.ExitCode() == 1 {
		return nil // it was not running
	}
	return err
}

func (h realDesktopHelper) RevealInFinder(ctx context.Context) error {
	p, ok := h.app()
	if !ok {
		return errNoDesktopHelper
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "-R", p).Run()
}

func (h realDesktopHelper) OpenPane(ctx context.Context, grant string) error {
	url, err := desktopPaneURL(grant)
	if err != nil {
		return err
	}
	if !h.Installed() {
		return errNoDesktopHelper
	}
	// Registering may fail once the grant exists; the pane is opened either way.
	_, _ = h.call(ctx, desktopctl.OpRegister)
	return exec.CommandContext(ctx, "/usr/bin/open", url).Run()
}
