// UNTESTED: compile-checked only, never run on a Linux machine.

package desktopctl

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	linuxSystemDir = "/usr/lib/monoagent-desktop"
	linuxRules     = "/etc/monoagent/desktop/rules.json"
)

// SystemHelper is the helper program of the root-owned install, SystemRulesPath
// the admin rules file.
func SystemHelper() string    { return filepath.Join(linuxSystemDir, HelperExe) }
func SystemRulesPath() string { return linuxRules }

// DevHelperDir is the user-writable development install.
func DevHelperDir(home string) string {
	return filepath.Join(home, ".local", "lib", "monoagent-desktop-dev")
}

func helperCandidates(home string) []helperInstall {
	dev := filepath.Join(DevHelperDir(home), HelperExe)
	return []helperInstall{{path: SystemHelper(), exe: SystemHelper()}, {path: dev, exe: dev, dev: true}}
}

// startHelper runs the helper in its own session, so it outlives the caller.
func startHelper(exe string) error {
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
