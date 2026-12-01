package secrets

import "testing"

// A secret grant's hosts are matched without Unicode folding.
func TestGrantHostsDoNotFoldUnicode(t *testing.T) {
	g := &AccessGrant{Hosts: []string{"api.sink.test"}}
	for raw, ok := range map[string]bool{
		"https://API.Sink.test/x": true, "api.sink.test.": true,
		"https://ap\u0130.sink.test/x": false, "https://api.sin\u212a.test/x": false,
		"https://ap%C4%B0.sink.test/x": false, "api.sink.test\u00a0": false,
	} {
		if got := g.allowsHost(raw); got != ok {
			t.Errorf("%+q: %v, want %v", raw, got, ok)
		}
	}
}
