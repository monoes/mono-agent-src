package browserctl

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/jevpick"
)

// `browser observe` numbers what can be acted on in the tab's viewport
// (internal/jevpick's snapshot) and `--ref` names one of those elements to a
// later command. A ref stands for a CSS selector and a signature of the
// element: it is used only while the element at that selector is still the one
// observed, on the same page, and only until the tab is observed again. The
// action itself then runs as one on that selector, submit gate included.

//go:embed pagejs/ref.js
var refBodyJS string

//go:embed pagejs/observe.js
var observeBodyJS string

var observeJS = "/*mono:observe*/(() => {" + formLibJS + maskJS + refBodyJS + observeBodyJS +
	"return " + jevpick.ProjectScript("project") + ";})()"

var resolveRefJS = "/*mono:resolve*/(() => {" + formLibJS + maskJS + refBodyJS + `
  const A = __MONO_ARGS__;
  const found = document.querySelectorAll(A.selector);
  return { found: found.length === 1, same: found.length === 1 && signature(found[0]) === A.sig };
})()`

// DefaultObserveChars bounds the visible text an observation carries.
const DefaultObserveChars = 6000

// Element is one thing `browser observe` found to act on. Value, labels and
// the rest are page content.
type Element struct {
	Ref      string   `json:"ref"`
	Kind     string   `json:"kind"` // click, fill, select
	Role     string   `json:"role,omitempty"`
	Label    string   `json:"label"`
	Value    string   `json:"value,omitempty"`
	Options  []string `json:"options,omitempty"`
	Checked  string   `json:"checked,omitempty"`
	Selected string   `json:"selected,omitempty"`
	Expanded string   `json:"expanded,omitempty"`
	Href     string   `json:"href,omitempty"`
}

// Observation is what `browser observe` saw in the viewport.
type Observation struct {
	URL      string    `json:"url"`
	Title    string    `json:"title"`
	Elements []Element `json:"elements"`
	Text     string    `json:"text"`
	// TextTruncated: the text was cut at the read's bound.
	TextTruncated bool `json:"textTruncated"`
	Scroll        struct {
		Y      float64 `json:"y"`
		Height float64 `json:"height"`
	} `json:"scroll"`
	// Omitted counts the elements beyond the snapshot's cap.
	Omitted int `json:"omitted"`
}

// refTable is what a context remembers of its last observation of a tab.
type refTable struct {
	Observation string      `json:"observation"`
	Page        string      `json:"page"`
	Items       []storedRef `json:"items"`
}

type storedRef struct {
	Selector string `json:"s"`
	Sig      string `json:"g"`
}

// StaleRefError is a --ref that no longer stands for an element.
type StaleRefError struct{ Ref, Why string }

func (e *StaleRefError) Error() string {
	return fmt.Sprintf("ref %s cannot be used: %s. Run `browser observe` again and use a ref it prints", e.Ref, e.Why)
}

// Observe reads the viewport and remembers its elements for --ref; max bounds
// the text (0: DefaultObserveChars).
func (s *Session) Observe(max int) (Observation, error) {
	var out Observation
	if max <= 0 {
		max = DefaultObserveChars
	}
	var got struct {
		Observation
		Elements []struct {
			Element
			Selector string `json:"selector"`
			Sig      string `json:"sig"`
		} `json:"elements"`
	}
	if err := s.runPageJS(observeJS, map[string]any{"max": min(max, MaxReadChars)}, &got); err != nil {
		return out, err
	}
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		return out, err
	}
	table := refTable{Observation: hex.EncodeToString(b), Page: pagePath(got.URL), Items: []storedRef{}}
	out = got.Observation
	out.Title, out.Text = clean(out.Title, -1), clean(out.Text, -1)
	out.Elements = []Element{}
	for i, g := range got.Elements {
		e := g.Element
		e.Ref = fmt.Sprintf("r%s-%d", table.Observation, i+1)
		e.Role, e.Label, e.Value = clean(e.Role, 40), clean(e.Label, -1), clean(e.Value, -1)
		for j := range e.Options {
			e.Options[j] = clean(e.Options[j], -1)
		}
		if e.Href != "" {
			e.Href = readableURL(e.Href)
		}
		out.Elements = append(out.Elements, e)
		table.Items = append(table.Items, storedRef{Selector: g.Selector, Sig: g.Sig})
	}
	raw, err := json.Marshal(table)
	if err != nil {
		return out, err
	}
	if s.state.Refs == nil {
		s.state.Refs = map[string]string{}
	}
	s.state.Refs[tabKey(s.info.Instance, s.tabID)] = string(raw)
	return out, s.saveState()
}

// ResolveRef is the CSS selector ref stands for on the session's tab, once the
// element there is still the one observed.
func (s *Session) ResolveRef(ref string) (string, error) {
	stale := func(why string) (string, error) { return "", &StaleRefError{Ref: ref, Why: why} }
	obs, num, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(ref), "r"), "-")
	n, err := strconv.Atoi(num)
	if !ok || err != nil || n < 1 {
		return stale("it is not a ref")
	}
	var table refTable
	if json.Unmarshal([]byte(s.state.Refs[tabKey(s.info.Instance, s.tabID)]), &table) != nil {
		return stale("this tab has not been observed")
	}
	if obs != table.Observation {
		return stale("the tab was observed again since")
	}
	if n > len(table.Items) {
		return stale("that observation has no such element")
	}
	if pagePath(s.url) != table.Page {
		return stale("the tab is on another page now")
	}
	it := table.Items[n-1]
	var got struct{ Found, Same bool }
	if err := s.runPageJS(resolveRefJS, map[string]any{"selector": it.Selector, "sig": it.Sig}, &got); err != nil {
		return "", err
	}
	if !got.Found || !got.Same {
		return stale("the page changed and that element is gone or is another one")
	}
	return it.Selector, nil
}
