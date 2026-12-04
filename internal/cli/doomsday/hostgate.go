package doomsday

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/stop"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/dynorg"
)

// HostGate is the coder host's dispatch gate in an engine built with the mode. It is a coderhost.DispatchGate that
// looks at the profile's open run on every dispatch:
//
//   - no open run: the call is made plainly, exactly as a host without the mode does it;
//   - an open run that is running (and whose stop marker is absent): the dispatch takes a ticket from the
//     generation's stop.Gate (admit, fence, register);
//   - an open run that is stop-requested or later, a stop marker, or a run state that cannot be read: the gate of
//     that generation is sealed and the dispatch is refused with coderhost.ErrDispatchRefused, nothing started.
//
// The host is a different process from `doomsday stop`, so Stop reaches this gate through the marker and the
// database intent, which are read on every dispatch; there is no in-process call to rely on.
type HostGate struct {
	// Store is the sequenced store (Wiring.Chained): the tickets' audit rows and the merge members go through the witness.
	Store   hostStore
	Profile string
	RunDir  stop.RunDir
	Clock   stop.Clock
	// Fresh is the freshness check of one admission (Wiring.Fresh): it runs on every dispatch while a run is open, and a
	// failure refuses the dispatch (and seals the generation unless it is only a hold). Nil refuses every dispatch
	// while a run is open: a gate without a witness never admits.
	Fresh func(ctx context.Context, gen int64) error
	// Kernel is the cgroup seam the merge's git commands are placed through (stop.LinuxKernel); nil refuses every
	// merge while a run is open (it could not be placed in the unit).
	Kernel stop.Kernel
	// Journal is the merge journal (MergeFor); nil refuses every merge while a run is open.
	Journal dynorg.MergeJournal
	// BindingOn says whether security.peercred_binding is on. A run needs bound turns ("no run without binding"): nil, an
	// error and false all refuse a turn start while a run is open.
	BindingOn func() (bool, error)
	// UnboundRun says whether the run of this generation STARTED unbound (its run.unbound audit row exists): only such a run's unbound
	// turns are allowed, whatever the machine check says later, so a run that started bound can never go unbound mid-run and a run
	// that started unbound keeps going. Nil or an unreadable answer: an unbound turn is refused.
	UnboundRun func(ctx context.Context, profile string, generation int64) bool
	// HostLock takes the run directory's host lock (Q8: one host per database); nil is stop.AcquireHost. It is taken when
	// the first gate of a run is made and held until the process ends, so a Stop or a merge recovery that can take it knows
	// no host is alive.
	HostLock func(stop.RunDir) (func(), error)
	// Exit is the crash-only exit of a start call that never returns (stop.EnforceHung); nil is os.Exit(70) after a line on
	// stderr.
	Exit func(starters []uint64)
	// Tick is the marker poll interval (stop.HostWatcher); zero is 250 ms.
	Tick time.Duration
	// Anchors starts the service that makes a run's process group in this host's session (stop.ServeAnchors on macOS, which
	// leaves a socket in the run directory; nothing elsewhere). Production wires it; nil starts nothing, so a gate built
	// without it leaves the run directory untouched.
	Anchors func(context.Context, stop.RunDir) error
	// InstallHooks puts Hooks on the host's launchers (chat.InstallRunHooks in production). Install reports its absence.
	InstallHooks func(st *coderhost.Store, h *coderhost.Host, hk Hooks) error

	// UnitEnded says whether the end line of a unit is in the witness (Wiring.UnitEnded); nil means the host never learns of an end and
	// lets go of its held leaders only at shutdown (ReleaseAllHolds). ReleaseHolds lets go of the leaders the host holds for a unit (nil:
	// stop.ReleaseUnitHolds). HoldPoll is how often the end is looked for (zero: a second).
	UnitEnded    func(gen, unit uint64) (bool, error)
	ReleaseHolds func(unit uint64)
	HoldPoll     time.Duration

	// Activity is the record of whether this process has seen a run (see RunActivity); share one with the governor and the
	// strategy loop. Nil is a private one.
	Activity *RunActivity

	// ForeignOpenRuns counts the open-ended runs of a profile the gate does not govern (OpenRunCount in production: a
	// keyless count, since that profile's rows verify under its own key). Nil cannot count, so every turn of another
	// profile is refused (hostgate_foreign.go).
	ForeignOpenRuns func(ctx context.Context, profile string) (int, error)
	// DBFlag is the --db-path flag (with its trailing space) the commands in a refusal need, "" for the default database.
	DBFlag string

	mu       sync.Mutex
	lockHeld bool
	gates    map[int64]*stop.Gate
	merges   map[int64]*dynorg.DoomsdayMerge
	hooked   bool                    // the launcher asks BeforeRelease: a turn's ticket is taken there, not around Start
	released map[string]*releaseCall // turn ids that hold, or are taking, their ticket

	holdMu    sync.Mutex
	holdWatch map[uint64]context.CancelFunc // unit id -> stops the watch for its end (see adopt.go)
	started   map[string]int64              // conversation -> generation of the run Place/Adopt saw at the start (see noteStart)
	holdsDone bool                          // ReleaseAllHolds ran: no new watch starts
}

