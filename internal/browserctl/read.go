package browserctl

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/monoes/mono-agent/internal/extension"
)

// Reading a page (`browser text|html|attr|count`): what a person looking at the
// tab could see, as data. The script runs in an isolated world and matches
// visible elements only; password and hidden values never leave the page,
// card-like and secret-looking fields are masked, code and non-allowlisted
// attributes are dropped, addresses lose what may be secret, and everything
// is bounded. What it returns is written by strangers: untrusted data.

//go:embed pagejs/mask.js
var maskJS string

//go:embed pagejs/read.js
var readBodyJS string

var readJS = "/*mono:read*/(() => {" + formLibJS + maskJS + readBodyJS + "})()"

// Read modes.
const (
	ReadText  = "text"
	ReadHTML  = "html"
	ReadAttr  = "attr"
	ReadCount = "count"
)

// Bounds of one read.
const (
	DefaultReadChars = 20000
	DefaultHTMLChars = 50000
	MaxReadChars     = 200000
	DefaultReadItems = 50
	MaxReadItems     = 200
)

// ReadRequest is one read. Selector "" is the page's body.
type ReadRequest struct {
	Mode     string `json:"mode"`
	Selector string `json:"selector"`
	// All reads every match (at most Limit), not only the first.
	All   bool `json:"all"`
	Limit int  `json:"limit"`
	// Max bounds the characters of everything returned.
	Max int `json:"max"`
	// Nodes bounds the elements an html read walks (0: read.js's own bound);
	// whole lifts Max's bound, for a read of the whole page (MaskedHTML).
	Nodes int `json:"nodes,omitempty"`
	whole bool
	// Name is the attribute ReadAttr reads.
	Name string `json:"name"`
}

// ReadResult is what a read found.
type ReadResult struct {
	URL   string
	Title string
	// Matches counts the visible elements the selector matches.
	Matches int
	// Items holds one entry per element read: its text or markup, or the
	// attribute's value (nil: the element has no such attribute).
	Items     []*string
	Truncated bool
}

// NoMatchError is a selector no visible element matches.
type NoMatchError struct {
	Selector string
	// Hidden: elements match, none of them visible.
	Hidden bool
}

func (e *NoMatchError) Error() string {
	if e.Hidden {
		return fmt.Sprintf("no element matched %s that is visible: it matches only hidden elements, which are not read", e.Selector)
	}
	return "no element matched " + e.Selector
}

// BadSelectorError is a selector the browser cannot parse, or one that can
// probe values that are not read.
type BadSelectorError struct{ Reason string }

func (e *BadSelectorError) Error() string { return "selector not taken: " + e.Reason }

// UnreadableAttrError is an attribute the read verbs do not hand out.
type UnreadableAttrError struct {
	Name     string
	Readable []string
}

func (e *UnreadableAttrError) Error() string {
	return fmt.Sprintf("the attribute %q is not handed out (it can carry what the page never shows): readable are %s", e.Name, strings.Join(e.Readable, ", "))
}

// readNode is one node of the tree read.js answers for html.
type readNode struct {
	Tag   string      `json:"t"`
	Attrs [][2]string `json:"a"`
	Kids  []*readNode `json:"c"`
	Text  *string     `json:"x"`
}

