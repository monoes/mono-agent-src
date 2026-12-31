package desktopctl

// The grant of an open-ended run: full access, given once by a person at a
// dialog, held only here in helper memory.
//
// Who is who comes from the kernel, never from what a caller says. The grant
// names a keeper (the coder host): only that process may say which turn
// processes it started for which conversation, and only it keeps the grant
// alive. A caller has the grant when its process is, or descends from, the
// boss's turn process (or the one child the boss lent it to). There is no
// token, file or setting that carries it.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"
)

// OpRunGrant is the one socket operation of run grants; GrantArgs.Action says which.
const OpRunGrant = "run_grant"

// The actions of OpRunGrant.
const (
	GrantRequest = "request" // shows the dialog; refused to agent processes
	GrantBind    = "bind"    // the requester names the run that started
	GrantEnroll  = "enroll"  // keeper: a turn process of a conversation
	GrantRenew   = "renew"   // keeper: the run is still running
	GrantEnd     = "end"     // anyone: ending only takes away
	GrantLend    = "lend"    // boss: one child conversation at a time
	GrantReclaim = "reclaim" // boss
	GrantStatus  = "status"
)

// Roles of an enrolled turn.
const (
	RoleBoss  = "boss"
	RoleChild = "child"
)

const (
	pendingTTL = 10 * time.Minute // asked for, the run not yet bound
	firstTTL   = 5 * time.Minute  // bound, the keeper not yet heard
	renewTTL   = 2 * time.Minute  // the keeper renews well inside this
	maxMembers = 512
)

// Proc is a process as the kernel describes it.
type Proc struct {
	PID   int
	Stamp string // start time: tells a reused pid apart
}

// Procs reads processes. Chain is the process and its parents, nearest first.
type Procs interface {
	Chain(pid int) []Proc
	Args(pid int) (argv, env []string, ok bool)
}

// GrantRun names one open-ended run.
type GrantRun struct {
	Profile    string `json:"profile"`
	Charter    string `json:"charter"`
	Generation int64  `json:"generation"`
}

// GrantSecret is a vault entry the helper may type, at most Uses times. The
// value is sent by the user's own command when the grant is asked for and never
// leaves the helper again.
type GrantSecret struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Uses  int    `json:"uses"`
}

// GrantArgs is the body of OpRunGrant.
type GrantArgs struct {
	Action string `json:"action,omitempty"`
	ID     string `json:"id,omitempty"`
	// request
	Profile   string        `json:"profile,omitempty"`
	Goal      string        `json:"goal,omitempty"`
	Budget    string        `json:"budget,omitempty"`
	KeeperPID int           `json:"keeper_pid,omitempty"`
	Passwords []string      `json:"passwords,omitempty"` // password manager apps ticked at launch
	Secrets   []GrantSecret `json:"secrets,omitempty"`
	// bind, enroll
	Run          GrantRun `json:"run,omitempty"`
	PID          int      `json:"pid,omitempty"`
	Role         string   `json:"role,omitempty"`
	Conversation string   `json:"conversation,omitempty"`
	// lend: empty means everything the boss has
	Apps []string `json:"apps,omitempty"`
}

// GrantInfo is what is said about the live grant. It holds no secret value.
type GrantInfo struct {
	ID        string   `json:"id"`
	Run       GrantRun `json:"run"`
	Bound     bool     `json:"bound"`
	Keeper    int      `json:"keeper_pid"`
	You       string   `json:"you,omitempty"` // "boss", "lent", "member" or ""
	LentTo    string   `json:"lent_to,omitempty"`
	Passwords []string `json:"password_apps,omitempty"`
	Secrets   []string `json:"secrets,omitempty"`
}

type member struct {
	proc Proc
	role string
	conv string
	run  GrantRun
}

type runGrant struct {
	id                string
	run               GrantRun
	bound             bool
	profile           string
	requester, keeper Proc
	passwords         []string
	secrets           map[string]*GrantSecret
	members           []member
	lentTo            string
	lentApps          []string
	until             time.Time
	release           func() // ends keep-awake
}

