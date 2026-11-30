package browserctl

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// A page's own dialog (alert, confirm, prompt, beforeunload) stops the page
// until it is answered. Cancelling it is always allowed. Accepting it is what
// a click on its OK button is, and a confirm can stand for a send or a delete:
// an agent's accept on a page whose submits are gated waits for a person's
// approval (Via ViaDialog), bound to that very dialog and answer.

// cmdDialog is the extension's dialog command.
const cmdDialog = "dialog"

// ViaDialog marks a held dialog accept (SubmitItem.Via).
const ViaDialog = "dialog"

// Dialog is the dialog a tab is stopped on. Message and DefaultPrompt are page
// content.
type Dialog struct {
	Open          bool   `json:"open"`
	Seq           int    `json:"seq"`
	Type          string `json:"type"`
	Message       string `json:"message"`
	URL           string `json:"url"`
	DefaultPrompt string `json:"defaultPrompt,omitempty"`
	// Watching: false means the tab is not watched, so a dialog could not be
	// seen (an agent's own tabs are).
	Watching bool `json:"watching"`
}

// ErrNoDialog is an accept with no dialog open.
var ErrNoDialog = errors.New("no dialog is open on this tab (one that opened before the tab was watched cannot be accepted; dismiss still works)")

// Dialog reads the tab's open dialog.
func (s *Session) Dialog() (Dialog, error) {
	var d Dialog
	if err := s.Call(cmdDialog, map[string]interface{}{"action": "status"}, DefaultTimeout, &d); err != nil {
		return d, err
	}
	d.Type, d.Message, d.DefaultPrompt = clean(d.Type, 20), clean(d.Message, -1), clean(d.DefaultPrompt, -1)
	return d, nil
}

// DismissDialog cancels the open dialog.
func (s *Session) DismissDialog() error {
	_, err := s.Send(cmdDialog, map[string]interface{}{"action": "dismiss"}, DefaultTimeout)
	return err
}

// AcceptDialog accepts the dialog d, answering a prompt with text (nil: the
// prompt's own default). A dialog that replaced d is not accepted.
func (s *Session) AcceptDialog(d Dialog, text *string) error {
	params := map[string]interface{}{"action": "accept", "seq": d.Seq}
	if d.Type == "prompt" {
		answer := d.DefaultPrompt
		if text != nil {
			answer = *text
		}
		params["promptText"] = answer
	}
	_, err := s.Send(cmdDialog, params, DefaultTimeout)
	return err
}

func dialogDigest(d Dialog, answer string) string {
	raw, _ := json.Marshal([]any{d.Seq, d.Type, d.Message, d.URL, d.DefaultPrompt, answer})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// HoldDialog records an accept of d that waits for approval as a
// Human-in-Loop item and returns it as an *AwaitingApproval. No screenshot:
// the page cannot paint while the dialog is open.
func (s *Session) HoldDialog(ctx context.Context, db *sql.DB, d Dialog, text *string) (*AwaitingApproval, error) {
	answer := d.DefaultPrompt
	if text != nil {
		answer = *text
	}
	f := FormSummary{Action: s.url, Method: "dialog", Fields: []FormField{{Name: "dialog", Type: d.Type, Label: "The page asks", Value: d.Message}}}
	if d.Type == "prompt" {
		f.Fields = append(f.Fields, FormField{Name: "answer", Type: "text", Label: "Answer", Value: answer})
	} else {
		answer = ""
	}
	it, err := CreateSubmitItem(ctx, db, SubmitRequest{
		Profile: s.profile, URL: s.url, Form: f, Via: ViaDialog, TabID: s.tabID, Instance: s.info.Instance,
		Digest: dialogDigest(d, answer),
	})
	if err != nil {
		return nil, err
	}
	return &AwaitingApproval{HILID: it.ID, Origin: it.Origin, URL: it.URL, Via: ViaDialog, Profile: s.profile}, nil
}

// AcceptApprovedDialog accepts the dialog an approved item holds, once the tab
// is still on its page and stopped on that very dialog. Its ErrNotSent errors
// reached nothing on the page.
func (s *Session) AcceptApprovedDialog(it SubmitItem) error {
	if it.Via != ViaDialog {
		return fmt.Errorf("%w: item %s is not a held dialog (use `browser submit --hil %s`)", ErrNotSent, it.ID, it.ID)
	}
	if it.FormDigest == "" {
		return ErrSubmitUnbound
	}
	if pagePath(s.url) != pagePath(it.URL) {
		return &SubmitChangedError{What: fmt.Sprintf("the page (approved on %s, now %s)", pagePath(it.URL), pagePath(s.url))}
	}
	d, err := s.Dialog()
	if err != nil {
		return fmt.Errorf("%w: reading the dialog: %v", ErrNotSent, err)
	}
	var text *string
	answer := ""
	for _, f := range it.Form.Fields {
		if f.Name == "answer" {
			v := f.Value
			text, answer = &v, v
		}
	}
	if !d.Open || dialogDigest(d, answer) != it.FormDigest {
		return &SubmitChangedError{What: "the dialog"}
	}
	err = s.AcceptDialog(d, text)
	if err != nil && (strings.Contains(err.Error(), "no_dialog:") || strings.Contains(err.Error(), "dialog_changed:")) {
		return fmt.Errorf("%w: %v", ErrNotSent, err)
	}
	return err
}
