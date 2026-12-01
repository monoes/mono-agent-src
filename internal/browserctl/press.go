package browserctl

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/monoes/mono-agent/internal/extension"
)

// `browser press`: real key events (CDP), so the browser's own default actions
// follow — Enter submits, Tab moves the focus, arrows move the cursor.
//
// An agent on a page whose submits are gated presses nothing a page could send
// on without a person's approval:
//
//   - Every Enter, with any modifier, waits for approval as a Human-in-Loop
//     item: on a submit-like control or a field that would submit its form as a
//     click on the submit button does (Via ViaPress), anywhere else as the
//     Enter itself (Via ViaEnter, holdact.go). With nothing to show for it, it
//     is refused.
//   - Space on a submit-like control is held the same way.
//   - Tab and Escape, and the arrow, Home, End and Page keys where they only
//     move a cursor or scroll, with no modifier, are real keys: they send
//     nothing.
//   - Everything else is the page-script key event it has always been: the key
//     as typed, with no modifier flags, which a page cannot take for a person's
//     and which the browser itself does nothing with.
//
// An agent's clipboard shortcuts are never real keys anywhere: a real paste
// would put the user's clipboard on a page the agent can read.

// ViaPress marks a submit held at a key press (SubmitItem.Via).
const ViaPress = "press"

//go:embed pagejs/focus.js
var focusBodyJS string

var focusJS = "/*mono:focus*/(() => {" + formLibJS + focusBodyJS + "})()"

// Modifier bits, as Input.dispatchKeyEvent takes them.
const (
	modAlt     = 1
	modControl = 2
	modMeta    = 4
	modShift   = 8
)

// KeyPress is one key with its modifiers, ready to dispatch.
type KeyPress struct {
	// Raw is the key as it was typed, which a page-script event carries.
	Raw       string
	Key       string
	Code      string
	VK        int
	Modifiers int
	// Text is what the key types; "" for a key that types nothing.
	Text string
}

var namedKeys = []struct {
	key, code string
	vk        int
	text      string
}{
	{"Enter", "Enter", 13, "\r"}, {"Tab", "Tab", 9, ""}, {"Escape", "Escape", 27, ""}, {"Backspace", "Backspace", 8, ""},
	{"Delete", "Delete", 46, ""}, {"Insert", "Insert", 45, ""}, {"ArrowUp", "ArrowUp", 38, ""}, {"ArrowDown", "ArrowDown", 40, ""},
	{"ArrowLeft", "ArrowLeft", 37, ""}, {"ArrowRight", "ArrowRight", 39, ""}, {"Home", "Home", 36, ""}, {"End", "End", 35, ""},
	{"PageUp", "PageUp", 33, ""}, {"PageDown", "PageDown", 34, ""}, {" ", "Space", 32, " "},
}

var keyAliases = map[string]string{"esc": "Escape", "return": "Enter", "space": " ", "spacebar": " ", "del": "Delete",
	"up": "ArrowUp", "down": "ArrowDown", "left": "ArrowLeft", "right": "ArrowRight"}

var modifierNames = map[string]int{"alt": modAlt, "option": modAlt, "control": modControl, "ctrl": modControl,
	"meta": modMeta, "cmd": modMeta, "command": modMeta, "shift": modShift}

// ParseKey reads a key as `browser press` takes it: a named key (Enter, Tab,
// Escape, ArrowDown, F5, …) or one character, after any of Control+, Shift+,
// Alt+ and Meta+.
func ParseKey(s string) (KeyPress, error) {
	k := KeyPress{Raw: s}
	name := s
	for {
		i := strings.Index(name, "+")
		if i <= 0 || i == len(name)-1 {
			break
		}
		m, ok := modifierNames[strings.ToLower(name[:i])]
		if !ok {
			break
		}
		k.Modifiers |= m
		name = name[i+1:]
	}
	if r := []rune(name); len(r) == 1 && unicode.IsPrint(r[0]) && r[0] != ' ' {
		c := r[0]
		if k.Modifiers&modShift != 0 {
			c = unicode.ToUpper(c)
		}
		k.Key, k.Text = string(c), string(c)
		switch u := unicode.ToUpper(c); {
		case u >= 'A' && u <= 'Z':
			k.Code, k.VK = "Key"+string(u), int(u)
		case u >= '0' && u <= '9':
			k.Code, k.VK = "Digit"+string(u), int(u)
		}
	} else {
		if a, ok := keyAliases[strings.ToLower(name)]; ok {
			name = a
		}
		for _, n := range namedKeys {
			if strings.EqualFold(n.key, name) {
				k.Key, k.Code, k.VK, k.Text = n.key, n.code, n.vk, n.text
			}
		}
		var f int
		if _, err := fmt.Sscanf(strings.ToUpper(name), "F%d", &f); k.Key == "" && err == nil && f >= 1 && f <= 12 &&
			strings.EqualFold(name, fmt.Sprintf("F%d", f)) {
			k.Key = fmt.Sprintf("F%d", f)
			k.Code, k.VK = k.Key, 111+f
		}
	}
	if k.Key == "" {
		return k, fmt.Errorf("unknown key %q: use Enter, Tab, Escape, Space, Backspace, Delete, Insert, Home, End, PageUp, PageDown, ArrowUp/Down/Left/Right, F1-F12 or one character, after any of Control+, Shift+, Alt+, Meta+", s)
	}
	// A key held with Ctrl, Alt or Meta types nothing.
	if k.Modifiers&(modAlt|modControl|modMeta) != 0 {
		k.Text = ""
	}
	return k, nil
}

