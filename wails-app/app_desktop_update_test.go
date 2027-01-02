package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

type outdatedDesktopHelper struct{ *fakeDesktopHelper }

func (outdatedDesktopHelper) Outdated() bool { return true }

// helperBundle writes a pretend helper app whose program is content.
func helperBundle(t *testing.T, dir, content string) string {
	t.Helper()
	app := filepath.Join(dir, desktopctl.HelperName+".app")
	macos := filepath.Join(app, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macos, desktopctl.HelperExe), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestAHelperThatDiffersFromTheShippedOneIsOutdated(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only the macOS app carries a helper")
	}
	app := t.TempDir()
	oldExe, oldInstalled := desktopExecutable, installedRootHelper
	t.Cleanup(func() { desktopExecutable, installedRootHelper = oldExe, oldInstalled })
	desktopExecutable = func() (string, error) { return filepath.Join(app, "Contents", "MacOS", "MonoAgent"), nil }
	installed := ""
	installedRootHelper = func() (string, bool) { return installed, installed != "" }
	h := realDesktopHelper{}
	if h.Outdated() {
		t.Error("nothing shipped, nothing installed")
	}
	helperBundle(t, filepath.Join(app, "Contents", "Helpers"), "new")
	if h.Outdated() {
		t.Error("not installed is not outdated")
	}
	installed = helperBundle(t, t.TempDir(), "old")
	if !h.Outdated() {
		t.Error("an older helper was not seen")
	}
	installed = helperBundle(t, t.TempDir(), "new")
	if h.Outdated() {
		t.Error("the same program is outdated")
	}
}

func TestDesktopPermissionsSayTheHelperIsOutdated(t *testing.T) {
	f := &fakeDesktopHelper{installed: true, bundled: "/x/H.app", status: desktopStatus{ScreenRecording: true, Control: true}}
	a := desktopApp(t, outdatedDesktopHelper{f})
	p, err := a.GetDesktopPermissions()
	if err != nil || !p.Installed || !p.Outdated {
		t.Fatalf("%+v %v", p, err)
	}
	// The update is the install again, which keeps the rules already there.
	if err := a.InstallDesktopHelper(false); err != nil || len(f.installs) != 1 || f.installs[0] {
		t.Fatal(err, f.installs)
	}
}
