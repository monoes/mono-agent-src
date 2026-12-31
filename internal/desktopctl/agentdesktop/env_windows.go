// UNTESTED: compile-checked only.

package agentdesktop

import (
	"context"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const exeName = "agent-desktop.exe"

func driverEnv(_ context.Context, home, state string) []string {
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		root = `C:\Windows`
	}
	return []string{"SystemRoot=" + root, "PATH=" + filepath.Join(root, "System32"), "USERPROFILE=" + home,
		"LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"), "APPDATA=" + filepath.Join(home, "AppData", "Roaming"),
		"TEMP=" + state, "TMP=" + state, "AGENT_DESKTOP_HOME=" + state}
}
