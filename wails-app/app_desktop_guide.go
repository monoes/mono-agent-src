// wails-app/app_desktop_guide.go
//
// The floating card that sits by System Settings while the user grants the
// desktop helper its permissions: the helper's icon, to drag into the list.
// It only shows and drags a file; it changes no setting.
package main

import (
	"context"
)

// Variables for tests (app_desktop_guide_darwin.go has the panel).
var (
	showGuidePanel  = nativeShowGuide
	closeGuidePanel = nativeCloseGuide
)

// ShowDesktopGuide shows or updates the card. The words come from the screen
// that asks, already in the user's language.
func (a *App) ShowDesktopGuide(title, body, chip string) error {
	if err := a.signedOut(); err != nil {
		return err
	}
	h := a.desktopHelperOf()
	if !h.Installed() {
		return errNoDesktopHelper
	}
	if _, preview := h.(previewMarker); preview {
		return nil
	}
	showGuidePanel(h.Path(), title, body, chip)
	return nil
}

// CloseDesktopGuide takes the card away.
func (a *App) CloseDesktopGuide() { closeGuidePanel() }

// RestartDesktopHelper quits the helper so that a new grant takes effect.
func (a *App) RestartDesktopHelper() error {
	if err := a.signedOut(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopHelperTimeout)
	defer cancel()
	return a.desktopHelperOf().Restart(ctx)
}
