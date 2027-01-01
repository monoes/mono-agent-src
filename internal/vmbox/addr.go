package vmbox

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

var blockedNets = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
		"192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		// Parts of 2000::/3 that are not ordinary hosts or embed an IPv4 address.
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var globalV6 = netip.MustParsePrefix("2000::/3")

// Public reports whether a resolved address is an ordinary internet host: not
// loopback, private, link-local (cloud metadata), reserved or multicast.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" || (a.Is6() && !globalV6.Contains(a)) {
		return false
	}
	for _, p := range blockedNets {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// Allow is the list of domains the VM may reach.
type Allow []string

// ParseAllow accepts exact domain names and "*.name.tld" for subdomains.
func ParseAllow(domains []string) (Allow, error) {
	var out Allow
	for _, d := range domains {
		s := strings.ToLower(strings.TrimSpace(d))
		if !validDomain(strings.TrimPrefix(s, "*.")) {
			return nil, fmt.Errorf("%q is not a domain name (use example.com or *.example.com)", d)
		}
		out = append(out, s)
	}
	return out, nil
}

func validDomain(s string) bool {
	labels := strings.Split(s, ".")
	if len(s) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return false
		}
	}
	// A numeric last label is an address in disguise.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// Match reports whether host is listed.
func (a Allow) Match(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !validDomain(host) {
		return false
	}
	for _, d := range a {
		if suffix, wild := strings.CutPrefix(d, "*"); wild && strings.HasSuffix(host, suffix) || host == d {
			return true
		}
	}
	return false
}

var errBlocked = errors.New("blocked by the egress rules")
