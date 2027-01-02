package desktopctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	defaultPerMinute = 30
	maxPerMinute     = 120
	maxPerSession    = 1000
	maxText          = 10000
	actLease         = 30 * time.Second
)

var validActions = map[string]bool{ActClick: true, ActType: true, ActSetValue: true, ActSelect: true, ActScroll: true, ActPress: true, ActOpen: true, ActDraw: true}

// plan is one action resolved against a fresh snapshot.
type plan struct {
	app    App
	action Action
	level  Level
	why    string
	label  string
	key    string // the action, for loops and uncertain delivery
	digest string // the exact target, for approvals
	target Target
	unique bool // no other element has the target's structure
	// Of a drawing: its strokes on screen, and the window they are in.
	strokes [][]Point
	frame   Rect
}

// Act carries out one action.
func (b *Broker) Act(ctx context.Context, c Caller, args ActArgs) (*ActResult, error) {
	switch {
	case !validActions[args.Action]:
		return nil, Errorf(CodeInvalid, "unknown action %q", args.Action)
	case len(args.Text) > maxText:
		return nil, Errorf(CodeLimit, "text is longer than %d bytes", maxText)
	case args.Action == ActPress && args.Key == "":
		return nil, Errorf(CodeInvalid, "press needs a key")
	case b.Stopped():
		return nil, Errorf(CodeStopped, "desktop control is stopped; only the user resumes it")
	}
	if !b.busy.TryLock() {
		return nil, Errorf(CodeBusy, "another action or question is in progress; retry shortly")
	}
	defer b.busy.Unlock()
	ctx, done := b.cancellable(ctx)
	defer done()

	s := b.session(c.Session)
	p, err := b.plan(ctx, c, s, args)
	if err != nil {
		return nil, b.skipUnattended(c, p, err)
	}
	if why := s.stuck[p.key]; why != "" {
		return nil, Errorf(CodeStuck, "%s. %s", why, NextRung)
	}
	if s.uncertain[p.key] && p.level < LevelConseq {
		p.level, p.why = LevelConseq, "an earlier try may already have been delivered"
	}
	if err := b.ready(ctx, c, s); err != nil {
		return nil, err
	}
	approved := false
	// A replayed send, payment or delete is asked even under a grant.
	if p.level >= LevelConseq && !b.everything() && (args.Match != nil || !b.preApproved(c, p.app)) {
		if p, err = b.approve(ctx, c, s, args, p); err != nil {
			return nil, err
		}
		approved = true
	}
	return b.dispatch(ctx, c, s, args, p, approved)
}