// hostStore is what the gate needs of the store: the run listing and the chained writes.
type hostStore interface {
	store.Store
	OpenRuns(ctx context.Context, profile string) ([]store.Run, error)
}

var _ coderhost.DispatchGate = (*HostGate)(nil)

// Install puts the gate on the coder host: the store's own dispatches (spawn, token mint) and the launcher's turn
// starts. Call it once, on the host being built, before it runs.
//
// The hooks go on the launchers first (the run stamp and the release check, where a turn's ticket is taken), then the
// launcher is wrapped (the bound-mode refusal before Start). When the hooks cannot be installed the error is returned and
// the gate still stands, with the ticket taken around Start instead: the host never runs ungated because of it.
func (g *HostGate) Install(st *coderhost.Store, h *coderhost.Host) error {
	st.SetDispatchGate(g)
	// On macOS the run's process group is made here, in the host's session (a turn can only join a group of its own session).
	// A service that cannot start only means no run can start: nothing is placed without it.
	if g.Anchors != nil {
		if err := g.Anchors(context.Background(), g.RunDir); err != nil {
			fmt.Fprintf(os.Stderr, "doomsday: the process-group service did not start (an open-ended run cannot start until it does): %v\n", err)
		}
	}
	err := errors.New("no hook installer is wired")
	if g.InstallHooks != nil {
		err = g.InstallHooks(st, h, Hooks{RunStamp: g.RunStamp, BeforeRelease: g.BeforeRelease, Place: g.PlaceRelease, PlaceRequired: g.PlaceRequired, Adopt: g.Adopt})
	}
	g.mu.Lock()
	g.hooked = err == nil
	g.mu.Unlock()
	h.L = coderhost.WrapLauncher(h.L, g)
	return err
}

// current returns the gate of the profile's open run, or nil when no run is open. A refusal error means the
// dispatch must not happen.
func (g *HostGate) current(ctx context.Context) (*stop.Gate, error) {
	gate, _, err := g.currentRun(ctx)
	return gate, err
}

