package chromecookies

import "testing"

// A cookie domain is inside the asked ones as it is written, not as Unicode
// lowercasing reads it.
func TestInDomainsDoesNotFoldUnicode(t *testing.T) {
	for domain, ok := range map[string]bool{".Sink.test": true, "a.sink.test": true, "sin\u212a.test": false, "l\u0130nk.test": false, ".a.s\u0130nk.test": false} {
		if got := InDomains(domain, []string{"sink.test", "*.link.test"}); got != ok {
			t.Errorf("%+q: %v, want %v", domain, got, ok)
		}
	}
}
