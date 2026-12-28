package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/extension"
)

func TestBrowserRowsFlagAStaleExtension(t *testing.T) {
	rows := browserRows([]extension.ConnInfo{
		{Instance: "a", Version: "1.4.0"},
		{Instance: "b", Version: extension.MinExtension},
		{Instance: "c", Version: "1.12.0"},
		{Instance: "d", Version: extension.FullExtension},
		{Instance: "e"},
	})
	if len(rows) != 5 {
		t.Fatalf("rows = %d", len(rows))
	}
	if !rows[0].Outdated || rows[0].Warning == "" {
		t.Errorf("1.4.0 should be outdated with a warning: %+v", rows[0])
	}
	if rows[1].Outdated || !strings.Contains(rows[1].Warning, extension.FullExtension) {
		t.Errorf("MinExtension (below FullExtension) should not be outdated but should warn about %s: %+v", extension.FullExtension, rows[1])
	}
	if rows[2].Outdated || !strings.Contains(rows[2].Warning, "1.12.0") || !strings.Contains(rows[2].Warning, extension.FullExtension) {
		t.Errorf("1.12.0 should not be outdated but should warn about %s: %+v", extension.FullExtension, rows[2])
	}
	if rows[3].Outdated || rows[3].Warning != "" {
		t.Errorf("FullExtension is current and should have no warning: %+v", rows[3])
	}
	if !rows[4].Outdated || rows[4].Warning == "" {
		t.Errorf("an extension that sends no version is outdated: %+v", rows[4])
	}
}

func TestMissedFirstLoadWarning(t *testing.T) {
	w112 := missedFirstLoadWarning("1.12.0")
	if !strings.Contains(w112, "1.12.0") || !strings.Contains(w112, extension.FullExtension) || !strings.Contains(w112, "update the extension") {
		t.Errorf("1.12.0 warning = %q, want exact version and update hint", w112)
	}

	wCurrent := missedFirstLoadWarning(extension.FullExtension)
	if strings.Contains(wCurrent, "older") || strings.Contains(wCurrent, "update the extension") {
		t.Errorf("%s warning must not blame an older extension: %q", extension.FullExtension, wCurrent)
	}
	if !strings.Contains(wCurrent, "browser reload") {
		t.Errorf("%s warning should advise browser reload: %q", extension.FullExtension, wCurrent)
	}

	wNewer := missedFirstLoadWarning("1.14.0")
	if wNewer != wCurrent {
		t.Errorf("1.14.0 warning = %q, want %q", wNewer, wCurrent)
	}
}
