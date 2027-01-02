// wails-app/app_desktop_update.go
//
// Whether the installed helper is another one than this app carries. The
// update is InstallDesktopHelper again: the same administrator dialog, the
// rules on the machine kept.
package main

import (
	"bytes"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// helperUpdater is a helper that can tell it is not the one this app carries.
type helperUpdater interface{ Outdated() bool }

// installedRootHelper is the root-owned install, the only one an update
// replaces (a development install is its owner's own). A variable for tests.
var installedRootHelper = func() (string, bool) {
	home, err := desktopHome()
	if err != nil {
		return "", false
	}
	path, dev, ok := desktopctl.InstalledApp(home)
	return path, ok && !dev
}

// Outdated compares the two helper programs byte for byte. What cannot be read
// is not called outdated.
func (h realDesktopHelper) Outdated() bool {
	bundled := h.Bundled()
	installed, ok := installedRootHelper()
	if bundled == "" || !ok {
		return false
	}
	read := func(app string) ([]byte, error) {
		return os.ReadFile(filepath.Join(app, "Contents", "MacOS", desktopctl.HelperExe))
	}
	shipped, err := read(bundled)
	if err != nil {
		return false
	}
	have, err := read(installed)
	return err == nil && !bytes.Equal(shipped, have)
}
