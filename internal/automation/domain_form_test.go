package automation

import "testing"

// A package's domain is a host as written: a non-ASCII letter that lowercases
// to an ASCII one is not that letter.
func TestDomainPatternDoesNotFoldUnicode(t *testing.T) {
	if err := checkDomainPattern("*.Example.com"); err != nil {
		t.Errorf("ASCII case: %v", err)
	}
	for _, d := range []string{"l\u0130nk.example.com", "\u212aey.example.com"} {
		if err := checkDomainPattern(d); err == nil {
			t.Errorf("%+q passed", d)
		}
	}
}
