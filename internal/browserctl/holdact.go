package browserctl

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/extension"
)

// What a page's own scripts can send without a form submit the guard would
// see: an Enter, a line break typed into a box, a dropdown choice on a page
// that saves by itself. On a page whose submits are gated, an agent's
//
//   - Enter (`browser press`), wherever the focus is,
//   - text holding a line break (`browser type`), and
//   - choice of an option whose label or value is one a click is held for
//     (`browser select`, `browser type` on a dropdown)
//
// waits for a person's approval like a submit. The item shows what would
// happen and is bound to the element and what it holds; once approved, the
// same command with --hil does it, once.

// Held actions (SubmitItem.Via): the command that carries one out.
const (
	ViaEnter  = "enter"
	ViaType   = "type"
	ViaSelect = "select"
)

// submitWords are the words a click is held for (probeSubmitJS).
var submitWords = regexp.MustCompile(`(?i)\b(submit|send|post|publish|pay|buy|confirm|order|sign\s*up|apply)\b`)

// SubmitWords reports whether any of texts says submit, send, post, publish,
// pay, buy, confirm, order, sign up or apply.
func SubmitWords(texts ...string) bool {
	for _, t := range texts {
		if submitWords.MatchString(t) {
			return true
		}
	}
	return false
}

// lineBreaks are the characters a page may take for a new line.
const lineBreaks = "\n\r\v\f\u0085\u2028\u2029"

// HasLineBreak reports whether s holds a character a page may take for a new line.
func HasLineBreak(s string) bool { return strings.ContainsAny(s, lineBreaks) }

// OneLine is s with every run of line breaks made one space.
func OneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(lineBreaks, r) }), " ")
}

//go:embed pagejs/target.js
var targetBodyJS string

var targetJS = "/*mono:target*/(() => {" + formLibJS + maskJS + refBodyJS + targetBodyJS + "})()"

// actTarget is what target.js answers.
type actTarget struct {
	Found       bool   `json:"found"`
	BadSelector string `json:"badSelector"`
	Selector    string `json:"selector"`
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Value       string `json:"value"`
	Choices     []struct {
		Wanted string `json:"wanted"`
		Label  string `json:"label"`
		Value  string `json:"value"`
	} `json:"choices"`
	Digest string `json:"digest"`
}

func (s *Session) actTarget(selector string, wanted []string) (actTarget, error) {
	var t actTarget
	if err := s.runPageJS(targetJS, map[string]any{"selector": selector, "wanted": wanted}, &t); err != nil {
		return t, err
	}
	if t.BadSelector != "" {
		return t, &BadSelectorError{Reason: clean(t.BadSelector, 300)}
	}
	return t, nil
}

// publishes reports a dropdown choice a click would be held for.
func (t actTarget) publishes() bool {
	for _, c := range t.Choices {
		if SubmitWords(c.Wanted, c.Label, c.Value) {
			return true
		}
	}
	return false
}

// heldAction is what an approved item does.
type heldAction struct {
	via, selector string
	key           string   // ViaEnter: the key as typed
	text          string   // ViaType
	values        []string // ViaSelect
	append        bool     // ViaType, ViaSelect
}