// RunGrants holds at most one grant. It is an Authority and a Vault.
type RunGrants struct {
	Procs Procs
	// Awake keeps the machine awake until the returned function is called.
	Awake func() (release func())
	// MinThink is the fastest yes taken for a person's; zero is the default.
	MinThink time.Duration
	Now      func() time.Time
	OnEnd    func(why string)

	mu sync.Mutex
	g  *runGrant
}

// EnableRunGrants gives the broker run grants.
func EnableRunGrants(b *Broker, p Procs) *RunGrants {
	r := &RunGrants{Procs: p, Now: time.Now}
	r.OnEnd = func(why string) { _ = b.record(Caller{}, "grant_ended", map[string]string{"why": why}) }
	b.Runs, b.Vault = r, r
	b.Authorities = append(b.Authorities, r)
	return r
}

// endLocked drops the grant; why is recorded.
func (r *RunGrants) endLocked(why string) {
	g := r.g
	if g == nil {
		return
	}
	r.g = nil
	if g.release != nil {
		g.release()
	}
	if r.OnEnd != nil {
		r.OnEnd(why)
	}
}

// End drops the grant.
func (r *RunGrants) End(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.endLocked(why)
}

func (r *RunGrants) alive(p Proc) bool {
	chain := r.Procs.Chain(p.PID)
	return len(chain) > 0 && p.Stamp != "" && chain[0] == p
}

// liveLocked is the grant if it still stands.
func (r *RunGrants) liveLocked() *runGrant {
	switch {
	case r.g == nil:
	case r.Now().After(r.g.until):
		r.endLocked("the coder host stopped renewing it")
	case !r.alive(r.g.keeper):
		r.endLocked("the coder host is gone")
	}
	return r.g
}

// live reports a grant given to a run that has started.
func (r *RunGrants) live() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := r.liveLocked()
	return g != nil && g.bound
}

// Sweep ends a grant that no longer stands, so keep-awake ends with it.
func (r *RunGrants) Sweep() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.liveLocked()
}

// whoLocked is the enrolled turn the caller belongs to (the nearest one), and
// what it is in the grant: "boss", "lent", "member" or "".
func (r *RunGrants) whoLocked(c Caller) string {
	g := r.liveLocked()
	if g == nil {
		return ""
	}
	for _, p := range r.Procs.Chain(c.PID) {
		for _, m := range g.members {
			if m.proc != p || p.Stamp == "" {
				continue
			}
			switch {
			case !g.bound || m.run != g.run:
				return ""
			case m.role == RoleBoss:
				return "boss"
			case g.lentTo != "" && m.conv == g.lentTo:
				return "lent"
			}
			return "member"
		}
	}
	return ""
}

// holds says whether the caller has the grant for app.
func (r *RunGrants) holds(c Caller, app App) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.whoLocked(c) {
	case "boss":
		return true
	case "lent":
		return len(r.g.lentApps) == 0 || listed(r.g.lentApps, app)
	}
	return false
}

// Waiting says the caller is a turn of the run that has not been lent the
// desktop: it asks its boss, not the screen.
func (r *RunGrants) Waiting(c Caller) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.whoLocked(c) == "member"
}

// Access implements Authority.
func (r *RunGrants) Access(c Caller, app App) string {
	if r.holds(c, app) {
		return AccessUse
	}
	return AccessNone
}

// PreApproved implements Authority.
func (r *RunGrants) PreApproved(c Caller, app App) bool { return r.holds(c, app) }

// Opens implements Authority: terminals and browsers, and the password managers
// ticked at launch. Own and security windows are never opened (the broker does
// not even ask).
func (r *RunGrants) Opens(c Caller, app App, category string) bool {
	if !r.holds(c, app) {
		return false
	}
	switch category {
	case CategoryTerminal, CategoryBrowser:
		return true
	case CategoryPassword:
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.g != nil && listed(r.g.passwords, app)
	}
	return false
}

