package bot

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

func sleepRandomCtx(ctx context.Context, minD, maxD time.Duration) error {
	d := minD
	if maxD > minD {
		d += time.Duration(rand.Int64N(int64(maxD - minD)))
	}
	if d <= 0 {
		if ctx != nil {
			return ctx.Err()
		}
		return nil
	}
	if ctx == nil {
		time.Sleep(d)
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// --------------------------------------------------------------------------
// Character-level human typing
// --------------------------------------------------------------------------

// WriteHumanLike types text into an element character-by-character with
// randomized inter-key delays (50-250 ms). After the full text has been
// entered a post-typing pause of 1-3 seconds is applied. The pacing keeps
// long-running automation on the user's own logged-in session stable; no
// typing mistakes are simulated.
//
// The page parameter is used for keyboard events (page.Keyboard.Type) instead
// of el.Type. This is critical because some sites (e.g. Instagram) replace the
// initial element (textarea) with a different one (contenteditable div) when
// focused. Using page-level keyboard events ensures keystrokes reach whatever
// element currently has focus, not the potentially-detached original element.
func WriteHumanLike(page *rod.Page, el *rod.Element, text string) error {
	var ctx context.Context
	if page != nil {
		ctx = page.GetContext()
	}
	return WriteHumanLikeCtx(ctx, page, el, text)
}

// WriteHumanLikeCtx is WriteHumanLike with explicit context cancellation
// between keystrokes and settle pauses.
func WriteHumanLikeCtx(ctx context.Context, page *rod.Page, el *rod.Element, text string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	// Click and focus the element to ensure it's active. Some sites swap the
	// underlying DOM node on focus (e.g. textarea → contenteditable div), so
	// after this point we use page.Keyboard for all keystroke delivery.
	_ = el.Click(proto.InputMouseButtonLeft, 1)
	if err := sleepRandomCtx(ctx, 200*time.Millisecond, 400*time.Millisecond); err != nil {
		return err
	}
	_ = el.Focus()
	if err := sleepRandomCtx(ctx, 100*time.Millisecond, 200*time.Millisecond); err != nil {
		return err
	}

	for i, ch := range text {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if err := typeCharacter(page, ch); err != nil {
			return fmt.Errorf("typing char at index %d failed: %w", i, err)
		}

		// Randomized inter-keystroke delay.
		if err := sleepRandomCtx(ctx, 50*time.Millisecond, 250*time.Millisecond); err != nil {
			return err
		}
	}

	// Post-typing settle pause.
	return sleepRandomCtx(ctx, 1*time.Second, 3*time.Second)
}

// typeCharacter types a single rune via the page keyboard. For standard BMP
// characters it uses page.Keyboard.Type() with the rune converted to an
// input.Key. For non-BMP characters (emoji, etc.) it falls back to
// page.InsertText() which uses CDP Input.insertText.
func typeCharacter(page *rod.Page, ch rune) error {
	// Use InsertText for any character outside the printable ASCII range that
	// Rod's keyboard map may not support (e.g. newlines, emoji, accented chars).
	if ch > 0x7E || ch < 0x20 {
		return page.InsertText(string(ch))
	}
	err := rod.Try(func() {
		if typeErr := page.Keyboard.Type(input.Key(ch)); typeErr != nil {
			// Fallback for supported-range chars with no key mapping.
			_ = page.InsertText(string(ch))
		}
	})
	if err != nil {
		// Panic recovered by rod.Try — use InsertText as fallback.
		return page.InsertText(string(ch))
	}
	return nil
}

// --------------------------------------------------------------------------
// Click helpers
// --------------------------------------------------------------------------

// ClickAndWaitNavigation clicks an element and waits for the resulting page
// navigation to complete. The navigation listener is set up BEFORE the click
// so that fast navigations are never missed.
func ClickAndWaitNavigation(page *rod.Page, el *rod.Element) error {
	// Subscribe to the navigation event before triggering the click.
	wait := page.MustWaitNavigation()

	if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Errorf("click failed: %w", err)
	}

	wait()
	return nil
}

// --------------------------------------------------------------------------
// Element location helpers
// --------------------------------------------------------------------------

// FindElementWithAlternatives tries to locate an element using the primary
// CSS selector. If that fails within a short initial probe, each alternative
// selector is tried in order. The first successful match is returned.
// If no selector matches within timeout the function returns an error.
func FindElementWithAlternatives(page *rod.Page, primary string, alternatives []string, timeout time.Duration) (*rod.Element, error) {
	all := make([]string, 0, 1+len(alternatives))
	all = append(all, primary)
	all = append(all, alternatives...)
	deadline := time.Now().Add(timeout)

	for i, selector := range all {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		perSel := remaining / time.Duration(len(all)-i)
		if perSel < 50*time.Millisecond {
			perSel = min(50*time.Millisecond, remaining)
		}
		tp := page.Timeout(perSel)
		el, err := tp.Element(selector)
		if err == nil {
			return el.CancelTimeout(), nil
		}
		tp.CancelTimeout()
	}

	return nil, fmt.Errorf("no element found for primary %q or %d alternatives within %v", primary, len(alternatives), timeout)
}

// --------------------------------------------------------------------------
// Race / outcome waiting
// --------------------------------------------------------------------------

// WaitForOutcome waits for one of several possible page outcomes. Each entry
// in outcomes maps a human-readable label (e.g. "success", "error") to a CSS
// selector. The function races all selectors and returns the label, the
// matched element, and nil error for the first selector that appears.
// If no outcome is observed within timeout, an error is returned.
func WaitForOutcome(page *rod.Page, outcomes map[string]string, timeout time.Duration) (string, *rod.Element, error) {
	if len(outcomes) == 0 {
		return "", nil, fmt.Errorf("no outcomes provided")
	}

	timedPage := page.Timeout(timeout)
	race := timedPage.Race()

	// Build an ordered list so we can map the result back to a label.
	type entry struct {
		label    string
		selector string
	}
	ordered := make([]entry, 0, len(outcomes))
	winLabel := ""

	for label, selector := range outcomes {
		lbl := label
		ordered = append(ordered, entry{label: label, selector: selector})
		race = race.Element(selector).Handle(func(_ *rod.Element) error {
			winLabel = lbl
			return nil
		})
	}

	el, err := race.Do()
	if err != nil {
		timedPage.CancelTimeout()
		return "", nil, fmt.Errorf("none of %d outcomes appeared within %v: %w", len(outcomes), timeout, err)
	}
	cleanEl := el.CancelTimeout()
	if winLabel != "" {
		return winLabel, cleanEl, nil
	}

	// Fallback: determine which selector won by checking Matches on the returned element.
	for _, e := range ordered {
		matched, mErr := cleanEl.Matches(e.selector)
		if mErr == nil && matched {
			return e.label, cleanEl, nil
		}
	}

	// Fallback: should not happen, but return the element with unknown label.
	return "unknown", cleanEl, nil
}
