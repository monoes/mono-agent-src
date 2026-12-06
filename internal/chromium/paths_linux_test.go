package chromium

import (
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
)

// A browser installed only as a flatpak (system-wide or the user's own) is
// detected, after PATH, and opened through its exported launcher.
func TestDetect_FlatpakBrowsers(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	testhome.SetHome(t, "/home/u")
	t.Setenv("XDG_DATA_HOME", "")
	for _, tc := range []struct{ id, launcher string }{
		{"chrome", "/var/lib/flatpak/exports/bin/com.google.Chrome"},
		{"brave", "/home/u/.local/share/flatpak/exports/bin/com.brave.Browser"},
	} {
		exists := func(p string) bool { return p == tc.launcher }
		var found bool
		for _, b := range Detect(exists) {
			if b.ID == tc.id {
				found = b.Installed
			}
		}
		if !found {
			t.Errorf("%s installed at %s is not detected", tc.id, tc.launcher)
		}
		if name, args, err := launchCommand(tc.id, exists); err != nil || name != tc.launcher || len(args) != 0 {
			t.Errorf("%s launches %q %q (%v), want %s", tc.id, name, args, err, tc.launcher)
		}
	}
	// PATH comes first.
	if paths := candidatePaths("chrome"); len(paths) == 0 || paths[0] != "/usr/bin/google-chrome" {
		t.Errorf("chrome candidates: %q", paths)
	}
}
