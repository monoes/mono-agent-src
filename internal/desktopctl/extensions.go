package desktopctl

import (
	"context"
	"errors"
	"strings"
)

// Seams for what is built on top of the broker. All are unset by default, and
// unset means the feature does not exist. They are set in the helper only:
// nothing on the socket can set them.

// Vault types secrets the model never sees (open-ended runs). The value goes
// into a secure field only, for a caller an Authority pre-approves.
type Vault interface {
	Secret(ctx context.Context, c Caller, app App, name string) (string, error)
}

// Performed describes an action that was dispatched, for saved replays. A
// replay must never repeat one with Level 2 without the user's approval.
type Performed struct {
	App, BundleID, Action string
	Role, Name, Path      string
	Description           string
	// Unique is false when only its position told the element from another.
	Unique bool
	// ByPoint was aimed at pixels of a screenshot, which no replay finds again.
	ByPoint              bool
	Text, Key, Direction string
	// Secret is the vault entry typed, never its value.
	Secret             string
	Amount             int
	Level              Level
	Delivery           Delivery
	Expect, ExpectGone string
	// Verified is set when an expectation was given.
	Verified *bool
}

const skipAdvice = "record it, skip this item and go on with other work; do not retry or go around it"

// skipUnattended records a refusal met by a run working on its own (a CAPTCHA,
// a one-time code, a window that stays closed) and tells it to move on.
func (b *Broker) skipUnattended(c Caller, p plan, err error) error {
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeForbidden || b.Runs == nil || b.Runs.Info(c) == nil || b.Runs.Info(c).You == "" {
		return err
	}
	_ = b.record(c, "skipped", map[string]string{"app": p.app.Name, "why": e.Msg})
	if strings.Contains(e.Msg, skipAdvice) {
		return e
	}
	return Errorf(e.Code, "%s. Unattended: %s", e.Msg, skipAdvice)
}

// releaseSecret checks that a secret may be typed into this target.
func (b *Broker) releaseSecret(c Caller, app App, a Action, t Target) error {
	switch {
	case c.VM:
		return Errorf(CodeForbidden, "secrets are not typed into the VM")
	case b.Vault == nil || !b.preApproved(c, app):
		return Errorf(CodeForbidden, "secrets are not typed for this caller; the user signs in")
	case a.Kind != ActType && a.Kind != ActSetValue || a.Text != "":
		return Errorf(CodeInvalid, "a secret is typed with type or set-value and no text")
	case t.Node == nil || !t.Node.HasState("secure"):
		return Errorf(CodeForbidden, "a secret goes into a password field only")
	case codeWords.MatchString(t.label()):
		return Errorf(CodeForbidden, "one-time code or CAPTCHA field: %s", skipAdvice)
	}
	return nil
}
