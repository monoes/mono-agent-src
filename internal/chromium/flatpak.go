package chromium

import "path/filepath"

// flatpakIDs are the Flathub app ids of the browsers that have one. A
// flatpak browser is not on PATH by its usual name: flatpak exports a
// launcher named after the app id, which runs `flatpak run <id>`.
var flatpakIDs = map[string]string{
	"chrome":   "com.google.Chrome",
	"edge":     "com.microsoft.Edge",
	"brave":    "com.brave.Browser",
	"vivaldi":  "com.vivaldi.Vivaldi",
	"opera":    "com.opera.Opera",
	"chromium": "org.chromium.Chromium",
}

// systemFlatpakBin is where a system-wide flatpak install exports its
// launchers (owned by root).
const systemFlatpakBin = "/var/lib/flatpak/exports/bin"

// flatpakPaths are id's exported flatpak launchers: the system install's
// first, then the user's own under dataHome (XDG_DATA_HOME), else under
// home/.local/share. A relative dataHome or home is not used, so every
// candidate stays absolute.
func flatpakPaths(id, home, dataHome string) []string {
	app, ok := flatpakIDs[id]
	if !ok {
		return nil
	}
	paths := []string{filepath.Join(systemFlatpakBin, app)}
	if !filepath.IsAbs(dataHome) {
		dataHome = ""
		if filepath.IsAbs(home) {
			dataHome = filepath.Join(home, ".local", "share")
		}
	}
	if dataHome != "" {
		paths = append(paths, filepath.Join(dataHome, "flatpak", "exports", "bin", app))
	}
	return paths
}
