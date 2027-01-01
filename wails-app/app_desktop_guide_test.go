package main

import (
	"context"
	"strings"
	"testing"
)

func TestInputMonitoringIsTheThirdGrant(t *testing.T) {
	f := &fakeDesktopHelper{installed: true, status: desktopStatus{ScreenRecording: true, Control: true}}
	a := desktopApp(t, f)
	p, err := a.GetDesktopPermissions()
	if err != nil || p.InputMonitoring != "missing" {
		t.Fatalf("%+v %v", p, err)
	}
	if url, err := desktopPaneURL(desktopInputMonitoring); err != nil || !strings.HasSuffix(url, "?Privacy_ListenEvent") {
		t.Fatal(url, err)
	}
	// The stop key is recommended: the two others still count as granted.
	if !desktopGranted(context.Background(), f) {
		t.Fatal("not granted without the stop key")
	}
}

func TestTheGuideShowsTheHelperAndNothingWithoutIt(t *testing.T) {
	var shown []string
	closed := 0
	oldShow, oldClose := showGuidePanel, closeGuidePanel
	showGuidePanel = func(app, title, body, chip string) { shown = append(shown, app+"|"+title) }
	closeGuidePanel = func() { closed++ }
	t.Cleanup(func() { showGuidePanel, closeGuidePanel = oldShow, oldClose })

	a := desktopApp(t, &fakeDesktopHelper{installed: true})
	if err := a.ShowDesktopGuide("T", "B", "C"); err != nil {
		t.Fatal(err)
	}
	a.CloseDesktopGuide()
	if len(shown) != 1 || shown[0] != "/Applications/Fake Helper.app|T" || closed != 1 {
		t.Fatal(shown, closed)
	}
	a = desktopApp(t, &fakeDesktopHelper{})
	if err := a.ShowDesktopGuide("T", "B", "C"); err == nil || len(shown) != 1 {
		t.Fatal("shown without a helper")
	}
}

func TestRestartAsksTheHelperOnly(t *testing.T) {
	f := &fakeDesktopHelper{installed: true}
	if err := desktopApp(t, f).RestartDesktopHelper(); err != nil || f.restarted != 1 {
		t.Fatal(err, f.restarted)
	}
}
