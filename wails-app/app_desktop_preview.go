//go:build !production

// wails-app/app_desktop_preview.go
//
// The development preview of the desktop control step, for builds without the
// production tag (go test, wails dev). MONOAGENT_DESKTOP_PREVIEW=1 shows the
// step against a pretend helper whose grant arrives a few seconds after its
// "Open" button; "locked" shows the locked screen. It reads nothing and opens
// nothing.
package main

import (
	"context"
	"os"
	"sync"
	"time"
)

const desktopPreviewGrantAfter = 8 * time.Second

type previewDesktopHelper struct {
	locked bool
	mu     sync.Mutex
	opened map[string]time.Time
}

func (*previewDesktopHelper) preview()                             {}
func (*previewDesktopHelper) Bundled() string                      { return "" }
func (*previewDesktopHelper) Install(context.Context, bool) error  { return nil }
func (*previewDesktopHelper) Installed() bool                      { return true }
func (*previewDesktopHelper) Path() string                         { return "/Applications/MonoAgent Desktop Helper.app" }
func (*previewDesktopHelper) Restart(context.Context) error        { return nil }
func (*previewDesktopHelper) RevealInFinder(context.Context) error { return nil }

func (p *previewDesktopHelper) OpenPane(_ context.Context, grant string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.opened[grant]; !ok {
		p.opened[grant] = time.Now()
	}
	return nil
}

func (p *previewDesktopHelper) Status(context.Context) (desktopStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	granted := func(g string) bool {
		at, ok := p.opened[g]
		return ok && time.Since(at) >= desktopPreviewGrantAfter
	}
	return desktopStatus{ScreenLocked: p.locked, ScreenRecording: granted(desktopScreenRecording), Control: granted(desktopControl), InputMonitoring: granted(desktopInputMonitoring)}, nil
}

func newDesktopHelper() desktopHelper {
	switch v := os.Getenv(desktopPreviewEnv); v {
	case "1", "locked":
		return &previewDesktopHelper{locked: v == "locked", opened: map[string]time.Time{}}
	}
	return realDesktopHelper{}
}
