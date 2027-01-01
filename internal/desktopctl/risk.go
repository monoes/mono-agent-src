package desktopctl

import (
	"regexp"
	"strings"
)

// Level is the risk of an action, decided from what the helper observes.
type Level int

// Risk levels of the spec.
const (
	LevelLook    Level = 0
	LevelDraft   Level = 1
	LevelConseq  Level = 2
	LevelRefused Level = 3
)

var (
	dangerWords = regexp.MustCompile(`(?i)\b(send|delete|remove|erase|trash|buy|purchase|pay|order|checkout|subscribe|unsubscribe|upload|attach|share|publish|post|submit|allow|grant|authori[sz]e|permission|accept|agree|confirm|install|uninstall|transfer|sign|reset|discard|don'?t save|replace|overwrite|quit|log ?out|sign ?out|block|report|reply|forward|invite|deploy|merge|empty|format|enable|disable|ok|yes|continue|done)\b`)
	secretWords = regexp.MustCompile(`(?i)(password|passcode|passphrase|verification code|security code|one[- ]time code|2fa|two[- ]factor|\botp\b|\bcvv\b|\bcvc\b|captcha|not a robot|verify you are human)`)
	harmless    = regexp.MustCompile(`(?i)^(cancel|close|back)$`)
	codeWords   = regexp.MustCompile(`(?i)(verification code|security code|one[- ]time code|2fa|two[- ]factor|\botp\b|captcha|not a robot|verify you are human)`)
	// keys that only move about; everything else can act.
	safeKeys = map[string]bool{"tab": true, "shift+tab": true, "escape": true, "up": true, "down": true, "left": true,
		"right": true, "home": true, "end": true, "pageup": true, "pagedown": true, "cmd+a": true, "cmd+c": true,
		"cmd+f": true, "cmd+n": true, "cmd+t": true, "cmd+z": true}
)

// Target is an element as observed, with what is above it.
type Target struct {
	Node *Node
	// Path is the roles and names from the window down to the element's parent.
	Path []string
	// page marks web page content of a full-access site (see webpage.go).
	page bool
}

func (t Target) under(role string) bool {
	for _, p := range t.Path {
		if p == role || strings.HasPrefix(p, role+":") {
			return true
		}
	}
	return false
}

func (t Target) label() string {
	if t.Node == nil {
		return ""
	}
	return strings.TrimSpace(t.Node.Name + " " + t.Node.Description)
}

func secretTarget(n *Node) bool {
	return n != nil && (n.HasState("secure") || secretWords.MatchString(n.Name+" "+n.Description))
}

// Classify gives the level of doing a to t in app, and why. t.Node is nil for
// actions on no element (press, open).
func Classify(a Action, t Target, app App) (Level, string) {
	browser := CategoryOf(app) == CategoryBrowser
	if t.Node != nil {
		if secretTarget(t.Node) {
			return LevelRefused, "password, one-time code or CAPTCHA field: the user handles it"
		}
		if browser && !t.page && (t.under("webarea") || t.Node.Role == "webarea") {
			return LevelRefused, "web page content: use the browser_* tools, under the browser permissions"
		}
	}
	switch a.Kind {
	case ActOpen, ActScroll:
		return LevelDraft, ""
	case ActPress:
		key := strings.ToLower(strings.ReplaceAll(a.Key, " ", ""))
		if (safeKeys[key] || key == "cmd+s") && !browser {
			return LevelDraft, ""
		}
		return LevelConseq, "the key " + key + " can send, delete or confirm"
	}
	if t.Node == nil {
		return LevelConseq, "unknown target"
	}
	switch a.Kind {
	case ActType, ActSetValue:
		switch {
		case strings.ContainsAny(a.Text, "\r\n"):
			return LevelConseq, "text with a line break can submit"
		case browser:
			return LevelConseq, "typing in a browser can navigate anywhere"
		case t.Node.Role == "textfield" || t.Node.Role == "combobox" || t.Node.Role == "incrementor":
			return LevelDraft, ""
		}
		return LevelConseq, "typing into something that is not a text field"
	case ActSelect:
		if dangerWords.MatchString(a.Text) || dangerWords.MatchString(t.label()) {
			return LevelConseq, "the choice may send, delete or grant"
		}
		return LevelDraft, ""
	case ActClick:
		// A click in a page can submit or leave for another site.
		if t.page && t.Node.Role != "textfield" && t.Node.Role != "combobox" {
			return LevelConseq, "a click in a web page can submit or open another site"
		}
		label := t.label()
		if dangerWords.MatchString(label) {
			return LevelConseq, "the control's label says it may send, delete, buy, upload, confirm or grant"
		}
		switch t.Node.Role {
		case "textfield", "combobox", "tab", "radiobutton", "row", "cell", "treeitem", "disclosure", "menubutton", "option", "listbox", "slider", "incrementor":
			return LevelDraft, ""
		case "button", "menuitem", "link", "checkbox", "switch", "dockitem":
			if label == "" {
				return LevelConseq, "a control with no name"
			}
			if t.under("alert") || t.under("sheet") || t.under("dialog") {
				if !harmless.MatchString(t.Node.Name) && !(!browser && strings.EqualFold(t.Node.Name, "save")) {
					return LevelConseq, "a button in a dialog"
				}
			}
			return LevelDraft, ""
		}
		return LevelConseq, "unknown kind of control"
	}
	return LevelConseq, "unknown action"
}
