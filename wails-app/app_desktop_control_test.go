package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

type fakeDesktopControl struct{ ops []string }

func (f *fakeDesktopControl) Call(_ context.Context, r desktopctl.Request) (desktopctl.Response, error) {
	f.ops = append(f.ops, r.Op+" "+r.Ask.App)
	if r.Op == desktopctl.OpStatus {
		return desktopctl.Response{OK: true, Status: &desktopctl.Status{Holder: "mission:c1", StopKey: "on"}}, nil
	}
	if r.Ask.App == "Mail" {
		return desktopctl.Response{}, desktopctl.Errorf(desktopctl.CodeDenied, "no")
	}
	return desktopctl.Response{OK: true}, nil
}

func fakeDesktop(t *testing.T) *fakeDesktopControl {
	t.Helper()
	f := &fakeDesktopControl{}
	record := filepath.Join(t.TempDir(), "record.jsonl")
	rec, err := desktopctl.OpenRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	_ = rec.Append("s", "act", map[string]string{"app": "Notes"})
	_ = rec.Append("s", "stop", nil)
	client, installed := desktopClient, desktopInstalled
	desktopClient = func(bool) (desktopControlClient, error) { return f, nil }
	desktopInstalled = func() (string, bool) { return record, true }
	t.Cleanup(func() { desktopClient, desktopInstalled = client, installed })
	return f
}

func TestDesktopControlShowsItsActivityAndStops(t *testing.T) {
	a, _, _ := authorityFixture(t, true, nil)
	f := fakeDesktop(t)
	out := a.GetDesktopControl()
	for _, want := range []string{`"holder":"mission:c1"`, `"stopKey":"on"`, `"app":"Notes"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %s in %s", want, out)
		}
	}
	if strings.Index(out, `"event":"stop"`) > strings.Index(out, `"event":"act"`) {
		t.Fatalf("newest first: %s", out)
	}
	if out := a.StopDesktopControl(); !strings.Contains(out, `"ok"`) || f.ops[len(f.ops)-1] != "stop " {
		t.Fatalf("%s %v", out, f.ops)
	}
}

func TestMissionAppsAreSetAndThenAskedForOnScreen(t *testing.T) {
	a, log, _ := authorityFixture(t, true, nil)
	f := fakeDesktop(t)
	out := a.SetMissionDesktopApps("c1", []string{"Notes", "Mail"})
	if !strings.Contains(out, "Mail: denied") || strings.Join(f.ops, ",") != "request Notes,request Mail" {
		t.Fatalf("%s %v", out, f.ops)
	}
	got := ran(t, log)
	if len(got) != 1 || !strings.Contains(strings.Join([]string{got[0]}, " "), "desktop_apps") {
		t.Fatalf("calls %q", got)
	}
}

func TestMissionAppsNeedTheUsersYes(t *testing.T) {
	a, log, _ := authorityFixture(t, false, nil)
	f := fakeDesktop(t)
	a.SetMissionDesktopApps("c1", []string{"Notes"})
	if len(f.ops) != 0 || len(ran(t, log)) != 0 {
		t.Fatalf("%v %q", f.ops, ran(t, log))
	}
}
