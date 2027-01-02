package desktopctl

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// Broker decides and carries out every request. It runs in the helper.
type Broker struct {
	Driver Driver
	// DriverFor, when set, picks the driver for a caller (a VM backend).
	DriverFor func(Caller) Driver
	Rules     func() (Rules, error)
	Asker     Asker
	System    System
	Record    *Recorder
	// Authorities are consulted besides the rules file and the live grants.
	Authorities []Authority
	Vault       Vault
	// OCR reads the text of a screenshot; nil is the platform's reader.
	OCR   func(ctx context.Context, path string) ([]TextLine, error)
	Runs  *RunGrants // set by EnableRunGrants
	OnAct func(Caller, Performed)
	// Sites reports that page content of this URL may be read and operated
	// (full access in the browser permissions). Unset: never.
	// Unblocked is Sites without the full-level requirement, for "*".
	Unblocked func(string) bool
	Sites     func(url string) bool
	// History returns the caller's own performed actions (saved replays).
	History func(Caller) []Performed
	Paths   Paths
	Dev     bool

	Grants LiveGrants
	Lease  Lease
	// Procs reads process ancestry; nil reads the real process table.
	Procs ProcTable
	// StopKey says whether the stop key works here; nil means there is none.
	StopKey func() string
	// OnRegister asks the OS to list the helper for further grants.
	OnRegister func()

	// Tunables; zero means the default.
	Settle, UserIdle, UserWait time.Duration

	busy sync.Mutex // one act or dialog at a time

	mu       sync.Mutex
	sessions map[string]*session
	stopped  bool
	cancels  map[int]context.CancelFunc
	next     int
	actTimes []time.Time
	bound    map[int]binding
}

type session struct {
	views     map[string]*view
	order     []string
	seq       int
	detector  Detector
	stuck     map[string]string
	uncertain map[string]bool
	denied    map[string]bool
	only      []string // narrowed to these apps (RestrictArgs)
	acts      int
}

func (b *Broker) session(id string) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = map[string]*session{}
	}
	s := b.sessions[id]
	if s == nil {
		s = &session{views: map[string]*view{}, stuck: map[string]string{}, uncertain: map[string]bool{}, denied: map[string]bool{}}
		b.sessions[id] = s
	}
	return s
}

func (b *Broker) driver(c Caller) Driver {
	if b.DriverFor != nil {
		return b.DriverFor(c)
	}
	return b.Driver
}

// Stopped reports the stop switch.
func (b *Broker) Stopped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return true
	}
	_, err := os.Lstat(b.Paths.StopFile)
	return err == nil
}

