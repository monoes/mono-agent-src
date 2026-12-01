package credhttp

import "strings"

// A credential goes to a host as the transport dials it, so hosts are compared
// byte for byte, ASCII case aside. Unicode case folding makes one name out of
// two that DNS keeps apart: strings.ToLower turns U+0130 into "i" and U+212A
// into "k", strings.EqualFold takes U+017F for "s".

// LowerHost is host (with a port or not) with its ASCII letters lowercased and
// every other byte as it is. An IPv6 zone keeps its case.
func LowerHost(host string) string {
	zoneFrom, zoneTo := len(host), len(host)
	if i := strings.IndexByte(host, '%'); i >= 0 && strings.Count(host[:i], ":") >= 2 {
		zoneFrom = i
		if j := strings.IndexByte(host[i:], ']'); j >= 0 {
			zoneTo = i + j
		}
	}
	b := []byte(host)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' && (i < zoneFrom || i >= zoneTo) {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// SameHost reports whether a and b write the same host.
func SameHost(a, b string) bool { return LowerHost(a) == LowerHost(b) }
