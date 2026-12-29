package bridge

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/monoes/mono-agent/internal/browserdetect"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/extension"
)

// ConnChecker is the minimal slice of browser.ExtensionBridge that
// EnsureConnected needs.
type ConnChecker interface {
	IsConnected() bool
}

// pairingURLProvider is implemented only by *extension.ServerBridge (not
// the relay-through-another-process bridge) — see its doc comment for why.
// A plain interface here (rather than importing *extension.ServerBridge)
// keeps EnsureConnected working against the bridge.ExtensionBridge
// abstraction it already takes.
type pairingURLProvider interface {
	PairingURL() (string, bool)
}

// addrProvider is implemented by the bridge that owns the extension server
// (*extension.ServerBridge); the relay bridge doesn't bind anything itself.
type addrProvider interface {
	Addr() (string, bool)
}

// FallbackPortHint explains a bridge that had to take the fallback port.
// Without it "make sure the extension is enabled in chrome://extensions"
// sends people to the one place that has nothing wrong with it: the usual
// cause is another program holding 9222 — commonly a Chrome or Chromium
// started with --remote-debugging-port=9222, which *answers* the extension's
// handshake (with an HTTP 403) instead of refusing it, so the extension sits
// on the wrong port. Returns "" when the bridge is on the expected port, or
// when it can't say.
func FallbackPortHint(bridge ConnChecker) string {
	p, ok := bridge.(addrProvider)
	if !ok {
		return ""
	}
	addr, bound := p.Addr()
	if !bound {
		return ""
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == extension.DefaultExtensionPort {
		return ""
	}
	// An operator who set the port themselves has not "fallen back" to
	// anything, and telling them a Chrome is holding 9222 when they asked
	// for 9400 sends them after a problem they do not have.
	if extension.PortOverride() != "" {
		return ""
	}
	return fmt.Sprintf("\nNote: the bridge is listening on %s, not the usual port %s, because another program already holds %s "+
		"(most often a Chrome or Chromium started with --remote-debugging-port=%s). Close that program, or open the extension "+
		"side panel and set the server URL to ws://%s/monoagent.",
		addr, extension.DefaultExtensionPort, extension.DefaultExtensionPort, extension.DefaultExtensionPort, addr)
}

// openURLInBrowser opens url in the system's default browser, cross-platform.
// A var, not a plain func, so tests can stub it out — tryOpenPairingPage's
// own tests must not actually launch a browser.
var openURLInBrowser = clicore.OpenURLInBrowser

// tryOpenPairingPage opens the bridge's one-time auto-pairing page in the
// user's browser, at most once per call site (tracked via the opened
// pointer the caller owns) and only once the server has actually bound a
// port and can mint a nonce (see PairingURL). Failures are non-fatal —
// falling back to the popup's manual "Pairing token" field always works —
// so this only logs, never returns an error.
func tryOpenPairingPage(bridge ConnChecker, opened *bool, refusal func() string) {
	if *opened {
		return
	}
	p, ok := bridge.(pairingURLProvider)
	if !ok {
		*opened = true // never will be ready (relay bridge) — stop trying
		return
	}
	// Starting a pairing flow in the user's browser is the operator's act (it is what
	// `extension pair --open` does, and that is gated): a model's turn that runs a browser
	// command must not be able to cause it. Decided before PairingURL, which mints the nonce.
	// No refusal func means no operator check was wired, which is a refusal too.
	why := "no operator check is wired"
	if refusal != nil {
		why = refusal()
	}
	if why != "" {
		*opened = true
		fmt.Fprintf(os.Stderr, "  (not opening the extension pairing page: %s — to pair the extension, run this yourself in your own terminal: monoagentcli extension pair --open)\n", why)
		return
	}
	url, ready := p.PairingURL()
	if !ready {
		return // server hasn't bound yet — the caller's poll loop retries
	}
	*opened = true
	if err := openURLInBrowser(url); err != nil {
		fmt.Fprintf(os.Stderr, "  (could not auto-open the pairing page: %v — paste the token into the extension side panel manually)\n", err)
	} else {
		fmt.Fprintln(os.Stderr, "  Opened the extension pairing page in your browser — it should pair automatically.")
	}
}

// Thin names for the internal/browserdetect helpers this file (and its
// tests) always used.
// findLocalChromePath and isChromeRunning are vars so tests can drive EnsureConnected's wait loops
// without a real browser.
var (
	findLocalChromePath  = browserdetect.FindBrowser
	isChromeRunning      = browserdetect.IsBrowserRunning
	findExtensionBrowser = browserdetect.ExtensionBrowser
)

// startBrowser launches the browser at path detached from this terminal's
// process group (so Ctrl-C on the CLI does not signal the user's browser)
// and reaps it. A var so tests can observe the launch without starting a
// real browser.
var startBrowser = func(path string) error {
	cmd := exec.Command(path)
	if err := clicore.DetachStart(cmd); err != nil {
		return err
	}
	// Reap the launched browser so it never lingers as a zombie child.
	go func() { _ = cmd.Wait() }()
	return nil
}

var getExtensionDir = browserdetect.ExtensionDir

// isExtensionInstalled reports whether the extension was found. When the
// scan couldn't tell (e.g. a profile directory is unreadable — see
// browserdetect.ExtensionInstalled), this returns true so the caller doesn't
// block on a claim it can't back up; the real answer is whichever way
// EnsureConnected's own connect-and-wait below actually goes.
var isExtensionInstalled = func() bool {
	found, checked := browserdetect.ExtensionInstalled()
	return found || !checked
}

// Hints are what EnsureConnected appends to a bridge that did not connect, from the CLI
// around it.
type Hints struct {
	// Route explains, for a bridge narrowed to a profile, why no browser may run it ("" when
	// none applies).
	Route func(bridge ConnChecker) string
	// RouteWaitPoll is how often EnsureConnected re-checks while it waits for a profile's
	// browser.
	RouteWaitPoll time.Duration
	// Lifetime explains a bridge that lives only as long as this command ("" when none applies).
	Lifetime func(bridge ConnChecker) string
	// Refusal is why this process may not start the extension pairing flow, "" for the operator's
	// own terminal (the CLI passes opgate.Refusal; this package cannot import it). Nil refuses.
	Refusal func() string
}

// EnsureConnected returns once the extension bridge is connected.
// If the extension is not installed, it returns an immediate error without launching Chrome.
// If Chrome is already running, it waits for the extension connection without spawning extra instances.
// If Chrome is not running, it launches Chrome once and waits up to timeout for the extension to connect.
func EnsureConnected(bridge ConnChecker, timeout time.Duration, h Hints) error {
	// no bridge will ever connect for this process: no wait, no browser launch
	if err := extension.PortRefusal(); err != nil {
		return err
	}
	if bridge.IsConnected() {
		return nil
	}

	routeHint := func() string {
		if h.Route == nil {
			return ""
		}
		return h.Route(bridge)
	}
	lifetimeHint := func() string {
		if h.Lifetime == nil {
			return ""
		}
		return h.Lifetime(bridge)
	}

	// 0. Browsers are attached, just none this profile may use. The
	// extension is plainly installed and a browser is plainly running, so
	// neither check below applies, and launching another browser would not
	// pick the right one. Wait for this profile's browser (its service
	// worker may be asleep), then say how to bind one.
	if hint := routeHint(); hint != "" {
		poll := h.RouteWaitPoll
		if poll <= 0 {
			poll = 250 * time.Millisecond
		}
		deadline := time.Now().Add(timeout)
		for !bridge.IsConnected() && time.Now().Before(deadline) {
			time.Sleep(poll)
		}
		if bridge.IsConnected() {
			return nil
		}
		return fmt.Errorf("no browser for this profile connected within %s%s", timeout, routeHint())
	}

	// 1. Check if the extension is installed
	if !isExtensionInstalled() {
		extDir := getExtensionDir()
		if extDir == "" {
			installDir := "~/.monoagent/extension"
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				installDir = filepath.Join(home, ".monoagent", "extension")
			}
			return fmt.Errorf("MonoAgent Chrome extension is not installed in Chrome.\nPlease install it before running:\n  1. Run: monoagentcli extension install (creates %s)\n  2. Open Google Chrome and go to chrome://extensions\n  3. Enable \"Developer mode\" (toggle at top right)\n  4. Click \"Load unpacked\" and select: %s\n  5. Ensure \"MonoAgent Bridge\" is enabled, then run: monoagentcli extension pair --open", installDir, installDir)
		}
		return fmt.Errorf("MonoAgent Chrome extension is not installed in Chrome.\nPlease install it before running:\n  1. Open Google Chrome and go to chrome://extensions\n  2. Enable \"Developer mode\" (toggle at top right)\n  3. Click \"Load unpacked\" and select: %s\n  4. Ensure \"MonoAgent Bridge\" is enabled, then run: monoagentcli extension pair --open", extDir)
	}

	// Tracks whether we've already opened (or given up trying to open) the
	// auto-pairing page for this call — tryOpenPairingPage retries on its
	// own via the wait loops below until the bridge server has bound a
	// port and can mint a nonce, then opens at most once.
	pairingOpened := false

	// 2. Extension is installed. Check if Chrome is already running.
	if isChromeRunning() {
		// Chrome is already running, do NOT launch another Chrome instance.
		// Wait for the extension bridge to connect in case the service worker is waking up.
		deadline := time.Now().Add(timeout)
		for !bridge.IsConnected() && time.Now().Before(deadline) {
			tryOpenPairingPage(bridge, &pairingOpened, h.Refusal)
			time.Sleep(500 * time.Millisecond)
		}
		if !bridge.IsConnected() {
			return fmt.Errorf("Chrome is running, but the MonoAgent extension did not connect within %s — make sure the extension is enabled in chrome://extensions and reload it if necessary%s%s%s", timeout, FallbackPortHint(bridge), lifetimeHint(), routeHint())
		}
		return nil
	}

	// 3. Chrome is not running, so launch it once. Opening a browser window on the user's screen
	// is the operator's act (like the pairing page above): a model's turn must not cause it. No
	// refusal func means no operator check was wired, which is a refusal too.
	why := "no operator check is wired"
	if h.Refusal != nil {
		why = h.Refusal()
	}
	if why != "" {
		return fmt.Errorf("no browser is running and this process may not launch one (%s) — start your browser (and the monoagent bridge) yourself, in your own terminal or session, then run the command again", why)
	}
	var browserName, chromePath string
	if m, found, _ := findExtensionBrowser(); found {
		browserName = m.Name
		chromePath = m.Executable
	}
	if chromePath == "" {
		chromePath = findLocalChromePath()
	}
	if browserName == "" {
		browserName = "Chrome"
	}
	if chromePath == "" {
		return fmt.Errorf("Chrome extension is installed, but %s executable was not found on this machine", browserName)
	}

	fmt.Fprintf(os.Stderr, "%s is not running — launching it to connect the MonoAgent extension...\n", browserName)
	if err := startBrowser(chromePath); err != nil {
		return fmt.Errorf("launching %s: %w", browserName, err)
	}

	deadline := time.Now().Add(timeout)
	for !bridge.IsConnected() && time.Now().Before(deadline) {
		tryOpenPairingPage(bridge, &pairingOpened, h.Refusal)
		time.Sleep(500 * time.Millisecond)
	}
	if !bridge.IsConnected() {
		return fmt.Errorf("%s was opened, but the MonoAgent extension did not connect within %s — make sure it is enabled in chrome://extensions and reload it if necessary%s%s%s", browserName, timeout, FallbackPortHint(bridge), lifetimeHint(), routeHint())
	}
	return nil
}
