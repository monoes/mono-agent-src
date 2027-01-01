// wails-app/app_desktop_helper.go
//
// The desktop-control helper as the app sees it. The helper is a separate app
// that holds the macOS permissions (app_desktop_real.go). Only the helper can
// read its own permissions: nothing here ever asks about this process's.
package main

import (
	"context"
	"errors"
	"fmt"
)

// The grants the helper needs; Input Monitoring only for the stop key.
const (
	desktopScreenRecording = "screenRecording"
	desktopControl         = "control"
	desktopInputMonitoring = "inputMonitoring"
)

// desktopStatus is what the helper reports about itself. With the screen
// locked the grants are not meaningful.
type desktopStatus struct {
	ScreenRecording bool
	Control         bool
	InputMonitoring bool
	ScreenLocked    bool
}

// desktopHelper is what the real helper integration implements.
type desktopHelper interface {
	// Installed reports whether the helper is on this Mac. It is asked on
	// every onboarding state read: a file check, nothing slower.
	Installed() bool
	// Bundled is the helper app shipped inside this app, "" when there is none.
	Bundled() string
	// Install puts the bundled helper in place; macOS asks for an
	// administrator's password. everything: no approval prompts at all.
	Install(ctx context.Context, everything bool) error
	// Path is the helper app bundle's absolute path.
	Path() string
	// Status asks the running helper (starting it if need be) for its own
	// permissions. It returns by ctx's deadline.
	Status(ctx context.Context) (desktopStatus, error)
	// Restart quits the helper, so that a new grant takes effect; the next
	// Status starts it again.
	Restart(ctx context.Context) error
	// RevealInFinder selects the helper app in a Finder window.
	RevealInFinder(ctx context.Context) error
	// OpenPane has the helper register for the grant if macOS needs that,
	// then opens desktopPaneURL(grant).
	OpenPane(ctx context.Context, grant string) error
}

// desktopPreviewEnv turns on the development preview (app_desktop_preview.go).
const desktopPreviewEnv = "MONOAGENT_DESKTOP_PREVIEW"

var errNoDesktopHelper = errors.New("the desktop control helper is not installed")

// noDesktopHelper stands for a machine without the helper (tests).
type noDesktopHelper struct{}

func (noDesktopHelper) Installed() bool { return false }
func (noDesktopHelper) Bundled() string { return "" }
func (noDesktopHelper) Install(context.Context, bool) error {
	return errNoDesktopHelper
}
func (noDesktopHelper) Path() string { return "" }
func (noDesktopHelper) Status(context.Context) (desktopStatus, error) {
	return desktopStatus{}, errNoDesktopHelper
}
func (noDesktopHelper) Restart(context.Context) error          { return errNoDesktopHelper }
func (noDesktopHelper) RevealInFinder(context.Context) error   { return errNoDesktopHelper }
func (noDesktopHelper) OpenPane(context.Context, string) error { return errNoDesktopHelper }

// desktopPaneURL is the System Settings pane for a grant. On macOS 27.3 the
// Privacy_Accessibility anchor belongs to the pane titled "System & App
// Protection Override" (read from the settings extension, not tried by
// opening it); the on-screen steps name the pane for navigating by hand.
func desktopPaneURL(grant string) (string, error) {
	const base = "x-apple.systempreferences:com.apple.preference.security?"
	switch grant {
	case desktopScreenRecording:
		return base + "Privacy_ScreenCapture", nil
	case desktopControl:
		return base + "Privacy_Accessibility", nil
	case desktopInputMonitoring:
		return base + "Privacy_ListenEvent", nil
	}
	return "", fmt.Errorf("unknown desktop permission %q", grant)
}
