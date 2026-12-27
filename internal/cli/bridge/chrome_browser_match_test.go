package bridge

import (
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserdetect"
)

type neverConnectedBridge struct{}

func (neverConnectedBridge) IsConnected() bool { return false }

func TestEnsureConnectedLaunchesMatchedExtensionBrowser(t *testing.T) {
	prevInst, prevRun, prevFind, prevExt, prevStart := isExtensionInstalled, isChromeRunning, findLocalChromePath, findExtensionBrowser, startBrowser
	t.Cleanup(func() {
		isExtensionInstalled, isChromeRunning, findLocalChromePath, findExtensionBrowser, startBrowser = prevInst, prevRun, prevFind, prevExt, prevStart
	})

	isExtensionInstalled = func() bool { return true }
	isChromeRunning = func() bool { return false }
	findLocalChromePath = func() string { return "/Applications/Google Chrome" }
	findExtensionBrowser = func() (browserdetect.BrowserMatch, bool, bool) {
		return browserdetect.BrowserMatch{
			Name:        "Brave Browser",
			UserDataDir: "/tmp/brave",
			Executable:  "/Applications/Brave Browser",
		}, true, true
	}

	var launched string
	startBrowser = func(path string) error {
		launched = path
		return nil
	}

	err := EnsureConnected(neverConnectedBridge{}, 10*time.Millisecond, Hints{
		Route:         func(ConnChecker) string { return "" },
		RouteWaitPoll: 5 * time.Millisecond,
		Lifetime:      func(ConnChecker) string { return "" },
		Refusal:       func() string { return "" },
	})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if launched != "/Applications/Brave Browser" {
		t.Fatalf("launched %q, want /Applications/Brave Browser", launched)
	}
	if !strings.Contains(err.Error(), "Brave Browser") {
		t.Fatalf("expected error to name Brave Browser, got: %v", err)
	}
}
