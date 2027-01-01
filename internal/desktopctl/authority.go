package desktopctl

import "sync"

// Caller is who is on the other end of the socket. PID and UID come from the
// kernel. Session is the caller's own claim: it separates observations and
// leases and may only ever narrow what the caller can do. It grants nothing.
type Caller struct {
	PID, UID int
	Session  string
	// VM is set by the transport for a vm_* operation: the caller is served by
	// the VM driver and can reach nothing on this machine through it.
	VM bool
}

// Authority is one source of permission held by the helper. The admin rules
// file and the user's in-memory allowances are built in; an open-ended run
// grant adds its own (Broker.Authorities).
type Authority interface {
	// Access is what this authority lets the caller do with the app.
	Access(c Caller, app App) string
	// PreApproved reports that a level 2 action needs no one-time approval.
	PreApproved(c Caller, app App) bool
	// Opens reports that the caller may use an app of a closed category.
	Opens(c Caller, app App, category string) bool
}

// LiveGrants are the apps the user allowed in a dialog. They live only here,
// in helper memory, and end with the helper or with stop.
type LiveGrants struct {
	mu   sync.Mutex
	apps []AppRule
}

// Allow adds or replaces the rule for an app.
func (g *LiveGrants) Allow(app App, access string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rule := AppRule{Name: app.Name, BundleID: app.BundleID, Access: access}
	for i := range g.apps {
		if g.apps[i].Matches(app) {
			g.apps[i] = rule
			return
		}
	}
	g.apps = append(g.apps, rule)
}

// Clear forgets them all.
func (g *LiveGrants) Clear() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.apps = nil
}

// Access implements Authority.
func (g *LiveGrants) Access(_ Caller, app App) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Rules{Apps: g.apps}.Access(app)
}

// PreApproved implements Authority: attended grants never pre-approve.
func (g *LiveGrants) PreApproved(Caller, App) bool { return false }

// Opens implements Authority: attended grants open no closed category.
func (g *LiveGrants) Opens(Caller, App, string) bool { return false }
