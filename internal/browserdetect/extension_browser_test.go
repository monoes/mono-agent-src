package browserdetect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanExtensionBrowserMatchesInstalledBrowser(t *testing.T) {
	tmp := t.TempDir()
	chromeDir := filepath.Join(tmp, "chrome")
	braveDir := filepath.Join(tmp, "brave")
	if err := os.MkdirAll(filepath.Join(chromeDir, "Default"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(braveDir, "Default"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Put a fake executable for both Chrome and Brave.
	chromeBin := filepath.Join(tmp, "google-chrome")
	braveBin := filepath.Join(tmp, "brave-browser")
	if err := os.WriteFile(chromeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(braveBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Install the MonoAgent extension only in Brave's Preferences.
	prefs := `{"extensions":{"settings":{"abcdef":{"manifest":{"name":"MonoAgent Bridge","description":"MonoAgent"}}}}}`
	if err := os.WriteFile(filepath.Join(braveDir, "Default", "Preferences"), []byte(prefs), 0o644); err != nil {
		t.Fatal(err)
	}

	specs := []browserSpec{
		{name: "Google Chrome", userData: chromeDir, candidates: []string{chromeBin}},
		{name: "Brave Browser", userData: braveDir, candidates: []string{braveBin}},
	}
	match, found, checked := scanExtensionBrowser(specs)
	if !found || !checked {
		t.Fatalf("expected found=true checked=true, got found=%v checked=%v", found, checked)
	}
	if match.Name != "Brave Browser" {
		t.Fatalf("expected Brave Browser, got %q", match.Name)
	}
	if match.Executable != braveBin {
		t.Fatalf("expected %q, got %q", braveBin, match.Executable)
	}
	if match.UserDataDir != braveDir {
		t.Fatalf("expected %q, got %q", braveDir, match.UserDataDir)
	}
}
