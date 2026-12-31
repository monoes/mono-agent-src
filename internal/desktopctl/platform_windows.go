// UNTESTED: compile-checked only, never run on a Windows machine.

package desktopctl

import (
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// knownFolder asks Windows, never the environment.
func knownFolder(id *windows.KNOWNFOLDERID, fallback string) string {
	if p, err := windows.KnownFolderPath(id, 0); err == nil {
		return p
	}
	return fallback
}

// SystemHelper is the helper program of the administrator's install,
// SystemRulesPath the admin rules file. The file's ownership is not checked
// yet, so no rules are trusted on Windows.
func SystemHelper() string {
	return filepath.Join(knownFolder(windows.FOLDERID_ProgramFiles, `C:\Program Files`), "MonoAgent Desktop", HelperExe+".exe")
}

func SystemRulesPath() string {
	return filepath.Join(knownFolder(windows.FOLDERID_ProgramData, `C:\ProgramData`), "MonoAgent", "desktop", "rules.json")
}

// DevHelperDir is the user-writable development install.
func DevHelperDir(home string) string {
	return filepath.Join(home, "AppData", "Local", "MonoAgent Desktop (dev)")
}

func helperCandidates(home string) []helperInstall {
	dev := filepath.Join(DevHelperDir(home), HelperExe+".exe")
	return []helperInstall{{path: SystemHelper(), exe: SystemHelper()}, {path: dev, exe: dev, dev: true}}
}

func startHelper(exe string) error {
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
