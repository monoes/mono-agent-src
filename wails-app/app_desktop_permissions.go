// wails-app/app_desktop_permissions.go
//
// The bindings of the onboarding's desktop control step.
package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const desktopHelperTimeout = 5 * time.Second

// DesktopPermissions is what the desktop control step shows. ScreenRecording
// and Control are "granted", "missing" or "unknown" (not read: no helper, the
// screen is locked, or the helper did not answer).
type DesktopPermissions struct {
	Installed       bool   `json:"installed"`
	Bundled         bool   `json:"bundled"`  // not installed, but this app can install it
	Outdated        bool   `json:"outdated"` // installed, and not the helper this app carries
	Preview         bool   `json:"preview"`  // the development preview: nothing real is read or opened
	HelperName      string `json:"helperName"`
	HelperPath      string `json:"helperPath"`
	MacOS           string `json:"macos"`
	ControlPane     string `json:"controlPane"` // accessibility | deviceControl | systemOverride | unknown
	ScreenLocked    bool   `json:"screenLocked"`
	ScreenRecording string `json:"screenRecording"`
	Control         string `json:"control"`
	InputMonitoring string `json:"inputMonitoring"` // for Esc twice; recommended
	StatusError     string `json:"statusError"`     // why the helper's status could not be read
}

// readMacOSVersion is the product version ("27.3"), "" off macOS or unread.
var readMacOSVersion = func() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopHelperTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// desktopControlPane names the System Settings pane that grants control of
// the Mac, which macOS has renamed twice.
func desktopControlPane(version string) string {
	majorText, rest, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil {
		return "unknown"
	}
	minorText, _, _ := strings.Cut(rest, ".")
	minor, _ := strconv.Atoi(minorText)
	switch {
	case major <= 26:
		return "accessibility"
	case major == 27 && minor < 3:
		return "deviceControl"
	}
	return "systemOverride"
}

// previewMarker is what only the development preview implements.
type previewMarker interface{ preview() }

// desktopHelperOf is the helper in use: the one set on the app, else the
// development preview when asked for, else none.
func (a *App) desktopHelperOf() desktopHelper {
	a.desktopOnce.Do(func() {
		if a.desktop == nil {
			a.desktop = newDesktopHelper()
		}
	})
	return a.desktop
}

func grantWord(granted bool) string {
	if granted {
		return "granted"
	}
	return "missing"
}

// GetDesktopPermissions reads the helper's permissions. A helper that cannot
// be asked is reported in StatusError, not as a failed call.
func (a *App) GetDesktopPermissions() (*DesktopPermissions, error) {
	if err := a.signedOut(); err != nil {
		return nil, err
	}
	h := a.desktopHelperOf()
	p := &DesktopPermissions{ScreenRecording: "unknown", Control: "unknown", InputMonitoring: "unknown", ControlPane: "unknown"}
	if !h.Installed() {
		p.Bundled = h.Bundled() != ""
		return p, nil
	}
	_, p.Preview = h.(previewMarker)
	p.Installed = true
	if u, ok := h.(helperUpdater); ok {
		p.Outdated = u.Outdated()
	}
	p.HelperPath = h.Path()
	p.HelperName = strings.TrimSuffix(filepath.Base(p.HelperPath), ".app")
	p.MacOS = readMacOSVersion()
	p.ControlPane = desktopControlPane(p.MacOS)
	ctx, cancel := context.WithTimeout(context.Background(), desktopHelperTimeout)
	defer cancel()
	st, err := h.Status(ctx)
	switch {
	case err != nil:
		p.StatusError = err.Error()
	case st.ScreenLocked:
		p.ScreenLocked = true
	default:
		p.ScreenRecording, p.Control = grantWord(st.ScreenRecording), grantWord(st.Control)
		p.InputMonitoring = grantWord(st.InputMonitoring)
	}
	return p, nil
}

// OpenDesktopPermissionPane opens the System Settings pane of one grant.
func (a *App) OpenDesktopPermissionPane(grant string) error {
	if err := a.signedOut(); err != nil {
		return err
	}
	if _, err := desktopPaneURL(grant); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopHelperTimeout)
	defer cancel()
	return a.desktopHelperOf().OpenPane(ctx, grant)
}

// How long the administrator's password may take.
const desktopInstallTimeout = 3 * time.Minute

// InstallDesktopHelper installs the helper shipped in this app, root-owned.
// macOS shows its own password dialog; without that nothing is installed.
// everything lets agents use every app without asking.
func (a *App) InstallDesktopHelper(everything bool) error {
	if err := a.signedOut(); err != nil {
		return err
	}
	h := a.desktopHelperOf()
	if h.Bundled() == "" {
		return errors.New("this build of the app carries no desktop helper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopInstallTimeout)
	defer cancel()
	return h.Install(ctx, everything)
}

// RevealDesktopHelper selects the helper app in Finder.
func (a *App) RevealDesktopHelper() error {
	if err := a.signedOut(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopHelperTimeout)
	defer cancel()
	return a.desktopHelperOf().RevealInFinder(ctx)
}

// desktopGranted reports whether the helper says it holds both grants.
func desktopGranted(ctx context.Context, h desktopHelper) bool {
	ctx, cancel := context.WithTimeout(ctx, desktopHelperTimeout)
	defer cancel()
	st, err := h.Status(ctx)
	return err == nil && !st.ScreenLocked && st.ScreenRecording && st.Control
}
