package desktopctl

import (
	"os/user"
	"path/filepath"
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