// currentRun is current with the run the gate belongs to.
func (g *HostGate) currentRun(ctx context.Context) (gate *stop.Gate, r store.Run, err error) {
	runs, err := g.Store.OpenRuns(ctx, g.Profile)
	if g.activity().failOpen(runs, err, g.RunDir, g.Store, g.Profile) {
		return nil, r, nil // the run table cannot be listed and no run is known: the call is made plainly, as without the mode
	}
	if err != nil {
		return nil, r, fmt.Errorf("%w: the run state cannot be read: %v", coderhost.ErrDispatchRefused, err)
	}
	if len(runs) == 0 {
		return nil, r, nil
	}
	r = runs[0]
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gates == nil {
		g.gates = map[int64]*stop.Gate{}
	}
	gate = g.gates[r.Generation]
	if gate == nil {
		clk := g.Clock
		if clk == nil {
			clk = stop.SystemClock{}
		}
		gate = stop.NewGate(stop.GateConfig{Generation: uint64(r.Generation), Reg: auditRegistry{g.Store, g.Profile, r.Generation}, Clock: clk})
		// The gate is made reachable by a Stop from another process before it is used: the host lock, the emergency socket
		// and the marker watcher. One that cannot be set up refuses the dispatch, so no run proceeds with a gate nobody can close.
		if err := g.reachLocked(gate, r, clk); err != nil {
			return nil, r, fmt.Errorf("%w: %v", coderhost.ErrDispatchRefused, err)
		}
		g.gates[r.Generation] = gate
	}
	if r.State != store.StateRunning || g.RunDir.ReadMarker(uint64(r.Generation), r.CharterID).Stops() {
		gate.Seal()
	}
	if g.lockHeld { // the host lock must still be the file at its name, or a second host could be running
		if err := stop.VerifyHostLock(g.RunDir); err != nil {
			gate.Seal()
			return gate, r, fmt.Errorf("%w: %v", coderhost.ErrDispatchRefused, err)
		}
	}
	if err := g.fresh(ctx, r.Generation); err != nil {
		var fe *stop.FreshnessError
		if !errors.As(err, &fe) || !fe.Hold {
			gate.Seal() // no work for a generation whose witness fails; Stop is exempt and acts without the database
		}
		return gate, r, fmt.Errorf("%w: %v", coderhost.ErrDispatchRefused, err)
	}
	return gate, r, nil
}

func (g *HostGate) activity() *RunActivity {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Activity == nil {
		g.Activity = &RunActivity{}
	}
	return g.Activity
}

func (g *HostGate) fresh(ctx context.Context, gen int64) error {
	if g.Fresh == nil {
		return errors.New("no witness is wired, so freshness cannot be proven")
	}
	return g.Fresh(ctx, gen)
}

// Hand implements coderhost.DispatchGate.
func (g *HostGate) Hand(p coderhost.DispatchPoint, fn func(ctx context.Context) error) error {
	gate, err := g.current(context.Background())
	if err != nil {
		return err
	}
	if gate == nil {
		return fn(context.Background())
	}
	return coderhost.StopGate{G: gate}.Hand(p, fn)
}

// Start implements coderhost.DispatchGate.
func (g *HostGate) Start(p coderhost.DispatchPoint, create func() (coderhost.StartedProc, error)) error {
	gate, run, err := g.currentRun(context.Background())
	if err != nil {
		return err
	}
	if gate == nil {
		_, err := create()
		return err
	}
	if p == coderhost.PointTurnStart {
		if err := g.requireBound(run.Generation); err != nil { // before Start: a turn that is not bound never gets a process
			return err
		}
		g.mu.Lock()
		hooked := g.hooked
		g.mu.Unlock()
		if hooked && !gate.Sealed() { // the launcher asks BeforeRelease, which takes the ticket; a sealed gate refuses below
			_, err := create()
			return err
		}
	}
	return coderhost.StopGate{G: gate}.Start(p, create)
}

// auditRegistry records the tickets of one generation in its MAC-chained audit stream. A ticket is not a member
// row: a turn's process is held by the containment unit, and a member row would need the launcher to release it
// when the turn ends, which this change does not wire.
type auditRegistry struct {
	st  store.Store
	pro string
	gen int64
}

func (r auditRegistry) append(kind, payload string) error {
	var err error
	for i := 0; i < 5; i++ { // two writers can race for the same seq; the loser retries
		if _, err = r.st.AppendAudit(context.Background(), r.pro, r.gen, kind, payload); err == nil {
			return nil
		}
	}
	return err
}

func (r auditRegistry) RecordStarted(t stop.TicketInfo, handle string) error {
	return r.append("ticket.started", fmt.Sprintf("%d %s %s", t.ID, t.Op, handle))
}

func (r auditRegistry) RecordAborted(t stop.TicketInfo, approvalID string) error {
	if approvalID != "" {
		return r.append("aborted-after-consume", fmt.Sprintf("%d %s approval=%s", t.ID, t.Op, approvalID))
	}
	return r.append("ticket.aborted", fmt.Sprintf("%d %s", t.ID, t.Op))
}

func (r auditRegistry) RecordUnknown(t stop.TicketInfo) error {
	return r.append("ticket.unknown", fmt.Sprintf("%d %s", t.ID, t.Op))
}