func (a heldAction) digest(t actTarget, pageURL string) string {
	raw, _ := json.Marshal([]any{a.via, a.selector, a.key, a.text, a.values, a.append, t.Digest, pagePath(pageURL)})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// summary is what the approval card shows, and holds what the action needs.
func (a heldAction) summary(t actTarget, pageURL string) FormSummary {
	f := FormSummary{Action: pageURL, Method: strings.ToUpper(a.via), Selector: a.selector, Fields: []FormField{}}
	label := t.Label
	if label == "" {
		label = t.Kind
	}
	switch a.via {
	case ViaEnter:
		f.Fields = append(f.Fields,
			FormField{Name: "key", Type: "key", Label: "Press in " + label, Value: a.key},
			FormField{Name: "holds", Type: t.Kind, Label: "What " + label + " holds", Value: t.Value})
	case ViaType:
		f.Fields = append(f.Fields,
			FormField{Name: "text", Type: "text", Label: "Type into " + label, Value: a.text},
			FormField{Name: "append", Type: "info", Label: "After what it holds", Value: yesNo(a.append)})
	case ViaSelect:
		for i, v := range a.values {
			chosen := v
			if i < len(t.Choices) && t.Choices[i].Label != "" {
				chosen = t.Choices[i].Label
			}
			f.Fields = append(f.Fields, FormField{Name: "option", Type: "select-one", Label: "Choose " + chosen + " in " + label, Value: v})
		}
		f.Fields = append(f.Fields, FormField{Name: "append", Type: "info", Label: "Keeping what is chosen", Value: yesNo(a.append)})
	}
	return f
}

// actionOf reads the action a held item records.
func actionOf(it SubmitItem) heldAction {
	a := heldAction{via: it.Via, selector: it.Form.Selector}
	for _, f := range it.Form.Fields {
		switch f.Name {
		case "key":
			a.key = f.Value
		case "text":
			a.text = f.Value
		case "option":
			a.values = append(a.values, f.Value)
		case "append":
			a.append = f.Value == "yes"
		}
	}
	return a
}

// holdAction records a as a Human-in-Loop item and returns it as an
// *AwaitingApproval.
func (s *Session) holdAction(ctx context.Context, db *sql.DB, a heldAction, t actTarget) error {
	it, err := CreateSubmitItem(ctx, db, SubmitRequest{
		Profile: s.profile, URL: s.url, Form: a.summary(t, s.url), Via: a.via, TabID: s.tabID, Instance: s.info.Instance,
		Digest: a.digest(t, s.url),
	})
	if err != nil {
		return err
	}
	if path := s.cardScreenshot(it.ID); path != "" {
		_ = setSubmitScreenshot(ctx, db, s.profile, it.ID, path)
	}
	return &AwaitingApproval{HILID: it.ID, Origin: it.Origin, URL: it.URL, Via: a.via, Profile: s.profile}
}

// EnterNeedsTargetError is an Enter on a gated page with nothing a person
// could be shown.
type EnterNeedsTargetError struct{}

func (*EnterNeedsTargetError) Error() string {
	return "an Enter on this site waits for approval, and nothing can be shown for it: nothing (or a frame) has the focus. Name the element with --selector or --ref, or click the button"
}

// holdEnter holds the key (an Enter) on the element selector matches.
func (s *Session) holdEnter(ctx context.Context, db *sql.DB, selector, key string) error {
	if selector == "" {
		return &EnterNeedsTargetError{}
	}
	t, err := s.actTarget(selector, nil)
	if err != nil {
		return err
	}
	if !t.Found {
		return &EnterNeedsTargetError{}
	}
	return s.holdAction(ctx, db, heldAction{via: ViaEnter, selector: t.Selector, key: key}, t)
}

// GuardTyping holds an agent's `type` on a gated page when what it would do
// may send: a line break, or a dropdown choice a click would be held for. nil:
// type it.
func (s *Session) GuardTyping(ctx context.Context, db *sql.DB, selector, text string, add bool) error {
	if !s.Gated() {
		return nil
	}
	t, err := s.actTarget(selector, []string{text})
	if err != nil {
		return err
	}
	switch {
	case !t.Found:
		return &NoMatchError{Selector: selector}
	case t.Kind == "select":
		if t.publishes() {
			return s.holdAction(ctx, db, heldAction{via: ViaSelect, selector: selector, values: []string{text}, append: add}, t)
		}
	case HasLineBreak(text):
		return s.holdAction(ctx, db, heldAction{via: ViaType, selector: selector, text: text, append: add}, t)
	}
	return nil
}

// GuardChoice holds an agent's `select` on a gated page of an option a click
// would be held for. nil: choose it.
func (s *Session) GuardChoice(ctx context.Context, db *sql.DB, selector string, values []string, add bool) error {
	if !s.Gated() {
		return nil
	}
	t, err := s.actTarget(selector, values)
	if err != nil {
		return err
	}
	switch {
	case !t.Found:
		return &NoMatchError{Selector: selector}
	case t.publishes():
		return s.holdAction(ctx, db, heldAction{via: ViaSelect, selector: selector, values: values, append: add}, t)
	}
	return nil
}

// PerformHeld does what an approved Enter, text or choice item holds, once the
// tab is still on its page and the element still holds what was approved. A
// form submit the action itself sets off is let through once. Errors wrapping
// ErrNotSent reached nothing on the page.
func (s *Session) PerformHeld(it SubmitItem, via string) error {
	if it.Via != via {
		verb := awaitingCommand(it.Via)
		return fmt.Errorf("%w: item %s is not a held %s: use `browser %s --hil %s`", ErrNotSent, it.ID, via, verb, it.ID)
	}
	if it.FormDigest == "" {
		return ErrSubmitUnbound
	}
	a := actionOf(it)
	if pagePath(s.url) != pagePath(it.URL) {
		return &SubmitChangedError{What: fmt.Sprintf("the page (approved on %s, now %s)", pagePath(it.URL), pagePath(s.url))}
	}
	t, err := s.actTarget(a.selector, a.values)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotSent, err)
	}
	if !t.Found {
		return fmt.Errorf("%w: %s is no longer on the page", ErrNotSent, a.selector)
	}
	if a.digest(t, s.url) != it.FormDigest {
		return &SubmitChangedError{What: "the element it acts on, or what it holds"}
	}
	var key KeyPress
	if a.via == ViaEnter {
		if key, err = ParseKey(a.key); err != nil || key.Key != "Enter" {
			return fmt.Errorf("%w: the item holds no Enter", ErrNotSent)
		}
	}
	p := s.Page()
	if _, err := p.SubmitGuard(extension.SubmitGuardArm); err != nil {
		return fmt.Errorf("%w: arming the page's submit guard: %v", ErrNotSent, err)
	}
	// Whatever happens, an allowance the page did not use goes.
	defer func() {
		_, _ = p.SubmitGuard(extension.SubmitGuardDisarm)
		_, _ = p.SubmitGuard(extension.SubmitGuardArm)
	}()
	if _, err := p.SubmitGuardAllowOnce(0, ""); err != nil {
		return fmt.Errorf("%w: letting its submit through: %v", ErrNotSent, err)
	}
	switch a.via {
	case ViaEnter:
		if _, err := s.Send(extension.CmdFocus, map[string]interface{}{"selector": a.selector}, DefaultTimeout); err != nil {
			return fmt.Errorf("%w: %v", ErrNotSent, err)
		}
		f, err := s.focused(a.selector)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNotSent, err)
		}
		if f.OnTarget {
			err = s.dispatchKey(key)
		} else {
			// An element that takes no focus: the key goes to its scripts.
			_, err = s.Send(extension.CmdKeyboardPress, map[string]interface{}{"key": key.Key, "selector": a.selector}, DefaultTimeout)
		}
		if err != nil {
			return err
		}
	case ViaType:
		if _, err := s.Send(extension.CmdInput, map[string]interface{}{"selector": a.selector, "text": a.text, "clearFirst": !a.append}, DefaultTimeout); err != nil {
			return err
		}
	case ViaSelect:
		if _, err := s.Send("select_option", map[string]interface{}{"selector": a.selector, "values": a.values, "append": a.append}, DefaultTimeout); err != nil {
			return err
		}
	default:
		return errors.New("unknown held action " + a.via)
	}
	Settle()
	return nil
}

// awaitingCommand is the `browser` command that carries out a held item.
func awaitingCommand(via string) string {
	switch via {
	case ViaUpload:
		return "upload"
	case ViaFill:
		return "fill"
	case ViaDialog:
		return "dialog accept"
	case ViaEnter:
		return "press"
	case ViaType:
		return "type"
	case ViaSelect:
		return "select"
	}
	return "submit"
}

// Command is the `browser` command that carries out the held action.
func (a *AwaitingApproval) Command() string { return awaitingCommand(a.Via) }
