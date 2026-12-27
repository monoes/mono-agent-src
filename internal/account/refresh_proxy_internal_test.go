package account

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

func TestNewHTTPClientHonorsProxyFromEnvironment(t *testing.T) {
	check := func(name string, hc *http.Client) {
		t.Helper()
		tr, ok := hc.Transport.(*http.Transport)
		if !ok || tr == nil {
			t.Fatalf("%s: expected *http.Transport, got %T", name, hc.Transport)
		}
		if tr.Proxy == nil {
			t.Fatalf("%s: Transport.Proxy is nil; HTTPS_PROXY will be ignored", name)
		}
		gotPtr := reflect.ValueOf(tr.Proxy).Pointer()
		wantPtr := reflect.ValueOf(http.ProxyFromEnvironment).Pointer()
		if gotPtr != wantPtr {
			t.Fatalf("%s: Transport.Proxy is not http.ProxyFromEnvironment", name)
		}
		if tr.TLSHandshakeTimeout < 10*time.Second {
			t.Fatalf("%s: TLSHandshakeTimeout = %v, want >= 10s", name, tr.TLSHandshakeTimeout)
		}
	}

	check("newHTTPClient", newHTTPClient(30*time.Second))
	check("NewClient", NewClient("https://monoes.example", nil).HTTP)
	r := NewRefresher("https://monoes.example").(*refresher)
	check("NewRefresher", r.hc)
}