// Secret implements Vault: it counts each use.
func (r *RunGrants) Secret(_ context.Context, c Caller, app App, name string) (string, error) {
	if !r.holds(c, app) {
		return "", Errorf(CodeForbidden, "no grant")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.g == nil {
		return "", Errorf(CodeForbidden, "no grant")
	}
	s := r.g.secrets[name]
	if s == nil || s.Uses <= 0 {
		return "", Errorf(CodeForbidden, "not named at launch, or its uses are spent")
	}
	s.Uses--
	return s.Value, nil
}

// Info is the live grant as seen by caller, or nil.
func (r *RunGrants) Info(c Caller) *GrantInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.infoLocked(c)
}

func (r *RunGrants) infoLocked(c Caller) *GrantInfo {
	you := r.whoLocked(c)
	g := r.g
	if g == nil {
		return nil
	}
	info := &GrantInfo{ID: g.id, Run: g.run, Bound: g.bound, Keeper: g.keeper.PID, You: you, LentTo: g.lentTo, Passwords: g.passwords}
	for name := range g.secrets {
		info.Secrets = append(info.Secrets, name)
	}
	slices.Sort(info.Secrets)
	return info
}

// handle carries out every action but request (rungrant_request.go).
func (r *RunGrants) handle(c Caller, a GrantArgs) (*GrantInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := r.liveLocked()
	switch a.Action {
	case GrantStatus:
		return r.infoLocked(c), nil
	case GrantEnd:
		r.endLocked("ended: the run stopped, finished or is out of budget")
		return nil, nil
	}
	if g == nil {
		return nil, Errorf(CodeForbidden, "there is no desktop grant")
	}
	var from Proc
	if chain := r.Procs.Chain(c.PID); len(chain) > 0 {
		from = chain[0]
	}
	switch a.Action {
	case GrantBind:
		switch {
		case from != g.requester || a.ID != g.id || g.bound:
			return nil, Errorf(CodeForbidden, "only the command that asked for the grant binds it, once")
		case a.Run.Profile != g.profile || a.Run.Charter == "":
			return nil, Errorf(CodeInvalid, "the run is not of the profile the user was shown")
		}
		g.run, g.bound, g.until = a.Run, true, r.Now().Add(firstTTL)
		if r.Awake != nil {
			g.release = r.Awake()
		}
	case GrantEnroll, GrantRenew:
		if from != g.keeper {
			return nil, Errorf(CodeForbidden, "only the coder host named by the grant does that")
		}
		if a.Action == GrantRenew {
			if g.bound {
				g.until = r.Now().Add(renewTTL)
			}
			break
		}
		if err := r.enrollLocked(a); err != nil {
			return nil, err
		}
	case GrantLend, GrantReclaim:
		if r.whoLocked(c) != "boss" {
			return nil, Errorf(CodeForbidden, "only the run's boss lends the desktop")
		}
		if a.Action == GrantReclaim {
			g.lentTo, g.lentApps = "", nil
			break
		}
		if strings.TrimSpace(a.Conversation) == "" {
			return nil, Errorf(CodeInvalid, "name the child session to lend to")
		}
		g.lentTo, g.lentApps = a.Conversation, slices.Clone(a.Apps)
	default:
		return nil, Errorf(CodeInvalid, "unknown grant action %q", a.Action)
	}
	return r.infoLocked(c), nil
}

func (r *RunGrants) enrollLocked(a GrantArgs) error {
	chain := r.Procs.Chain(a.PID)
	if len(chain) == 0 || chain[0].Stamp == "" || (a.Role != RoleBoss && a.Role != RoleChild) {
		return Errorf(CodeInvalid, "enrol a live turn process as boss or child")
	}
	g := r.g
	g.members = slices.DeleteFunc(g.members, func(m member) bool { return m.proc.PID == a.PID || !r.alive(m.proc) })
	if len(g.members) >= maxMembers {
		return Errorf(CodeLimit, "too many turns at once")
	}
	g.members = append(g.members, member{proc: chain[0], role: a.Role, conv: a.Conversation, run: a.Run})
	return nil
}

func newGrantID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
