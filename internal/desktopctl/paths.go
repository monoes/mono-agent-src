package desktopctl

import (
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
)

// Names and fixed install locations. None of them can be changed by an
// environment variable or argument: the helper takes no policy from either.
const (
	HelperName     = "MonoAgent Desktop Helper"
	HelperExe      = "monoagent-desktop-helper"
	HelperBundleID = "me.monoes.monoagent.desktop-helper"
	// SystemApp is the root-owned install, SystemRules the admin rules file.
	SystemApp   = "/Applications/" + HelperName + ".app"
	SystemRules = "/Library/Application Support/MonoAgent/desktop/rules.json"
	devSuffix   = " (dev)"
)

// Home is the user's home directory from the user database, not $HOME.
func Home() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// DevApp is the user-writable development install.
func DevApp(home string) string {
	return filepath.Join(home, "Applications", HelperName+devSuffix+".app")
}

// Paths are the per-user runtime files.
type Paths struct{ Dir, Socket, Record, Shots, StopFile, DriverState, DevRules string }

// PathsUnder lays the files out under home.
func PathsUnder(home string) Paths {
	d := filepath.Join(home, ".monoagent", "desktop")
	return Paths{
		Dir: d, Socket: filepath.Join(d, "helper.sock"), Record: filepath.Join(d, "record.jsonl"),
		Shots: filepath.Join(d, "shots"), StopFile: filepath.Join(d, "stopped"),
		DriverState: filepath.Join(d, "driver-state"), DevRules: filepath.Join(d, "rules.dev.json"),
	}
}

// InstalledApp is the helper bundle on this machine: the root-owned install,
// else the development one. It is a file check only.
func InstalledApp(home string) (path string, dev, ok bool) {
	for _, c := range []struct {
		path string
		dev  bool
	}{{SystemApp, false}, {DevApp(home), true}} {
		if fi, err := os.Stat(filepath.Join(c.path, "Contents", "MacOS", HelperExe)); err == nil && fi.Mode().IsRegular() {
			return c.path, c.dev, true
		}
	}
	return "", false, false
}

// StartHelper launches the installed helper through LaunchServices: macOS
// applies an app's grants only when it is started that way, not when its
// binary is run from a terminal.
func StartHelper() error {
	home, err := Home()
	if err != nil {
		return err
	}
	app, _, ok := InstalledApp(home)
	if !ok {
		return errors.New("the desktop helper is not installed (run `monoagentcli desktop setup`)")
	}
	return exec.Command("/usr/bin/open", "-g", app).Run()
}

// NewClient talks to this user's helper, starting it when autostart is set.
func NewClient(autostart bool) (Client, error) {
	if runtime.GOOS != "darwin" {
		return Client{}, Errorf(CodeUnavailable, Unsupported)
	}
	home, err := Home()
	if err != nil {
		return Client{}, err
	}
	c := Client{Socket: PathsUnder(home).Socket, Session: SessionID(), Verify: verifyInstalled(home)}
	if autostart {
		c.Start = StartHelper
	}
	return c, nil
}
