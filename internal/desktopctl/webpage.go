package desktopctl

import (
	"net/url"
	"regexp"
	"strings"
)

// Web page content in a browser is read and operated only on a site the
// browser permissions give full access to (Broker.Sites). The site is read
// from the browser's own address field in the same snapshot as the content;
// whenever that is not certain, the page stays closed.

// The names the address field of each browser has in the accessibility tree.
var addressRe = regexp.MustCompile(`(?i)^(address and search bar|address and search field|smart search field|search or enter (website )?(name|address)|search with .+ or enter address)$`)

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func addressField(t Target) bool {
	n := t.Node
	return n != nil && !t.under("webarea") && (n.Role == "textfield" || n.Role == "combobox") &&
		(addressRe.MatchString(n.Name) || addressRe.MatchString(n.Description))
}

// pageURL turns what an address field shows into a web URL. Browsers hide the
// scheme; a host must be plain ASCII with a dot, or localhost.
func pageURL(shown string) (string, bool) {
	s := strings.TrimSpace(shown)
	if s == "" || strings.ContainsAny(s, " \t\r\n@\\…") {
		return "", false
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && !hostRe.MatchString(host) {
		return "", false
	}
	return s, true
}

// readablePage is the set of page nodes of this snapshot the caller may read,
// and their site. Frames inside the page stay out: their origin is unknown.
func (b *Broker) readablePage(app App, tree *Node) (map[*Node]bool, string) {
	if b.Sites == nil || CategoryOf(app) != CategoryBrowser {
		return nil, ""
	}
	var pages []*Node
	var bars []*Node
	walk(tree, nil, func(t Target) {
		switch {
		case t.Node.Role == "webarea" && !t.under("webarea"):
			pages = append(pages, t.Node)
		case addressField(t):
			bars = append(bars, t.Node)
		}
	})
	// A focused field may show what is being typed, not the page.
	if len(pages) != 1 || len(bars) != 1 || bars[0].HasState("focused") {
		return nil, ""
	}
	site, ok := pageURL(bars[0].Value)
	if !ok || !(b.Sites(site) || (b.Unblocked != nil && b.everything() && b.Unblocked(site))) {
		return nil, ""
	}
	readable := map[*Node]bool{}
	var add func(*Node)
	add = func(n *Node) {
		readable[n] = true
		for _, c := range n.Children {
			if c.Role != "webarea" {
				add(c)
			}
		}
	}
	add(pages[0])
	u, _ := url.Parse(site)
	return readable, u.Host
}

// typesAddress reports an action that would edit a browser's address field and
// so go to any site, around the browser permissions.
func typesAddress(a Action, t Target, tree *Node) bool {
	switch a.Kind {
	case ActType, ActSetValue, ActSelect:
		return addressField(t)
	case ActPress:
		focused := false
		walk(tree, nil, func(t Target) { focused = focused || (addressField(t) && t.Node.HasState("focused")) })
		return focused
	}
	return false
}