// plan re-observes the target and classifies it from what is there now.
func (b *Broker) plan(ctx context.Context, c Caller, s *session, args ActArgs) (plan, error) {
	p := plan{action: Action{Kind: args.Action, Text: args.Text, Key: args.Key, Direction: args.Direction, Amount: args.Amount}}
	var v *view
	name := args.App
	if args.Action != ActOpen && args.Match == nil {
		b.mu.Lock()
		v = s.views[args.Observation]
		b.mu.Unlock()
		if v == nil {
			return p, Errorf(CodeStale, "unknown or old observation: look again")
		}
		name = v.app.Name
	}
	var err error
	if args.Action == ActOpen {
		// The app need not be running; only its listed name is known.
		p.app = App{Name: name}
		if c.VM {
			p.app = vmApp(name)
		}
		if running, err := b.findApp(ctx, c, name); err == nil {
			p.app = running
		}
	} else if p.app, err = b.findApp(ctx, c, name); err != nil {
		return p, err
	} else if v != nil && (p.app.BundleID != v.app.BundleID || p.app.PID != v.app.PID) {
		return p, Errorf(CodeStale, "the app was restarted or replaced: look again")
	}
	if access, closed := b.access(c, p.app); closed != "" {
		return p, Errorf(CodeForbidden, "%s: %s", p.app.Name, closed)
	} else if access != AccessUse {
		return p, Errorf(CodeNotAllowed, "%s is not an app agents may operate: ask the user with desktop request", p.app.Name)
	}
	p.action.App = p.app.Name
	if args.atPoint() {
		return b.planPoint(ctx, c, args, v, p)
	}
	var target Target
	var tree *Node
	var site string
	var fields []string
	var markID string
	if args.Action != ActOpen && (v != nil || args.Match != nil) {
		window := ""
		if v != nil {
			window = v.window
		}
		snap, err := b.driver(c).Snapshot(ctx, SnapshotRequest{App: p.app.Name, WindowID: window})
		if err != nil {
			return p, driverError(err)
		}
		if v != nil && snap.WindowID != v.window {
			return p, Errorf(CodeStale, "the window changed: look again")
		}
		p.action.WindowID, tree = snap.WindowID, snap.Tree
		fields = append(fields, snap.WindowTitle)
		walk(snap.Tree, nil, func(t Target) {
			// What a press or a send would act on is part of the target.
			if r := t.Node.Role; r == "textfield" || r == "combobox" || t.Node.HasState("focused") {
				fields = append(fields, markKey(t), t.Node.Value)
			}
		})
		if args.Match != nil && args.Match.Role != "" {
			if target, err = find(snap, *args.Match); err != nil {
				return p, err
			}
			p.action.Ref, markID, p.unique = target.Node.Ref, markKey(target), true
			p.label = strings.TrimSpace(target.Node.Role + " " + quote(target.label()))
		} else if args.Match != nil {
			if args.Action != ActPress {
				return p, Errorf(CodeInvalid, "%s needs an element", args.Action)
			}
		} else if args.Element != "" {
			m, ok := v.elements[args.Element]
			if !ok {
				return p, Errorf(CodeInvalid, "no element %q in that observation", args.Element)
			}
			found := matches(snap.Tree, m.key)
			if len(found) != m.count {
				return p, Errorf(CodeStale, "%s is gone or no longer unique: look again", args.Element)
			}
			target, p.unique = found[m.index], len(found) == 1 && snap.Complete
			p.action.Ref, markID = target.Node.Ref, fmt.Sprintf("%s#%d/%d", m.key, m.index, m.count)
			p.label = strings.TrimSpace(target.Node.Role + " " + quote(target.label()))
		} else if args.Action != ActPress {
			return p, Errorf(CodeInvalid, "%s needs an element", args.Action)
		}
	}
	if tree != nil {
		var readable map[*Node]bool
		readable, site = b.readablePage(p.app, tree)
		target.page = readable[target.Node]
	}
	p.target = target
	p.level, p.why = Classify(p.action, target, p.app)
	if b.Sites != nil && !b.everything() && CategoryOf(p.app) == CategoryBrowser && tree != nil && typesAddress(p.action, target, tree) {
		return p, Errorf(CodeForbidden, "agents do not type in the address bar: use the browser_* tools, under the browser permissions")
	}
	if args.Match != nil && args.Match.Confirm && p.level < LevelConseq {
		p.level, p.why = LevelConseq, "a saved replay repeats a step that needed your yes"
	}
	if args.Secret != "" {
		if err := b.releaseSecret(c, p.app, p.action, target); err != nil {
			return p, err
		}
		p.level, p.why = LevelConseq, "typing a secret"
	}
	if p.level >= LevelRefused {
		return p, Errorf(CodeForbidden, "%s", p.why)
	}
	p.key = hashOf(p.app.BundleID, p.app.Name, args.Action, markID, args.Text, args.Secret, args.Key, args.Direction)
	p.digest = hashOf(append([]string{p.key, p.action.WindowID, fmt.Sprint(p.app.PID), site}, fields...)...)
	return p, nil
}

// ready checks the lease, the limits, the screen and the user.
func (b *Broker) ready(ctx context.Context, c Caller, s *session) error {
	now := time.Now()
	if err := b.acquire(c, now); err != nil {
		return err
	}
	limit := defaultPerMinute
	if r, err := b.rules(); err == nil && r.MaxActionsPerMinute > 0 {
		limit = min(r.MaxActionsPerMinute, maxPerMinute)
	}
	b.mu.Lock()
	for len(b.actTimes) > 0 && now.Sub(b.actTimes[0]) > time.Minute {
		b.actTimes = b.actTimes[1:]
	}
	over := len(b.actTimes) >= limit || s.acts >= maxPerSession
	b.mu.Unlock()
	if over {
		return Errorf(CodeLimit, "too many desktop actions; slow down or hand over to the user")
	}
	return b.waitForUser(ctx)
}

