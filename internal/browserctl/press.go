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
// follow — Enter submits, Tab moves the focus, arrows move a control — with one
// rule for an agent on a page whose submits are gated: a real key is never sent
// where it could send something without a person's approval.
//
//   - Enter or Space on a submit-like control, and Enter in a field that would
//     submit its form, are held as a Human-in-Loop item (Via ViaPress), as a
//     click on the submit button is.
//   - Navigation keys, editing keys in an editable element and an ordinary
//     control's Enter or Space (what a click there would do) are real.
//   - Everything else (Enter in a message box, letters outside a field, which a
//     site reads as shortcuts, anything with Ctrl, Alt or Meta, a frame) stays
//     the page-script key event it has always been, which the browser itself
//     does nothing with.
//
// An agent's clipboard shortcuts are never real keys: a real paste would put
// the user's clipboard on a page the agent can read.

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
	var k KeyPress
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

func (k KeyPress) chord() bool { return k.Modifiers&(modAlt|modControl|modMeta) != 0 }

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
	Kind     string      `json:"kind"` // none, field, multiline, control, frame, other
	Editable bool        `json:"editable"`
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
		params := map[string]interface{}{"key": k.Key, "code": k.Code, "keyCode": k.VK, "modifiers": k.modifierList()}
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
	// A real key goes to whatever has the focus: an element that cannot take
	// it gets the page-script event aimed at it.
	if !f.OnTarget {
		return synthetic()
	}
	if !gated {
		return true, s.dispatchKey(k)
	}
	hold := func(form FormSummary) (bool, error) {
		a, err := s.Hold(ctx, db, s.url, form, ViaPress, 0, 0)
		if err != nil {
			return false, err
		}
		return false, a
	}
	switch k.Key {
	case "Enter", " ":
		if k.Key == "Enter" && f.Implicit {
			return hold(f.Form)
		}
		switch f.Kind {
		case "control":
			t, err := s.ProbeSubmit(f.Path)
			if err != nil {
				return false, err
			}
			if !t.Found {
				return synthetic()
			}
			if t.Submit {
				return hold(t.Form)
			}
			if !k.chord() {
				return true, s.dispatchKey(k)
			}
		case "field", "multiline":
			if k.Key == " " && f.Editable && !k.chord() {
				return true, s.dispatchKey(k)
			}
		}
		return synthetic()
	case "Tab", "Escape", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", "PageUp", "PageDown":
		if f.Kind != "frame" && !k.chord() {
			return true, s.dispatchKey(k)
		}
	default:
		if f.Editable && (!k.chord() || k.selectsAll()) {
			return true, s.dispatchKey(k)
		}
	}
	return synthetic()
}

func (k KeyPress) modifierList() []string {
	out := []string{}
	for _, m := range []struct {
		bit  int
		name string
	}{{modControl, "Control"}, {modShift, "Shift"}, {modAlt, "Alt"}, {modMeta, "Meta"}} {
		if k.Modifiers&m.bit != 0 {
			out = append(out, m.name)
		}
	}
	return out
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
