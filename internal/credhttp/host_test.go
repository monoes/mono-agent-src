package credhttp

import (
	"net/url"
	"testing"
)

// A redirect or a next page "stays on the host" only when it names the same
// host byte for byte, ASCII case aside.
func TestLeavesComparesHostsWithoutUnicodeFolding(t *testing.T) {
	for _, c := range []struct {
		from, to string
		leaves   bool
	}{
		{"api.test", "API.Test", false},
		{"sink.test", "sin\u212a.test", true},
		{"sink.test", "\u017fink.test", true},
		{"api.test", "ap\u0130.test", true},
		{"api.test", "api.test.", true},
		{"api.test", "api.test:443", true},
		{"[fe80::1%eth0]", "[FE80::1%eth0]", false},
		{"[fe80::1%eth0]", "[fe80::1%Eth0]", true},
	} {
		from, to := &url.URL{Scheme: "https", Host: c.from}, &url.URL{Scheme: "https", Host: c.to}
		if got := Leaves(from, to); got != c.leaves {
			t.Errorf("%+q to %+q: leaves %v, want %v", c.from, c.to, got, c.leaves)
		}
	}
}