// waitForUser pauses while the user is at the keyboard or pointer. Not knowing
// refuses.
func (b *Broker) waitForUser(ctx context.Context, atLeast ...time.Duration) error {
	if locked, err := b.System.ScreenLocked(ctx); err != nil || locked {
		return Errorf(CodeLocked, "the screen is locked or its state is unknown")
	}
	idle, wait := b.UserIdle, b.UserWait
	for _, d := range atLeast {
		wait = max(wait, d)
	}
	if idle == 0 {
		idle = 1500 * time.Millisecond
	}
	if wait == 0 {
		wait = 10 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		got, err := b.System.IdleFor(ctx)
		if err != nil {
			return Errorf(CodeUserActive, "cannot tell whether the user is typing: %v", err)
		}
		if got >= idle {
			return nil
		}
		if time.Now().After(deadline) {
			return Errorf(CodeUserActive, "the user is using the Mac; nothing was done, retry later")
		}
		select {
		case <-ctx.Done():
			return Errorf(CodeStopped, "cancelled; nothing was done")
		case <-time.After(min(200*time.Millisecond, wait)):
		}
	}
}

// afterDialog is how long to wait for the user to be idle once they answered.
const afterDialog = 15 * time.Second

// approve puts a level 2 action to the user, then looks again: the yes is for
// that exact target and is used once.
func (b *Broker) approve(ctx context.Context, c Caller, s *session, args ActArgs, p plan) (plan, error) {
	if s.denied[p.digest] {
		return p, Errorf(CodeDenied, "the user already refused this; do not ask again or go around it")
	}
	if b.Runs != nil && b.Runs.Waiting(c) {
		return p, Errorf(CodeNotApproved, "nobody is there to approve this: ask the run's boss to lend you the desktop, or skip it; no dialog is shown")
	}
	msg := "An agent wants to " + p.action.Kind
	if p.label != "" {
		msg += " " + p.label
	}
	msg += " in " + quote(p.app.Name) + "."
	if args.Text != "" {
		msg += "\nText: " + quote(args.Text)
	}
	if args.Key != "" {
		msg += "\nKey: " + quote(args.Key)
	}
	msg += "\n\nAsked because " + p.why + ". The names above come from the screen."
	data := map[string]string{"app": p.app.Name, "action": p.action.Kind, "target": p.label}
	yes, err := b.Asker.Ask(ctx, Prompt{Title: "Allow this once?", Message: msg, Allow: "Allow once"})
	if ctx.Err() != nil {
		return p, Errorf(CodeStopped, "cancelled while the user was asked; nothing was done")
	}
	if err != nil || !yes || b.Stopped() {
		s.denied[p.digest] = true
		b.record(c, "denied", data)
		return p, Errorf(CodeNotApproved, "the user did not approve it; nothing was done")
	}
	// The click on the dialog was the user: give them time to let go.
	if err := b.waitForUser(ctx, afterDialog); err != nil {
		return p, err
	}
	again, err := b.plan(ctx, c, s, args)
	if err != nil {
		return p, err
	}
	if again.digest != p.digest {
		return p, Errorf(CodeStale, "the target changed while the user was asked; nothing was done, look again")
	}
	b.record(c, "approved", data)
	return again, nil
}

