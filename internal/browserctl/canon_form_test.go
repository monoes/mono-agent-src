package browserctl

import "testing"

// A site rule's host is the one the browser resolves: U+0130 is not "i".
func TestCanonHostDoesNotLowercaseUnicodeAhead(t *testing.T) {
	if got, _ := canonHost("g\u0130thub.test"); got == "github.test" {
		t.Errorf("g\\u0130thub.test reads as %q", got)
	}
	if got, ok := canonHost("GitHub.test"); !ok || got != "github.test" {
		t.Errorf("GitHub.test reads as %q %v", got, ok)
	}
}
