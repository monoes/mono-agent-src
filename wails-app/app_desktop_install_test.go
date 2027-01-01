package main

import "testing"

func TestABundledHelperShowsTheStepAndInstalls(t *testing.T) {
	f := &fakeDesktopHelper{bundled: "/Applications/MonoAgent.app/Contents/Helpers/H.app"}
	a := desktopApp(t, f)
	p, err := a.GetDesktopPermissions()
	if err != nil || p.Installed || !p.Bundled {
		t.Fatalf("%+v %v", p, err)
	}
	if facts, _ := a.gatherOnboardingFacts(false); !facts.DesktopHelper || facts.DesktopGranted {
		t.Fatalf("%+v", facts)
	}
	if err := a.InstallDesktopHelper(false); err != nil || len(f.installs) != 1 || f.installs[0] {
		t.Fatal(err, f.installs)
	}
	f.bundled = ""
	if err := a.InstallDesktopHelper(true); err == nil || len(f.installs) != 1 {
		t.Fatal("installed with nothing to install")
	}
}
