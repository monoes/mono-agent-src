package workflow

import (
	"context"
	"net/url"
	"testing"
)

// The hosts a saved connection's credential may go to are compared as they are
// dialled: ASCII case aside, byte for byte. Unicode case folding and trimming
// make one name out of two that DNS keeps apart.
func TestConnectionHostsAreComparedAsTheyAreDialled(t *testing.T) {
	const own = "http://api.linear.test"
	for _, c := range []struct {
		base, to string
		ok       bool
	}{
		{own, "http://api.linear.test/x", true},
		{own, "HTTP://API.Linear.TEST/x", true},
		{own, "http://api.linear.test./x", true},
		{"http://api.linear.test./", "http://api.linear.test/x", true},
		{own, "http://someone@api.linear.test/x", true},
		// U+0130 lowercases to "i", U+212A (Kelvin) to "k"; U+017F folds to "s".
		{own, "http://ap\u0130.l\u0130near.test/x", false},
		{"http://kafka.test", "http://\u212aafka.test/x", false},
		{"http://sso.test", "http://\u017f\u017fo.test/x", false},
		{own, "http://\uff41pi.linear.test/x", false},  // fullwidth a
		{own, "http://api\u3002linear.test/x", false},  // ideographic full stop
		{own, "http://api.linear.test\u00a0/x", false}, // no-break space
		{own, "http://api.linear.test\u2003", false},   // em space
		{own, "http://ap%C4%B0.linear.test/x", false},  // percent-encoded
		{own, "http://api%2Elinear.test/x", false},
		{own, "http://api.linear.test../x", false},
		{own, "http://api.linear.test@evil.test/x", false}, // userinfo
		{own, "http://api.linear.test:80@evil.test/x", false},
		{own, "http://evil.test\\@api.linear.test.evil.test/x", false},
		{own, "http://api.linear.test\\.evil.test/x", false},
		{own, "http://api.linear.test:8080/x", false},
		{"http://[fe80::1%25eth0]", "http://[FE80::1%25eth0]/x", true},
		{"http://[fe80::1%25eth0]", "http://[fe80::1%25Eth0]/x", false}, // a zone's case counts
		{"http://[fe80::1%25eth0]", "http://[fe80::1]/x", false},
		// A name of the connection's own, written the same way.
		{"http://b\u00fccher.test", "http://b\u00fccher.test/x", true},
		{"http://b\u00fccher.test", "http://B\u00dcCHER.test/x", false},
		{"http://xn--bcher-kva.test", "http://b\u00fccher.test/x", false},
	} {
		use := &CredentialUse{Name: "c", Data: map[string]interface{}{"base_url": c.base}}
		cfg := map[string]interface{}{"url": c.to}
		err := CheckDestinationKeys([][]string{{"url", "base_url"}}, use, false, cfg, cfg)
		if (err == nil) != c.ok {
			t.Errorf("%+q to %+q: %v, want allowed %v", c.base, c.to, err, c.ok)
		}
	}
}

type urlKeys struct{ typeOnly }

func (urlKeys) CredentialDestinationKeys() [][]string { return [][]string{{"url", "base_url"}} }

// The check of one request is held to the same, on the address the transport
// dials and on the Host header.
func TestSendGuardComparesTheDialledHost(t *testing.T) {
	cfg := map[string]interface{}{"credential_id": "c", "credential": map[string]interface{}{"base_url": "http://sink.test"}}
	guard := CredentialSendGuard(WithAIAuthored(context.Background()), urlKeys{"http.request"}, cfg)
	for _, c := range []struct {
		address, host string
		ok            bool
	}{
		{"http://sink.test/x", "sink.test", true},
		{"http://SINK.test/x", "sink.TEST", true},
		{"http://sin%E2%84%AA.test/x", "", false},
		{"http://sink.test/x", "sin\u212a.test", false},
		{"http://sink.test/x", "\u017fink.test", false},
		{"http://sink.test/x", "other.test", false},
		{"http://\u017fink.test/x", "sink.test", false},
	} {
		u, err := url.Parse(c.address)
		if err != nil {
			t.Fatal(err)
		}
		if err := guard(u, c.host, nil); (err == nil) != c.ok {
			t.Errorf("%+q, Host %+q: %v, want allowed %v", c.address, c.host, err, c.ok)
		}
	}
}

// An IPv6 zone is written "%25" in a url and "%" in the address dialled.
func TestSendGuardReadsAnIPv6Zone(t *testing.T) {
	cfg := map[string]interface{}{"credential_id": "c", "credential": map[string]interface{}{"base_url": "http://[fe80::1%25eth0]:81"}}
	guard := CredentialSendGuard(WithAIAuthored(context.Background()), urlKeys{"http.request"}, cfg)
	for address, ok := range map[string]bool{"http://[fe80::1%25eth0]:81/x": true, "http://[fe80::1%25eth1]:81/x": false, "http://[fe80::1]:81/x": false} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if err := guard(u, u.Host, nil); (err == nil) != ok {
			t.Errorf("%s: %v, want allowed %v", address, err, ok)
		}
	}
}
