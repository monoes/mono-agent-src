package apipkg

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/credhttp"
)

// Where a package request's credential may go: the hosts the package or
// the connection names (authHost), and on a redirect, to the same host
// only (credhttp.CheckRedirect).

// credHostKey matches a connection field that names its server.
var credHostKey = regexp.MustCompile(`(?i)(^|_)(url|host|hostname|domain|endpoint|server)$`)

// urlHost is the host of a URL, or of a bare host[:port] ("" for none).
func urlHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return credhttp.LowerHost(u.Hostname())
}

// literalHost finds the hosts written in a URL template, not rendered into
// it ("https://upload.box.com/…", "…then:'https://sync.api.bannerbear.com/…'").
var literalHost = regexp.MustCompile(`https?://([A-Za-z0-9.-]+)(?:[:/'"?#]|$)`)

// authHost reports whether host is one the package or the connection
// names, so the connection's secret may go to it: the host of the base URL
// as the package and connection render it (base, "" when a param or a
// response moved it), or one of its subdomains; a host the connection's
// own URL or host fields name, or one of its subdomains; a host written
// literally in the package's or the op's base URL or the op's path; or one
// of the package's auth_hosts ("*.example.com" for its subdomains).
func (r *opRun) authHost(host, base string) bool {
	host = credhttp.LowerHost(strings.TrimSuffix(host, "."))
	if host == "" {
		return false
	}
	within := func(named string) bool {
		named = credhttp.LowerHost(strings.TrimSuffix(named, "."))
		return named != "" && (host == named || subdomainOf(host, named))
	}
	if within(urlHost(base)) {
		return true
	}
	for k, v := range r.scope.Cred {
		if s, ok := v.(string); ok && credHostKey.MatchString(k) && within(urlHost(s)) {
			return true
		}
	}
	for _, t := range []string{r.pkg.BaseURL, r.op.BaseURL, r.op.Path} {
		for _, m := range literalHost.FindAllStringSubmatch(t, -1) {
			if credhttp.SameHost(strings.TrimSuffix(m[1], "."), host) {
				return true
			}
		}
	}
	for _, h := range r.pkg.AuthHosts {
		h = credhttp.LowerHost(strings.TrimSpace(h))
		if sub, ok := strings.CutPrefix(h, "*."); ok {
			if subdomainOf(host, sub) {
				return true
			}
		} else if host == h {
			return true
		}
	}
	return false
}

// subdomainOf reports whether host is a subdomain of domain. Only a name in
// ASCII is: how IDNA maps another one is not read from its spelling.
func subdomainOf(host, domain string) bool {
	for i := 0; i < len(host); i++ {
		if host[i] >= utf8.RuneSelf {
			return false
		}
	}
	return strings.HasSuffix(host, "."+domain)
}

// credentialHeaders names the headers the credential set: those injectAuth
// added or changed (before is the request's headers just before it), and
// the package's and op's headers rendered from the connection
// ("X-Account: {{ cred.account }}").
func credentialHeaders(before, after http.Header, templates ...map[string]string) []string {
	names := credhttp.SetBy(before, after)
	for _, hs := range templates {
		for k, tv := range hs {
			if strings.Contains(tv, "cred") {
				names = append(names, http.CanonicalHeaderKey(k))
			}
		}
	}
	return names
}

// checkedClient is httpClient with credhttp's redirect policy, for a
// request the credential goes on outside an op's: a token request, a
// metadata fetch. credhttp.Mark marks it.
func checkedClient() *http.Client {
	c := *httpClient
	c.CheckRedirect = credhttp.CheckRedirect
	return &c
}