// Stop ends what is in flight, drops every live grant and refuses until the
// user resumes. Anyone may call it: stopping only takes away.
func (b *Broker) Stop(c Caller) error {
	b.mu.Lock()
	b.stopped = true
	for _, cancel := range b.cancels {
		cancel()
	}
	b.mu.Unlock()
	b.Grants.Clear()
	b.Lease.Clear()
	if b.Runs != nil {
		b.Runs.End("stop")
	}
	b.record(c, "stop", nil)
	return os.WriteFile(b.Paths.StopFile, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// Resume asks the user on screen; only their click lifts the stop.
func (b *Broker) Resume(ctx context.Context, c Caller) error {
	if !b.Stopped() {
		return nil
	}
	if !b.busy.TryLock() {
		return Errorf(CodeBusy, "another action or question is in progress")
	}
	defer b.busy.Unlock()
	yes, err := b.Asker.Ask(ctx, Prompt{Title: "Resume desktop control", Message: "Desktop control was stopped. Let agents ask to use this Mac again?", Allow: "Resume"})
	if err != nil || !yes {
		return Errorf(CodeDenied, "desktop control stays stopped: not confirmed on screen")
	}
	if err := os.Remove(b.Paths.StopFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	b.mu.Lock()
	b.stopped = false
	b.mu.Unlock()
	b.record(c, "resume", nil)
	return nil
}

// cancellable gives a context Stop can cancel.
func (b *Broker) cancellable(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancels == nil {
		b.cancels = map[int]context.CancelFunc{}
	}
	b.next++
	id := b.next
	b.cancels[id] = cancel
	return ctx, func() {
		cancel()
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.cancels, id)
	}
}

func (b *Broker) record(c Caller, event string, data map[string]string) error {
	if b.Record == nil {
		return Errorf(CodeUnavailable, "there is no record to write to")
	}
	return b.Record.Append(c.Session, event, data)
}

func (b *Broker) rules() (Rules, error) {
	if b.Rules == nil {
		return Rules{}, Errorf(CodeNoRules, "no rules")
	}
	return b.Rules()
}

// access is what caller may do with app, and why it is closed when it is.
func (b *Broker) access(c Caller, app App) (access, closed string) {
	category := CategoryOf(app)
	if why := forbiddenReason(category); why != "" {
		if category == CategoryOwn || category == CategorySecurity || !b.opens(c, app, category) {
			return AccessNone, why
		}
	}
	for _, id := range []string{c.Session, hostSession(c.Session)} {
		s := b.session(id)
		b.mu.Lock()
		only := s.only
		b.mu.Unlock()
		if only != nil && !listed(only, app) {
			return AccessNone, "this session is limited to other apps"
		}
	}
	if _, apps, bound := b.group(c); bound && !listed(apps, app) {
		return AccessNone, "not one of the apps chosen for this mission"
	}
	if r, err := b.rules(); err == nil {
		access = r.Access(app)
	}
	for _, a := range append([]Authority{&b.Grants}, b.Authorities...) {
		if got := a.Access(c, app); got == AccessUse || (got == AccessLook && access == AccessNone) {
			access = got
		}
	}
	return access, ""
}

// everything reports the user's standing "every app, never ask".
func (b *Broker) everything() bool {
	r, err := b.rules()
	return err == nil && r.Everything()
}

func (b *Broker) opens(c Caller, app App, category string) bool {
	// Password managers, security settings and our own windows stay closed.
	if category == CategoryTerminal && b.everything() {
		return true
	}
	for _, a := range b.Authorities {
		if a.Opens(c, app, category) {
			return true
		}
	}
	return false
}

func (b *Broker) preApproved(c Caller, app App) bool {
	// A browser listed by name keeps its approvals: a page is not the user's
	// choice of app. Only "*" gives that up.
	if rules, err := b.rules(); err == nil && rules.Full(app) && (CategoryOf(app) != CategoryBrowser || rules.Everything()) {
		return true
	}
	for _, a := range b.Authorities {
		if a.PreApproved(c, app) {
			return true
		}
	}
	return false
}

func listed(names []string, app App) bool {
	for _, n := range names {
		if strings.EqualFold(n, app.Name) || (app.BundleID != "" && n == app.BundleID) {
			return true
		}
	}
	return false
}

// findApp resolves an agent's name against what is running.
func (b *Broker) findApp(ctx context.Context, c Caller, name string) (App, error) {
	apps, err := b.driver(c).Apps(ctx)
	if err != nil {
		return App{}, driverError(err)
	}
	var found []App
	for _, a := range apps {
		if strings.EqualFold(a.Name, name) || (a.BundleID != "" && a.BundleID == name) {
			found = append(found, a)
		}
	}
	switch {
	case len(found) == 0:
		return App{}, Errorf(CodeInvalid, "no running app %q (see the app list)", name)
	case len(found) > 1:
		return App{}, Errorf(CodeInvalid, "%d running apps match %q: several instances cannot be told apart", len(found), name)
	}
	return found[0], nil
}

func driverError(err error) error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return Errorf(CodeDriver, "%v", err)
}

// Apps lists the running apps with what the caller may do with each.
func (b *Broker) Apps(ctx context.Context, c Caller) ([]AppState, error) {
	apps, err := b.driver(c).Apps(ctx)
	if err != nil {
		return nil, driverError(err)
	}
	out := make([]AppState, 0, len(apps))
	for _, a := range apps {
		if a.Presentation == "background" {
			continue
		}
		st := AppState{Name: a.Name, BundleID: a.BundleID}
		access, closed := b.access(c, a)
		switch {
		case closed != "":
			st.Access, st.Why = "closed", closed
		case access == AccessNone:
			st.Access = "ask"
		default:
			st.Access = access
		}
		out = append(out, st)
	}
	return out, nil
}

// Status is what the helper knows about itself.
func (b *Broker) Status(ctx context.Context, c Caller) *Status {
	st := &Status{Dev: b.Dev, Stopped: b.Stopped(), Control: "unknown", ScreenRecording: "unknown"}
	if p, err := b.driver(c).Permissions(ctx); err != nil {
		st.DriverError = err.Error()
	} else {
		st.Control, st.ScreenRecording = p.Accessibility, p.ScreenRecording
	}
	if locked, err := b.System.ScreenLocked(ctx); err == nil {
		st.ScreenLocked = locked
	}
	if r, err := b.rules(); err != nil {
		st.RulesError = err.Error()
	} else {
		st.Allowed = r.Apps
	}
	st.Holder = b.holder()
	st.StopKey = "none"
	if b.StopKey != nil {
		st.StopKey = b.StopKey()
	}
	if b.Runs != nil {
		st.RunGrants, st.Grant = true, b.Runs.Info(c)
	}
	return st
}

// Ask puts the question "may agents use this app?" to the user on screen.
func (b *Broker) Ask(ctx context.Context, c Caller, args RequestArgs) ([]AppState, error) {
	if args.Access == "" {
		args.Access = AccessUse
	}
	if args.Access != AccessUse && args.Access != AccessLook {
		return nil, Errorf(CodeInvalid, "access is %q or %q", AccessLook, AccessUse)
	}
	if b.Stopped() {
		return nil, Errorf(CodeStopped, "desktop control is stopped; only the user resumes it")
	}
	if !b.busy.TryLock() {
		return nil, Errorf(CodeBusy, "another action or question is in progress")
	}
	defer b.busy.Unlock()
	app, err := b.findApp(ctx, c, args.App)
	if c.VM && notRunning(err) { // asked before it is opened
		app, err = vmApp(args.App), nil
	}
	if err != nil {
		return nil, err
	}
	access, closed := b.access(c, app)
	if closed != "" {
		return nil, Errorf(CodeForbidden, "%s: %s", app.Name, closed)
	}
	if access == AccessUse || access == args.Access {
		return []AppState{{Name: app.Name, BundleID: app.BundleID, Access: access}}, nil
	}
	if b.Runs != nil && b.Runs.Waiting(c) {
		return nil, Errorf(CodeNotAllowed, "this run's desktop is its boss's: ask the boss to lend it (desktop lend); no dialog is shown")
	}
	s := b.session(c.Session)
	key := app.BundleID + "|" + app.Name + "|" + args.Access
	if s.denied[key] {
		return nil, Errorf(CodeDenied, "the user already said no to %s; do not ask again", app.Name)
	}
	verb := map[string]string{AccessLook: "read the window of", AccessUse: "read and operate"}[args.Access]
	ctx, done := b.cancellable(ctx)
	defer done()
	yes, err := b.Asker.Ask(ctx, Prompt{
		Title:   "Desktop control",
		Message: "An agent asks to " + verb + " " + quote(app.Name) + " (" + app.BundleID + ").\n\nThis lasts until desktop control stops or the helper quits. Sending, deleting, buying and similar steps are asked separately.",
		Allow:   "Allow",
	})
	if err != nil || !yes || b.Stopped() {
		s.denied[key] = true
		b.record(c, "app_denied", map[string]string{"app": app.Name})
		return nil, Errorf(CodeDenied, "the user did not allow %s", app.Name)
	}
	b.Grants.Allow(app, args.Access)
	b.record(c, "app_allowed", map[string]string{"app": app.Name, "access": args.Access})
	return []AppState{{Name: app.Name, BundleID: app.BundleID, Access: args.Access}}, nil
}

// Restrict narrows the session to apps and takes the lease. A second call can
// only narrow further.
func (b *Broker) Restrict(c Caller, args RestrictArgs) error {
	if args.Group != "" {
		return b.bind(c, args)
	}
	if len(args.Apps) == 0 {
		return Errorf(CodeInvalid, "name at least one app")
	}
	if args.LeaseSeconds > 0 {
		ttl := min(time.Duration(args.LeaseSeconds)*time.Second, 12*time.Hour)
		if err := b.Lease.Acquire(c.Session, ttl, time.Now()); err != nil {
			return err
		}
	}
	s := b.session(c.Session)
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.only != nil {
		var both []string
		for _, n := range args.Apps {
			if listed(s.only, App{Name: n, BundleID: n}) {
				both = append(both, n)
			}
		}
		args.Apps = both
	}
	s.only = append([]string{}, args.Apps...)
	return nil
}
