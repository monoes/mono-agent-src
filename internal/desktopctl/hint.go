package desktopctl

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
)

var helperInstalled = func() bool {
	home, err := Home()
	if err != nil || runtime.GOOS != "darwin" {
		return false
	}
	_, _, ok := InstalledApp(home)
	return ok
}

// refusalWords mark an error that is a rule's answer: it is never hinted.
var refusalWords = []string{"blocked", "approv", "browser_off", "not allowed", "not_allowed", "refused", "denied", "hil"}

// technical is true for a browser that stopped answering, which a native dialog
// (file picker, print, system prompt) in front of the page does.
func technical(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, w := range refusalWords {
		if strings.Contains(msg, w) {
			return false
		}
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "timed out")
}

// WithHint adds the desktop control hint to a technical error when the helper
// is installed. Every other error is returned unchanged.
func WithHint(err error) error {
	if err == nil || !technical(err) || !helperInstalled() {
		return err
	}
	return fmt.Errorf("%w. If a native dialog is blocking the browser, desktop control can look at it (`monoagentcli ref desktop`); do not repeat an action that may have gone through", err)
}
