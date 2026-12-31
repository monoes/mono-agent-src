package desktopctl

import (
	"errors"
	"os"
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
type Paths struct{ Dir, Socket, Record, Shots, StopFile, DriverState, DevRules, Replays string }

// PathsUnder lays the files out under home.
func PathsUnder(home string) Paths {
	d := filepath.Join(home, ".monoagent", "desktop")
	return Paths{
		Dir: d, Socket: filepath.Join(d, "helper.sock"), Record: filepath.Join(d, "record.jsonl"),
		Shots: filepath.Join(d, "shots"), StopFile: filepath.Join(d, "stopped"),
		DriverState: filepath.Join(d, "driver-state"), DevRules: filepath.Join(d, "rules.dev.json"),
		Replays: filepath.Join(d, "replays"),
	}
}

// InstalledApp is the helper install on this machine: the root-owned one,
// else the development one. It is a file check only. On macOS the path is the
// app bundle, elsewhere the helper program.
func InstalledApp(home string) (path string, dev, ok bool) {
	for _, c := range helperCandidates(home) {
		if fi, err := os.Stat(c.exe); err == nil && fi.Mode().IsRegular() {
			return c.path, c.dev, true
		}
	}
	return "", false, false
}

// helperInstall is one place the helper may be: path starts it, exe proves it
// is there.
type helperInstall struct {
	path, exe string
	dev       bool
}

// StartHelper launches the installed helper.
func StartHelper() error {
	home, err := Home()
	if err != nil {
		return err
	}
	app, _, ok := InstalledApp(home)
	if !ok {
		return errors.New("the desktop helper is not installed (run `monoagentcli desktop setup`)")
	}
	return startHelper(app)
}

// NewClient talks to this user's helper, starting it when autostart is set.
func NewClient(autostart bool) (Client, error) {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
	default:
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
