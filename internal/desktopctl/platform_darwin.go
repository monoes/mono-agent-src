package desktopctl

import (
	"os/exec"
	"path/filepath"
)

// SystemHelper is the helper program of the root-owned install, SystemRulesPath
// the admin rules file.
func SystemHelper() string    { return filepath.Join(SystemApp, "Contents", "MacOS", HelperExe) }
func SystemRulesPath() string { return SystemRules }

func helperCandidates(home string) []helperInstall {
	in := func(app string, dev bool) helperInstall {
		return helperInstall{path: app, exe: filepath.Join(app, "Contents", "MacOS", HelperExe), dev: dev}
	}
	return []helperInstall{in(SystemApp, false), in(DevApp(home), true)}
}

// startHelper goes through LaunchServices: macOS applies an app's grants only
// when it is started that way, not when its binary is run from a terminal.
func startHelper(app string) error { return exec.Command("/usr/bin/open", "-g", app).Run() }

// DevHelperDir is the user-writable development install.
func DevHelperDir(home string) string { return DevApp(home) }
