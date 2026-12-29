//go:build !production

package main

import "testing"

func TestDesktopPreview(t *testing.T) {
	t.Setenv(desktopPreviewEnv, "1")
	a := desktopApp(t, nil)
	p, err := a.GetDesktopPermissions()
	if err != nil || !p.Installed || !p.Preview || p.ScreenRecording != "missing" {
		t.Fatalf("preview = %+v, %v", p, err)
	}
	if err := a.OpenDesktopPermissionPane(desktopControl); err != nil {
		t.Fatalf("preview open: %v", err)
	}
	t.Setenv(desktopPreviewEnv, "locked")
	a = desktopApp(t, nil)
	if p, _ := a.GetDesktopPermissions(); !p.ScreenLocked {
		t.Fatalf("preview locked = %+v", p)
	}
}
