package apipkg

import "testing"

// An app package's credential goes to a host the package or the connection
// names as it is dialled, not to one Unicode folding makes of it.
func TestAuthHostDoesNotFoldUnicode(t *testing.T) {
	r := &opRun{pkg: &Package{BaseURL: "https://upload.sink.test", AuthHosts: []string{"files.sink.test", "*.cdn.sink.test"}}, op: &Operation{}}
	r.scope.Cred = map[string]any{"server_url": "https://sso.sink.test"}
	for host, ok := range map[string]bool{
		"sso.sink.test": true, "SSO.Sink.test": true, "a.sso.sink.test": true, "upload.sink.test": true,
		"files.sink.test": true, "a.cdn.sink.test": true,
		"\u017f\u017fo.sink.test": false, "sso.sin\u212a.test": false, "f\u0130les.sink.test": false,
		"upload.\u017fink.test": false, "a.cdn.\u017fink.test": false, "\u017f.sso.sink.test": false,
	} {
		if got := r.authHost(host, ""); got != ok {
			t.Errorf("%+q: %v, want %v", host, got, ok)
		}
	}
}
