package account

import "testing"

// A token goes to the base URL's host as it is dialled, not to a name Unicode
// case folding takes for it.
func TestPinToBaseDoesNotFoldUnicode(t *testing.T) {
	const base = "https://sink.test"
	if got := pinToBase(base, "https://SINK.test/t", "/f"); got != "https://SINK.test/t" {
		t.Errorf("ASCII case: %q", got)
	}
	look := "https://sin" + string(rune(0x212a)) + ".test/t"
	if got := pinToBase(base, look, "/f"); got != base+"/t" {
		t.Errorf("a look-alike host was kept: %+q", got)
	}
}