func (b *Broker) dispatch(ctx context.Context, c Caller, s *session, args ActArgs, p plan, approved bool) (*ActResult, error) {
	if b.Stopped() || ctx.Err() != nil {
		return nil, Errorf(CodeStopped, "stopped before anything was done")
	}
	data := map[string]string{"app": p.app.Name, "action": args.Action, "target": p.label, "key": args.Key,
		"level": fmt.Sprint(p.level)}
	if args.Text != "" {
		data["text_len"], data["text_hash"] = fmt.Sprint(len(args.Text)), hashOf(args.Text)
	}
	pointRecord(args, data)
	if err := b.record(c, "act", data); err != nil {
		return nil, Errorf(CodeUnavailable, "the record cannot be written, so nothing is done: %v", err)
	}
	b.mu.Lock()
	b.actTimes = append(b.actTimes, time.Now())
	s.acts++
	b.mu.Unlock()

	action := p.action
	if args.Secret != "" {
		value, err := b.Vault.Secret(ctx, c, p.app, args.Secret)
		if err != nil {
			return nil, Errorf(CodeForbidden, "the vault gave no secret %q; nothing was done", args.Secret)
		}
		action.Text = value
	}
	delivery, note, err := b.deliver(ctx, c, p, action)
	if err != nil && args.Secret != "" {
		// A driver message could quote what it was typing.
		var de *DriverError
		if errors.As(err, &de) {
			err = &DriverError{Code: de.Code, Delivery: de.Delivery}
		} else {
			err = errors.New("typing the secret failed")
		}
	}
	res := &ActResult{Delivery: delivery, Level: p.level, Approved: approved}
	step := Step{Action: p.key, Mutation: args.Action != ActScroll && !args.atPoint()}
	if err != nil {
		var de *DriverError
		if errors.As(err, &de) {
			res.Delivery, step.Error = de.Delivery, de.Code
		} else {
			res.Delivery, step.Error = Delivery{State: "unknown", Retry: "unknown"}, "error"
		}
	}
	uncertain := (err != nil && !res.Delivery.MayRepeat()) || res.Delivery.State == "delivery_uncertain" || res.Delivery.State == "unknown"
	if uncertain {
		s.uncertain[p.key] = true
		res.Advice = strings.TrimSpace(note + " It may or may not have happened. Do not repeat it: look and check.")
	}
	b.record(c, "delivery", map[string]string{"state": res.Delivery.State, "retry": res.Delivery.Retry, "error": step.Error})
	if err != nil && !uncertain {
		if why := s.detector.Observe(step); why != "" {
			s.stuck[p.key] = why
		}
		return nil, Errorf(CodeDriver, "not delivered, safe to retry after looking again: %v", err)
	}
	b.after(ctx, c, s, args, p, res, &step)
	b.performed(c, args, p, res)
	if why := s.detector.Observe(step); why != "" {
		s.stuck[p.key] = why
		res.Advice = strings.TrimSpace(res.Advice + " Stuck: " + why + ". " + NextRung)
	}
	return res, nil
}

// after looks at the result and checks the expectation.
func (b *Broker) after(ctx context.Context, c Caller, s *session, args ActArgs, p plan, res *ActResult, step *Step) {
	settle := b.Settle
	if settle == 0 {
		settle = 500 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(settle):
	}
	req := SnapshotRequest{App: p.app.Name, WindowID: p.action.WindowID}
	snap, err := b.driver(c).Snapshot(ctx, req)
	if err != nil && req.WindowID != "" { // the action may have closed the window
		req.WindowID = ""
		snap, err = b.driver(c).Snapshot(ctx, req)
	}
	if err != nil {
		res.Advice = strings.TrimSpace(res.Advice + " The result could not be read: look before going on.")
		return
	}
	app, err := b.findApp(ctx, c, p.app.Name)
	if err != nil {
		app = p.app
	}
	res.View = b.keep(s, app, snap)
	step.State = hashOf(snap.WindowTitle, res.View.Elements)
	if args.Expect != "" || args.ExpectGone != "" {
		browser := CategoryOf(p.app) == CategoryBrowser // other page content stays unread
		readable, _ := b.readablePage(app, snap.Tree)
		has := func(want string) bool { return contains(snap.Tree, want, browser, readable) }
		ok := (args.Expect == "" || has(args.Expect)) && (args.ExpectGone == "" || !has(args.ExpectGone))
		res.Verified = &ok
		if !ok {
			res.Advice = strings.TrimSpace(res.Advice + " The expected result is not there: do not assume it worked.")
		}
	}
}

func contains(tree *Node, want string, browser bool, readable map[*Node]bool) bool {
	found := false
	walk(tree, nil, func(t Target) {
		page := browser && !readable[t.Node] && (t.under("webarea") || t.Node.Role == "webarea")
		if !page && !secretTarget(t.Node) && strings.Contains(strings.ToLower(t.Node.Name+"\n"+t.Node.Value+"\n"+t.Node.Description), strings.ToLower(want)) {
			found = true
		}
	})
	return found
}