// selectsAll reports Ctrl+A or Meta+A.
func (k KeyPress) selectsAll() bool {
	return k.Modifiers&(modControl|modMeta) != 0 && k.Modifiers&modAlt == 0 && strings.EqualFold(k.Key, "a")
}

// clipboard reports a shortcut that reads or writes the clipboard.
func (k KeyPress) clipboard() bool {
	if k.Modifiers&(modControl|modMeta) != 0 {
		switch strings.ToLower(k.Key) {
		case "c", "v", "x", "insert":
			return true
		}
	}
	return k.Modifiers&modShift != 0 && (k.Key == "Insert" || k.Key == "Delete")
}

// focusInfo is what focusJS answers.
type focusInfo struct {
	Kind     string      `json:"kind"`   // none, field, multiline, choice, control, frame, other
	Arrows   bool        `json:"arrows"` // arrow keys only move a cursor or scroll here
	OnTarget bool        `json:"onTarget"`
	Path     string      `json:"path"`
	Implicit bool        `json:"implicit"`
	Form     FormSummary `json:"form"`
}

func (s *Session) focused(selector string) (focusInfo, error) {
	var f focusInfo
	res, err := evalIsolated(s.Page(), pageScript(focusJS, "", selector, ""))
	if err != nil {
		return f, err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, &f); err != nil || f.Kind == "" {
		return f, fmt.Errorf("checking what has the focus: the page answered %s", raw)
	}
	return f, nil
}

// Press presses k in the focused element, focusing selector first when given.
// real reports whether the browser got the key as a person's (false: a
// page-script event, see above). A press that would submit on a gated page
// returns an *AwaitingApproval and presses nothing.
func (s *Session) Press(ctx context.Context, db *sql.DB, selector string, k KeyPress) (real bool, err error) {
	if selector != "" {
		if _, err := s.Send(extension.CmdFocus, map[string]interface{}{"selector": selector}, DefaultTimeout); err != nil {
			return false, err
		}
	}
	synthetic := func() (bool, error) {
		// The key as typed and nothing derived from it: no modifier flags, no
		// other spelling a page might act on.
		params := map[string]interface{}{"key": k.Raw}
		if selector != "" {
			params["selector"] = selector
		}
		_, err := s.Send(extension.CmdKeyboardPress, params, DefaultTimeout)
		return false, err
	}
	if s.policy.Agent && k.clipboard() {
		return synthetic()
	}
	gated := s.Gated()
	if !gated && selector == "" {
		return true, s.dispatchKey(k)
	}
	f, err := s.focused(selector)
	if err != nil {
		return false, err
	}
	if !gated {
		// A real key goes to whatever has the focus: an element that cannot
		// take it gets the page-script event aimed at it.
		if !f.OnTarget {
			return synthetic()
		}
		return true, s.dispatchKey(k)
	}
	hold := func(form FormSummary) (bool, error) {
		a, err := s.Hold(ctx, db, s.url, form, ViaPress, 0, 0)
		if err != nil {
			return false, err
		}
		return false, a
	}
	// controlHeld holds a key on a control a click on which would be held.
	controlHeld := func() (bool, error) {
		if !f.OnTarget || f.Kind != "control" {
			return false, nil
		}
		t, err := s.ProbeSubmit(f.Path)
		if err != nil {
			return false, err
		}
		if !t.Found || !t.Submit {
			return false, nil
		}
		_, err = hold(t.Form)
		return true, err
	}
	switch k.Key {
	case "Enter":
		if f.OnTarget && f.Implicit {
			return hold(f.Form)
		}
		if held, err := controlHeld(); held || err != nil {
			return false, err
		}
		// The key goes to the element aimed at, else to the one with the focus.
		target := selector
		if target == "" && f.Kind != "none" && f.Kind != "frame" {
			target = f.Path
		}
		return false, s.holdEnter(ctx, db, target, k.Raw)
	case " ":
		if held, err := controlHeld(); held || err != nil {
			return false, err
		}
	case "Tab", "Escape":
		if k.Modifiers == 0 && f.OnTarget && f.Kind != "frame" {
			return true, s.dispatchKey(k)
		}
	case "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", "PageUp", "PageDown":
		if k.Modifiers == 0 && f.OnTarget && f.Arrows {
			return true, s.dispatchKey(k)
		}
	}
	return synthetic()
}

// dispatchKey presses and releases k as the browser's own input.
func (s *Session) dispatchKey(k KeyPress) error {
	p := s.Page()
	ev := map[string]interface{}{"key": k.Key, "code": k.Code, "modifiers": k.Modifiers,
		"windowsVirtualKeyCode": k.VK, "nativeVirtualKeyCode": k.VK}
	down := map[string]interface{}{"type": "rawKeyDown"}
	for key, v := range ev {
		down[key] = v
	}
	if k.Text != "" {
		down["type"], down["text"], down["unmodifiedText"] = "keyDown", k.Text, k.Text
	}
	// Headless and macOS browsers run an editing shortcut only when named.
	if k.selectsAll() {
		down["commands"] = []string{"selectAll"}
	}
	if _, err := p.CDP("Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	ev["type"] = "keyUp"
	_, err := p.CDP("Input.dispatchKeyEvent", ev)
	return err
}
