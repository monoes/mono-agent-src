package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/account/accounttest"
)

// fakeDesktopHelper records what it was asked to do; it never touches the machine.
type fakeDesktopHelper struct {
	installed bool
	status    desktopStatus
	err       error
	opened    []string
	revealed  int
	asked     int
	restarted int
	bundled   string
	installs  []bool
}

func (f *fakeDesktopHelper) Bundled() string { return f.bundled }
func (f *fakeDesktopHelper) Install(_ context.Context, everything bool) error {
	f.installs = append(f.installs, everything)
	return nil
}

func (f *fakeDesktopHelper) Installed() bool { return f.installed }
func (f *fakeDesktopHelper) Path() string    { return "/Applications/Fake Helper.app" }
func (f *fakeDesktopHelper) Status(context.Context) (desktopStatus, error) {
	f.asked++
	return f.status, f.err
}
func (f *fakeDesktopHelper) Restart(context.Context) error        { f.restarted++; return nil }
func (f *fakeDesktopHelper) RevealInFinder(context.Context) error { f.revealed++; return nil }
func (f *fakeDesktopHelper) OpenPane(_ context.Context, grant string) error {
	f.opened = append(f.opened, grant)
	return nil
}

func desktopApp(t *testing.T, h desktopHelper) *App {
	t.Helper()
	accounttest.Install(t, accounttest.SignedIn)
	a := onboardingTestApp(t, "work")
	a.desktop = h
	old := readMacOSVersion
	readMacOSVersion = func() string { return "27.3" }
	t.Cleanup(func() { readMacOSVersion = old })
	return a
}

func TestDesktopControlPaneByVersion(t *testing.T) {
	for v, want := range map[string]string{
		"14.0": "accessibility", "15.7.1": "accessibility", "26": "accessibility", "26.9": "accessibility",
		"27.0": "deviceControl", "27.2.1": "deviceControl",
		"27.3": "systemOverride", "27.4": "systemOverride", "28.0": "systemOverride",
		"": "unknown", "x": "unknown",
	} {
		if got := desktopControlPane(v); got != want {
			t.Errorf("desktopControlPane(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestDesktopPaneURL(t *testing.T) {
	for grant, want := range map[string]string{
		desktopScreenRecording: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
		desktopControl:         "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
	} {
		if got, err := desktopPaneURL(grant); err != nil || got != want {
			t.Errorf("desktopPaneURL(%q) = %q, %v", grant, got, err)
		}
	}
	if _, err := desktopPaneURL("file:///x"); err == nil {
		t.Error("an unknown grant got a URL")
	}
}

func TestDefaultDesktopHelperIsNotInstalled(t *testing.T) {
	t.Setenv(desktopPreviewEnv, "")
	a := desktopApp(t, nil)
	p, err := a.GetDesktopPermissions()
	if err != nil || p.Installed || p.Preview || p.ScreenRecording != "unknown" || p.Control != "unknown" {
		t.Fatalf("default permissions = %+v, %v", p, err)
	}
	if err := a.OpenDesktopPermissionPane(desktopControl); err == nil {
		t.Error("opened a pane with no helper")
	}
	if err := a.RevealDesktopHelper(); err == nil {
		t.Error("revealed a helper that is not there")
	}
}

func TestDesktopPermissionsReportTheHelpersStatus(t *testing.T) {
	h := &fakeDesktopHelper{installed: true, status: desktopStatus{ScreenRecording: true}}
	a := desktopApp(t, h)
	p, err := a.GetDesktopPermissions()
	if err != nil {
		t.Fatal(err)
	}
	want := DesktopPermissions{Installed: true, HelperName: "Fake Helper", HelperPath: "/Applications/Fake Helper.app",
		MacOS: "27.3", ControlPane: "systemOverride", ScreenRecording: "granted", Control: "missing", InputMonitoring: "missing"}
	if *p != want {
		t.Fatalf("got %+v, want %+v", *p, want)
	}

	h.status = desktopStatus{ScreenLocked: true, ScreenRecording: true, Control: true}
	if p, _ = a.GetDesktopPermissions(); !p.ScreenLocked || p.ScreenRecording != "unknown" || p.Control != "unknown" {
		t.Fatalf("locked = %+v", p)
	}
	h.status, h.err = desktopStatus{ScreenRecording: true, Control: true}, errors.New("helper is not running")
	if p, _ = a.GetDesktopPermissions(); p.StatusError != "helper is not running" || p.ScreenRecording != "unknown" || p.Control != "unknown" {
		t.Fatalf("failed status = %+v", p)
	}
}

func TestDesktopOpenAndRevealGoToTheHelper(t *testing.T) {
	h := &fakeDesktopHelper{installed: true}
	a := desktopApp(t, h)
	if err := a.OpenDesktopPermissionPane(desktopScreenRecording); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenDesktopPermissionPane("other"); err == nil {
		t.Error("an unknown grant was accepted")
	}
	if err := a.RevealDesktopHelper(); err != nil {
		t.Fatal(err)
	}
	if len(h.opened) != 1 || h.opened[0] != desktopScreenRecording || h.revealed != 1 {
		t.Fatalf("opened %v, revealed %d", h.opened, h.revealed)
	}
}

func desktopStepStatus(s OnboardingState) string {
	for i, st := range s.Steps {
		if st.ID == "desktop" {
			if s.Steps[i-1].ID != "permissions" || s.Steps[i+1].ID != "firstRun" {
				return "misplaced"
			}
			return st.Status
		}
	}
	return ""
}

func TestDesktopStepOnlyWithAHelper(t *testing.T) {
	m := &onboardingMarks{Skipped: []string{"desktop"}}
	if got := desktopStepStatus(deriveOnboarding(m, onboardingFacts{ProfileCount: 1})); got != "" {
		t.Fatalf("no helper, step = %q", got)
	}
	f := onboardingFacts{ProfileCount: 1, DesktopHelper: true}
	if got := desktopStepStatus(deriveOnboarding(nil, f)); got != onboardingTodo {
		t.Fatalf("helper, legacy install, step = %q", got)
	}
	if got := desktopStepStatus(deriveOnboarding(m, f)); got != onboardingSkipped {
		t.Fatalf("skipped step = %q", got)
	}
	f.DesktopGranted = true
	if got := desktopStepStatus(deriveOnboarding(m, f)); got != onboardingDone {
		t.Fatalf("granted step = %q", got)
	}
}

func TestDesktopFactsReadTheHelperOnlyInTheFullRead(t *testing.T) {
	h := &fakeDesktopHelper{installed: true, status: desktopStatus{ScreenRecording: true, Control: true}}
	a := desktopApp(t, h)
	t.Setenv("MONOAGENTCLI_BIN", "/nonexistent")
	if f, _ := a.gatherOnboardingFacts(false); !f.DesktopHelper || f.DesktopGranted || h.asked != 0 {
		t.Fatalf("fast read: %+v, asked %d", f, h.asked)
	}
	if f, _ := a.gatherOnboardingFacts(true); !f.DesktopHelper || !f.DesktopGranted {
		t.Fatalf("full read: %+v", f)
	}
	if err := a.SkipOnboardingStep("desktop"); err != nil {
		t.Fatalf("skip desktop: %v", err)
	}
}

// The page reads an "error" key as a failed call (onboarding/callStep.js).
func TestDesktopPermissionsHasNoErrorKey(t *testing.T) {
	b, err := json.Marshal(DesktopPermissions{StatusError: "x"})
	if err != nil || strings.Contains(string(b), `"error"`) || !strings.Contains(string(b), `"statusError":"x"`) {
		t.Fatalf("%s %v", b, err)
	}
}
