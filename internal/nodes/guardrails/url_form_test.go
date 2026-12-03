package guardrails

import (
	"net/url"
	"testing"
)

// A URL allow list admits the hosts it names, not what Unicode lowercasing
// makes them of.
func TestURLAllowListDoesNotFoldUnicode(t *testing.T) {
	r := urlRules{allowed: []string{"Sink.test", "https://link.test/a"}, allowSubdomains: true}
	for host, ok := range map[string]bool{"sink.test": true, "SINK.test": true, "a.sink.test": true,
		"sin\u212a.test": false, "s\u0130nk.test": false, "l\u0130nk.test": false} {
		if got := r.hostAllowed(&url.URL{Scheme: "https", Host: host, Path: "/a"}); got != ok {
			t.Errorf("%+q: %v, want %v", host, got, ok)
		}
	}
}
