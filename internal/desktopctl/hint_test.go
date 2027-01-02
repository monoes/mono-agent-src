package desktopctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOnlyTechnicalErrorsAreHinted(t *testing.T) {
	old := helperInstalled
	helperInstalled = func() bool { return true }
	defer func() { helperInstalled = old }()
	for _, msg := range []string{"site_blocked", "awaiting_approval: hil_id x", "browser_off", "the approval wait timed out"} {
		e := errors.New(msg)
		if WithHint(e) != e {
			t.Errorf("%q was hinted", msg)
		}
	}
	e := fmt.Errorf("a11y: %w", context.DeadlineExceeded)
	if got := WithHint(e); got == e || !errors.Is(got, context.DeadlineExceeded) {
		t.Fatal(got)
	}
	if got := WithHint(e); !strings.Contains(got.Error(), Ladder) {
		t.Fatal("the hint does not say the ladder:", got)
	}
}
