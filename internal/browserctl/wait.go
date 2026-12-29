package browserctl

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// `browser wait`'s conditions beyond "an element is there": text on the page,
// an element gone, the address, a quiet network, any of several elements. The
// page is looked at again until one holds; every look checks the tab's page
// against the caller's rules like any command.

//go:embed pagejs/wait.js
var waitBodyJS string

var waitJS = "/*mono:wait*/(() => {" + formLibJS + maskJS + waitBodyJS + "})()"

// WaitFor is what to wait for: exactly one of Text (within Selector when
// given), Gone, Any, URL and Idle.
type WaitFor struct {
	Selector string
	Text     string
	Gone     string
	Any      []string
	// URL matches the tab's address: a substring, or with * a pattern of
	// the whole address.
	URL string
	// Idle: the page has loaded and no request has finished for this long.
	Idle time.Duration
}

// WaitTimeoutError is a condition that never held.
type WaitTimeoutError struct {
	What  string
	After time.Duration
}

func (e *WaitTimeoutError) Error() string {
	return fmt.Sprintf("timed out after %s waiting for %s", e.After, e.What)
}

func (w WaitFor) what() string {
	switch {
	case w.Text != "":
		return fmt.Sprintf("the text %q", w.Text)
	case w.Gone != "":
		return w.Gone + " to be gone"
	case len(w.Any) > 0:
		return "any of " + strings.Join(w.Any, ", ")
	case w.URL != "":
		return "the address " + w.URL
	}
	return fmt.Sprintf("the page to be quiet for %s", w.Idle)
}

// waitPoll is how often the page is looked at.
var waitPoll = 250 * time.Millisecond

// Wait looks until w holds and returns what matched: the text, the selector or
// the address.
func (s *Session) Wait(ctx context.Context, w WaitFor, timeout time.Duration) (string, error) {
	var address *regexp.Regexp
	if strings.Contains(w.URL, "*") {
		address = regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(w.URL), `\*`, ".*") + "$")
	}
	deadline := time.Now().Add(timeout)
	var last error
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// The tab may have navigated: its new page must be one the caller may
		// look at, and the look is bound to it.
		err := s.UseTab(s.tabID)
		switch {
		case refusedSite(err) || errors.As(err, new(*PinnedOriginError)) || errors.As(err, new(*ParkedTabError)):
			return "", err
		case err != nil:
			last = err
		case w.URL != "":
			if (address != nil && address.MatchString(s.url)) || (address == nil && strings.Contains(s.url, w.URL)) {
				return s.url, nil
			}
		case !s.blankTab:
			var got struct {
				OK          bool    `json:"ok"`
				Which       string  `json:"which"`
				Quiet       float64 `json:"quiet"`
				BadSelector string  `json:"badSelector"`
			}
			// A page that is navigating answers with an error: look again.
			last = s.runPageJS(waitJS, map[string]any{"selector": w.Selector, "text": w.Text, "gone": w.Gone, "any": w.Any}, &got)
			if last != nil && strings.Contains(last.Error(), "dialog_open:") {
				return "", last // the page will not answer until the dialog is
			}
			if got.BadSelector != "" {
				return "", &BadSelectorError{Reason: clean(got.BadSelector, 300)}
			}
			if last == nil && got.OK && (w.Idle == 0 || got.Quiet >= float64(w.Idle.Milliseconds())) {
				if w.Idle > 0 {
					return "idle", nil
				}
				return got.Which, nil
			}
		}
		if !time.Now().Before(deadline) {
			if last != nil {
				return "", fmt.Errorf("%w (last look: %v)", &WaitTimeoutError{What: w.what(), After: timeout}, last)
			}
			return "", &WaitTimeoutError{What: w.what(), After: timeout}
		}
		timer := time.NewTimer(min(waitPoll, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}
