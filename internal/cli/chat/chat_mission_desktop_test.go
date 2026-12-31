package chat

import (
	"context"
	"strings"
	"testing"
)

// No test reaches a real desktop helper.
func init() {
	desktopRestrict = func(context.Context, string, []string) error { return errNoDesktop }
}

func captureDesktop(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := desktopRestrict
	desktopRestrict = func(_ context.Context, group string, apps []string) error {
		got = append(got, group+"|"+strings.Join(apps, ","))
		return nil
	}
	t.Cleanup(func() { desktopRestrict = old })
	return &got
}

func TestAMissionTurnIsHeldToTheAppsChosenBeforeItStarted(t *testing.T) {
	f := newToggleFixture(t)
	got := captureDesktop(t)
	ctx := context.Background()

	if prompt, _ := missionDesktop(ctx, f.cfg, "default", f.conv.ID, false); prompt != "" || len(*got) != 0 {
		t.Fatalf("a chat that is no mission: %q %v", prompt, *got)
	}
	f.run(t, f.cfg, "settings", "set", f.conv.ID, "--chat-mode", "mission")
	prompt, _ := missionDesktop(ctx, f.cfg, "default", f.conv.ID, false)
	if !strings.Contains(prompt, "no desktop control") || (*got)[0] != f.conv.ID+"|" {
		t.Fatalf("no list: %q %v", prompt, *got)
	}
	if _, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"desktop_apps":["Notes","Mail"]}`); code != 0 {
		t.Fatal(out)
	}
	f.startTurn(t)
	prompt, _ = missionDesktop(ctx, f.cfg, "default", f.conv.ID, true)
	if !strings.Contains(prompt, "Notes, Mail") || (*got)[1] != f.conv.ID+"|Notes,Mail" {
		t.Fatalf("with a list: %q %v", prompt, *got)
	}
	if _, _, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"desktop_apps":["Notes","Safari"]}`); code == 0 {
		t.Fatal("an app was added after the mission started")
	}
	if _, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"desktop_apps":["Notes"]}`); code != 0 {
		t.Fatal("narrowing is always allowed: " + out)
	}
}
