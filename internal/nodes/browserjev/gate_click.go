package browserjev

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/jevpick"
)

// A page can send on a click alone (a Send button outside any form, a script
// that fetches), which the submit guard never sees. So on a page where a
// submit waits for a person, a click on a control that says send and the like
// (browserctl's words, as for `browser click`) waits too: the item is bound to
// that element, and the approved click is made once, as `browser submit --hil`
// makes it.

// maxLabel is how long a text still counts as a control's label.
const maxLabel = 80

// clickProber is a driver that can look at the control an action would click.
type clickProber interface {
	// ProbeClick is the control of a, with the selector that finds it again;
	// jevpick.ErrStale when the page moved on.
	ProbeClick(page *jevpick.PageState, a *jevpick.Action) (browserctl.SubmitTarget, error)
}

func (d extDriver) ProbeClick(page *jevpick.PageState, a *jevpick.Action) (browserctl.SubmitTarget, error) {
	var none browserctl.SubmitTarget
	ep, ok := d.page.(*extension.ExtensionPage)
	if !ok {
		return none, errors.New("the page can't be checked before a click (it needs the extension bridge)")
	}
	if fresh, err := d.Fresh(page, a); err != nil {
		return none, err
	} else if !fresh {
		return none, jevpick.ErrStale
	}
	sel, err := d.Selector(a.Node)
	if err != nil {
		return none, err
	}
	t, err := browserctl.ProbeControl(ep, sel)
	if err == nil && !t.Found {
		err = jevpick.ErrStale
	}
	return t, err
}

// holdClick holds a gated run's click on a control that says send until a
// person approves it. done: the approved click was made here, so the run does
// not make it again; end: how the gate ended the run instead.
func (g *runGate) holdClick(ctx context.Context, drv driver, page *jevpick.PageState, a *jevpick.Action) (done bool, end *gateEnd, err error) {
	if a.Kind != "click" && a.Kind != "fill" {
		return false, nil, nil
	}
	said := utf8.RuneCountInString(a.Label) <= maxLabel && browserctl.SubmitWords(a.Label)
	var target browserctl.SubmitTarget
	prober, ok := drv.(clickProber)
	if ok {
		if target, err = prober.ProbeClick(page, a); err != nil {
			return false, nil, err
		}
		if target.Field || !(target.Says || said) {
			return false, nil, nil
		}
	} else if !said || a.Kind == "fill" {
		return false, nil, nil
	}
	what := fmt.Sprintf("the click on %q on %s", a.Label, browserctl.Origin(page.URL))
	// A fill is a click and then typing: only a click can be held and made.
	if !ok || g.guard == nil || a.Kind != "click" {
		g.end = &gateEnd{"blocked", what + " may send, which waits for the user's approval, and this run can't hold it: " +
			"use `monoagentcli browser click`, or ask the user", ""}
		return false, g.end, nil
	}
	b := blockedSubmit{URL: page.URL, Form: target.Form, Via: "click"}
	if b.Form.Selector == "" { // outside a form: the card names the control
		b.Form.Fields = []browserctl.FormField{{Name: "click", Type: "control", Label: "Click", Value: a.Label}}
	}
	if end, err = askAndWait(ctx, g.guard, g.who, b, what); err != nil {
		return false, nil, err
	}
	g.end = end
	return end == nil, end, nil
}
