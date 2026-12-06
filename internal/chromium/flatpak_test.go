package chromium

import (
	"slices"
	"testing"
)

// The flatpak launchers of every Linux browser but Arc: the system one, then
// the user's under XDG_DATA_HOME or ~/.local/share, never a relative one.
func TestFlatpakPaths(t *testing.T) {
	for id, app := range map[string]string{
		"chrome": "com.google.Chrome", "edge": "com.microsoft.Edge", "brave": "com.brave.Browser",
		"vivaldi": "com.vivaldi.Vivaldi", "opera": "com.opera.Opera", "chromium": "org.chromium.Chromium",
	} {
		want := []string{"/var/lib/flatpak/exports/bin/" + app, "/home/u/.local/share/flatpak/exports/bin/" + app}
		if got := flatpakPaths(id, "/home/u", ""); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	if got := flatpakPaths("chrome", "/home/u", "/data/u"); !slices.Equal(got, []string{"/var/lib/flatpak/exports/bin/com.google.Chrome", "/data/u/flatpak/exports/bin/com.google.Chrome"}) {
		t.Errorf("with XDG_DATA_HOME: %q", got)
	}
	if got := flatpakPaths("chrome", "/home/u", "rel"); !slices.Equal(got, []string{"/var/lib/flatpak/exports/bin/com.google.Chrome", "/home/u/.local/share/flatpak/exports/bin/com.google.Chrome"}) {
		t.Errorf("with a relative XDG_DATA_HOME: %q", got)
	}
	if got := flatpakPaths("chrome", "", ""); !slices.Equal(got, []string{"/var/lib/flatpak/exports/bin/com.google.Chrome"}) {
		t.Errorf("with no home: %q", got)
	}
	if got := flatpakPaths("arc", "/home/u", ""); got != nil {
		t.Errorf("arc has no flatpak: %q", got)
	}
}