// Read runs one read on the session's tab.
func (s *Session) Read(req ReadRequest) (ReadResult, error) {
	var out ReadResult
	if req.Selector == "" {
		req.Selector = "body"
	}
	if req.Max <= 0 {
		req.Max = DefaultReadChars
		if req.Mode == ReadHTML {
			req.Max = DefaultHTMLChars
		}
	}
	if !req.whole {
		req.Max, req.Nodes = min(req.Max, MaxReadChars), 0
	}
	if req.Limit <= 0 {
		req.Limit = DefaultReadItems
	}
	req.Limit = min(req.Limit, MaxReadItems)
	req.Name = strings.ToLower(strings.TrimSpace(req.Name))
	var got struct {
		BadSelector string            `json:"badSelector"`
		NotReadable bool              `json:"notReadable"`
		Readable    []string          `json:"readable"`
		URL         string            `json:"url"`
		Title       string            `json:"title"`
		Matches     int               `json:"matches"`
		Hidden      bool              `json:"hidden"`
		Items       []json.RawMessage `json:"items"`
		Truncated   bool              `json:"truncated"`
	}
	if err := s.runPageJS(readJS, req, &got); err != nil {
		return out, err
	}
	switch {
	case got.BadSelector != "":
		return out, &BadSelectorError{Reason: clean(got.BadSelector, 300)}
	case got.NotReadable:
		return out, &UnreadableAttrError{Name: req.Name, Readable: got.Readable}
	case got.Matches == 0 && req.Mode != ReadCount:
		return out, &NoMatchError{Selector: req.Selector, Hidden: got.Hidden}
	}
	out = ReadResult{URL: got.URL, Title: clean(got.Title, 300), Matches: got.Matches, Items: []*string{}, Truncated: got.Truncated}
	left := req.Max
	for _, raw := range got.Items {
		var item *string
		switch req.Mode {
		case ReadHTML:
			var n readNode
			if err := json.Unmarshal(raw, &n); err != nil {
				return out, fmt.Errorf("reading the page: %w", err)
			}
			var b strings.Builder
			writeReadNode(&b, &n)
			v := b.String()
			item = &v
		default:
			if err := json.Unmarshal(raw, &item); err != nil {
				return out, fmt.Errorf("reading the page: %w", err)
			}
			if item != nil && req.Mode == ReadAttr && isURLAttr(req.Name) {
				v := readableURL(*item)
				item = &v
			}
		}
		if item != nil {
			v := clean(*item, -1)
			if r := []rune(v); len(r) > left {
				v, out.Truncated = string(r[:max(left, 0)]), true
			}
			left -= len([]rune(v))
			item = &v
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

var checkSelectorJS = "/*mono:selector*/(() => {" + formLibJS + maskJS + `
  const A = __MONO_ARGS__;
  const refused = refusal(A.selector);
  if (refused) return { badSelector: refused };
  const e = document.querySelector(A.selector);
  return { found: !!e && !insideSecret(e) };
})()`

// CheckSelector holds a selector given to a command the content script runs
// (select, scroll) to the read verbs' rules.
func (s *Session) CheckSelector(selector string) error {
	var got struct {
		BadSelector string `json:"badSelector"`
		Found       bool   `json:"found"`
	}
	if err := s.runPageJS(checkSelectorJS, map[string]any{"selector": selector}, &got); err != nil {
		return err
	}
	switch {
	case got.BadSelector != "":
		return &BadSelectorError{Reason: clean(got.BadSelector, 300)}
	case !got.Found:
		return &NoMatchError{Selector: selector}
	}
	return nil
}

// runPageJS evaluates js, with args for __MONO_ARGS__, in an isolated world of
// the tab and decodes what it returns.
func (s *Session) runPageJS(js string, args, out any) error {
	a, err := json.Marshal(args)
	if err != nil {
		return err
	}
	res, err := evalIsolated(s.Page(), strings.Replace(js, "__MONO_ARGS__", string(a), 1))
	if err != nil {
		return err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if string(raw) == "null" {
		return errors.New("reading the page: it did not answer (it may be navigating); try again")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("reading the page: %w", err)
	}
	return nil
}

// clean drops the control characters (but newline and tab) page text could
// drive a terminal with, and cuts to at most n runes (n < 0: no cut).
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); n >= 0 && len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func isURLAttr(name string) bool {
	return name == "href" || name == "src" || name == "action" || name == "formaction"
}

// readableURL is an address from a page as an agent may read it.
func readableURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	switch scheme := strings.ToLower(u.Scheme); scheme {
	case "http", "https":
		return extension.RedactURL(raw)
	case "mailto", "tel":
		return scheme + ":" + u.Opaque
	case "":
		return ""
	default:
		// data:, javascript:, blob: and the rest carry their content.
		return scheme + ":…"
	}
}

var (
	readTag  = regexp.MustCompile(`^[a-z][a-z0-9._-]*$`)
	voidHTML = map[string]bool{"area": true, "br": true, "col": true, "hr": true, "img": true, "input": true, "source": true, "track": true, "wbr": true}
)

func writeReadNode(b *strings.Builder, n *readNode) {
	if n == nil {
		return
	}
	if n.Text != nil {
		b.WriteString(html.EscapeString(*n.Text))
		return
	}
	tag := n.Tag
	if !readTag.MatchString(tag) {
		tag = "div"
	}
	b.WriteString("<" + tag)
	for _, a := range n.Attrs {
		v := a[1]
		if isURLAttr(a[0]) {
			v = readableURL(v)
		}
		fmt.Fprintf(b, ` %s="%s"`, a[0], html.EscapeString(v))
	}
	b.WriteString(">")
	if voidHTML[tag] {
		return
	}
	for _, k := range n.Kids {
		writeReadNode(b, k)
	}
	b.WriteString("</" + tag + ">")
}
