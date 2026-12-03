package action

import "testing"

// A package's allowed domains are matched without Unicode folding.
func TestAllowedDomainsDoNotFoldUnicode(t *testing.T) {
	for host, ok := range map[string]bool{"WWW.Sink.test": true, "www.sin\u212a.test": false, "l\u0130nk.test": false} {
		name, port := splitHostPort(host)
		if got := hostMatches(name, port, []string{"*.sink.test", "link.test"}); got != ok {
			t.Errorf("%+q: %v, want %v", host, got, ok)
		}
	}
}
