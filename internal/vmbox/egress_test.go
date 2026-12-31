package vmbox

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestOnlyPublicAddresses(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.64.1", "169.254.169.254", "100.64.0.1",
		"0.0.0.0", "224.0.0.1", "255.255.255.255", "198.18.0.1", "192.0.2.1", "::1", "::", "fe80::1", "fd00:ec2::254",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::", "2001:db8::1", "ff02::1", "::127.0.0.1"} {
		if Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"} {
		if !Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

func TestAllowList(t *testing.T) {
	a, err := ParseAllow([]string{"Example.com", "*.pkg.dev"})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{"example.com": true, "EXAMPLE.com.": true, "a.example.com": false,
		"x.pkg.dev": true, "pkg.dev": false, "evilpkg.dev": false, "example.com.evil.io": false, "1.1.1.1": false, "": false} {
		if a.Match(host) != want {
			t.Errorf("%q: want %t", host, want)
		}
	}
	for _, bad := range []string{"1.1.1.1", "com", "*.com", "*", "http://a.com", "a.com:80", "a.com/x", "::1", "a..com", "127.1"} {
		if _, err := ParseAllow([]string{bad}); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

// testProxy serves a proxy whose DNS and dialing are scripted: every allowed
// dial lands on backend.
func testProxy(t *testing.T, resolved map[string]string, backend string) (addr string, dialed *[]string) {
	t.Helper()
	allow, err := ParseAllow([]string{"ok.example", "rebind.example", "mixed.example"})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	p := &Proxy{Allow: allow, Clients: netip.MustParsePrefix("127.0.0.0/8"),
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, s := range strings.Split(resolved[host], ",") {
				a, err := netip.ParseAddr(s)
				if err != nil {
					return nil, err
				}
				out = append(out, a)
			}
			return out, nil
		},
		Dial: func(ctx context.Context, _, address string) (net.Conn, error) {
			seen = append(seen, address)
			return (&net.Dialer{}).DialContext(ctx, "tcp", backend)
		},
	}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), &seen
}

func send(t *testing.T, proxy, request string) (*http.Response, *bufio.Reader, net.Conn) {
	t.Helper()
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	fmt.Fprint(c, request)
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res, r, c
}

func TestProxyForwardsAndRefuses(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy header leaked")
		}
		_, _ = io.WriteString(w, "host="+r.Host)
	}))
	defer backend.Close()
	resolved := map[string]string{"ok.example": "93.184.216.34", "rebind.example": "169.254.169.254",
		"mixed.example": "93.184.216.34,10.0.0.1"}
	proxy, dialed := testProxy(t, resolved, backend.Listener.Addr().String())
	get := func(url, host string) (int, string) {
		res, _, _ := send(t, proxy, "GET "+url+" HTTP/1.1\r\nHost: "+host+"\r\nProxy-Authorization: x\r\n\r\n")
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get("http://ok.example/x", "ok.example"); code != 200 || body != "host=ok.example" {
		t.Fatal(code, body)
	}
	if len(*dialed) != 1 || (*dialed)[0] != "93.184.216.34:80" {
		t.Fatalf("must dial the address it checked: %v", *dialed)
	}
	for _, url := range []string{"http://other.example/", "http://rebind.example/", "http://mixed.example/",
		"http://ok.example:22/", "http://93.184.216.34/", "http://127.0.0.1/", "/relative"} {
		if code, _ := get(url, "ok.example"); code != http.StatusForbidden {
			t.Errorf("%s: %d", url, code)
		}
	}
	for _, target := range []string{"other.example:443", "rebind.example:443", "ok.example:22", "ok.example:80"} {
		res, _, _ := send(t, proxy, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("CONNECT %s: %d", target, res.StatusCode)
		}
	}
	if len(*dialed) != 1 {
		t.Fatalf("a refused request was dialed: %v", *dialed)
	}
	res, r, c := send(t, proxy, "CONNECT ok.example:443 HTTP/1.1\r\nHost: ok.example:443\r\n\r\n")
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	fmt.Fprint(c, "GET / HTTP/1.1\r\nHost: tunneled\r\n\r\n")
	inner, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(inner.Body); string(b) != "host=tunneled" {
		t.Fatal(string(b))
	}
}

func TestProxyRefusesStrangers(t *testing.T) {
	p := &Proxy{Clients: netip.MustParsePrefix("192.168.65.0/24")}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://ok.example/", nil)
	r.RemoteAddr = "192.168.1.9:4000"
	p.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}
