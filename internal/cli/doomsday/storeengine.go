package doomsday

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/secrets"
)

// StoreEngine is the Engine over the real store. Containment and Stop are the
// stop package's; until they are given, both fail closed (the mode refuses to
// start without a containment probe, and Stop reports it cannot run).
type StoreEngine struct {
	Store   store.Store
	DB      *sql.DB // optional: when set, RequireBinding/Enter also verify coder.box is off
	Profile string
	// ContainmentProbe is nil only when containment is available (stop package).
	ContainmentProbe func() error
	StopFn           func(ctx context.Context) (StopOutcome, error)
	// AfterEnter runs once the run is recorded (the stop package's per-run secret). A failure is reported with
	// the run id: the run exists and `doomsday stop` still stops it (its marker is then unsigned).
	AfterEnter func(ctx context.Context, generation int64) error
	// BeforeStart runs before a charter is entered: it revisits what a dead host left (merge members, note 13.3).
	// An error refuses the start.
	BeforeStart func(ctx context.Context) error
	// Binding says whether security.peercred_binding is on. A run needs bound turns: nil, an error and false all
	// refuse the start.
	Binding func(ctx context.Context) (bool, error)
	// StaleHostRestart stops an idle stale coder host so a current one starts, or says why it cannot (busy, identity not verifiable,
	// the stop failed). Only `start` calls it, after Binding answered StaleHost; Binding and the availability probe never restart.
	// Nil: a stale host refuses the start.
	StaleHostRestart func(ctx context.Context) error
	// UnboundReason is non-empty when binding is off because this machine cannot run the binding service: the run then starts
	// without binding (with a warning and an audit row) instead of being refused. Nil: binding off always refuses.
	UnboundReason func(ctx context.Context) string
	// CreateUnit makes the run's containment unit and records it durably, after the charter is validated and
	// before the store records the run: no unit, no run (note 13.2 section 4). The discard it returns stops the
	// unit again if the store then refuses the entry. Nil refuses the start: there is no mode without containment.
	CreateUnit func(ctx context.Context, generation int64) (discard func(context.Context) error, err error)
	// BeginEntry runs before the unit is created: the witness exists and the outside memories (counter, witness,
	// anchor) agree the generation is new (note 13.5 section 5). An error refuses the start, nothing created.
	BeginEntry func(ctx context.Context, generation int64) error
	// Anchored runs once the run is recorded: the anchor in the OS secret store and the generation counter (note 13.5
	// section 5). bound false carries why rollback detection is weaker; an error is reported with the run id.
	Anchored func(ctx context.Context, generation int64) (bound bool, why string, err error)
	// HeadAnchor compares the audit head the control room reads with the witness. Nil: the head is never anchored.
	HeadAnchor HeadAnchorFunc
	// HostChecked says whether the generation's finish passed the host's check, so the host carries it on by itself
	// (Wiring.hostCheckedFinish). Nil: no finish reads as the host's.
	HostChecked func(ctx context.Context, generation int64) bool
	// Boss records which top-level lead mission is the run's boss (Wiring.DesignateBoss). Nil: no boss can be named.
	Boss func(ctx context.Context, session int64, entry Entry) error
	// BossCheck says whether a session may be named the run's boss, before the run exists (Wiring.checkBoss). Nil: no boss can be named.
	BossCheck func(ctx context.Context, session int64) error
	// AfterStopFn ends the run's sessions and writes the chat message once a stop is proven. Nil: nothing hangs on a stop.
	AfterStopFn func(ctx context.Context, o StopOutcome, verdict string, at time.Time) AfterReport
	// RepairStopFn finishes the sessions and message of the last stop when a stop finds no open run. Nil: nothing to repair.
	RepairStopFn func(ctx context.Context, at time.Time) ([]string, RepairStatus)
}

// CheckBoss is BossChecker.
func (e *StoreEngine) CheckBoss(ctx context.Context, session int64) error {
	if e.BossCheck == nil {
		return errors.New("this install cannot name a boss")
	}
	return e.BossCheck(ctx, session)
}

// RepairStop is StopRepairer.
func (e *StoreEngine) RepairStop(ctx context.Context, at time.Time) ([]string, RepairStatus) {
	if e.RepairStopFn == nil {
		return nil, RepairNothing
	}
	return e.RepairStopFn(ctx, at)
}

// AfterStop is AfterStopper.
func (e *StoreEngine) AfterStop(ctx context.Context, o StopOutcome, verdict string, at time.Time) AfterReport {
	if e.AfterStopFn == nil {
		return AfterReport{}
	}
	return e.AfterStopFn(ctx, o, verdict, at)
}

// BindBoss records the boss session of a started run: only the operator's `start --boss-session` calls it.
func (e *StoreEngine) BindBoss(ctx context.Context, session int64, entry Entry) error {
	if e.Boss == nil {
		return errors.New("no boss can be recorded on this install")
	}
	return e.Boss(ctx, session, entry)
}

var errNoUnit = errors.New("no containment unit creator is wired, so the run's processes could not be contained")

var errNoProbe = errors.New("no containment probe is wired, so containment cannot be shown to be available")

// ErrBindingOff is why a run does not start while peer-credential binding is off ("no run without binding").
var ErrBindingOff = errors.New("no run without binding: peer-credential binding is off, and an open-ended run needs every turn's tokens bound to its process; switch it on first (coder set --peercred-binding on)")

// UnsupportedHere is returned by a Binding func for an OS where the mode cannot run at all; RequireBinding passes its text
// through unchanged.
type UnsupportedHere string

func (u UnsupportedHere) Error() string { return string(u) }

// StaleHost is returned by a Binding func when the running coder host is older than this program. It is a refusal like
// UnsupportedHere (the text is shown unchanged, the availability probe only reports it), but `start` may first try
// RestartStaleHost and ask again.
type StaleHost string

func (s StaleHost) Error() string { return string(s) }

// HostRestarter is an Engine that can restart an idle stale coder host (`start` asks it after a StaleHost refusal).
type HostRestarter interface {
	RestartStaleHost(ctx context.Context) error
}

// RestartStaleHost is StaleHostRestart; without one the stale host stays a refusal.
func (e *StoreEngine) RestartStaleHost(ctx context.Context) error {
	if e.StaleHostRestart == nil {
		return errors.New("the stale coder host cannot be restarted from here")
	}
	return e.StaleHostRestart(ctx)
}

// RequireBinding is nil only when binding is on (or unbound-allowed) and coder.box is off.
// The start asks it before the charter is shown and again in Enter.
func (e *StoreEngine) RequireBinding(ctx context.Context) error {
	if err := e.requireBoxOff(ctx); err != nil {
		return err
	}
	_, err := e.bindingDecision(ctx)
	return err
}

// requireBoxOff refuses starting an open-ended run while coder.box is on: a
// boss turn runs with full access + dynamic org, which coder.box refuses.
func (e *StoreEngine) requireBoxOff(ctx context.Context) error {
	if e.DB == nil {
		return nil
	}
	var raw string
	err := e.DB.QueryRowContext(ctx, `SELECT config_data FROM configs WHERE name = 'coder_mode'`).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
			return nil
		}
		return fmt.Errorf("reading coder.box setting: %w", err)
	}
	var cfg struct {
		Box string `json:"box"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil
	}
	if cfg.Box != "" && cfg.Box != "off" {
		return fmt.Errorf("the sandbox (coder.box=%s) is on: turn the sandbox off (coder set --box off) to start an open-ended run", cfg.Box)
	}
	return nil
}

// bindingDecision reads the binding state ONCE and says whether a run entered now goes unbound ("" bound; else the reason).
func (e *StoreEngine) bindingDecision(ctx context.Context) (unbound string, err error) {
	if e.Binding == nil {
		return "", fmt.Errorf("no run without binding: whether peer-credential binding is on is not known on this install")
	}
	on, err := e.Binding(ctx)
	var un UnsupportedHere
	var stale StaleHost
	if errors.As(err, &un) || errors.As(err, &stale) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("no run without binding: whether peer-credential binding is on cannot be read: %w", err)
	}
	if on {
		return "", nil
	}
	if e.UnboundReason != nil {
		if r := e.UnboundReason(ctx); r != "" {
			return r, nil
		}
	}
	return "", ErrBindingOff
}

// UnboundWarning is "running without peer-credential binding: <reason>" when binding is off because this machine cannot run the
// service (the run then starts anyway), "" otherwise.
func (e *StoreEngine) UnboundWarning(ctx context.Context) string {
	if e.UnboundReason == nil {
		return ""
	}
	if r := e.UnboundReason(ctx); r != "" {
		return "running without peer-credential binding: " + r
	}
	return ""
}

// KindRunUnbound is the audit row (one line in the run's feed) that a run started without peer-credential binding.
const KindRunUnbound = store.KindRunUnbound

func (e *StoreEngine) Containment() error {
	if e.ContainmentProbe == nil {
		return errNoProbe
	}
	return e.ContainmentProbe()
}

// Canonical builds the store's charter for the next generation, validates it
// there and returns its canonical bytes' hash.
func (e *StoreEngine) Canonical(ctx context.Context, c Charter) (Canon, error) {
	gen, err := e.Store.NextGeneration(ctx, e.Profile)
	if err != nil {
		return Canon{}, err
	}
	sc := toStore(c, e.Profile, gen)
	if err := sc.Validate(); err != nil {
		return Canon{}, err
	}
	h := sc.Hash()
	return Canon{Bytes: sc.Canonical(), Hash: hex.EncodeToString(h[:]), Handle: sc}, nil
}

// Enter hands the store the charter and the hash the operator confirmed; the
// store re-hashes inside its transaction and refuses a difference.
func (e *StoreEngine) Enter(ctx context.Context, canon Canon, expectedHash string, ack Ack) (Entry, error) {
	sc, ok := canon.Handle.(store.Charter)
	if !ok {
		return Entry{}, errors.New("the charter was not prepared by this engine")
	}
	raw, err := hex.DecodeString(expectedHash)
	if err != nil || len(raw) != 32 {
		return Entry{}, errors.New("the confirmed hash is not a full SHA-256")
	}
	var confirmed [32]byte
	copy(confirmed[:], raw)
	if err := e.requireBoxOff(ctx); err != nil {
		return Entry{}, err
	}
	unboundReason, err := e.bindingDecision(ctx) // read once: the entry's audit row and warning follow this answer, not a later read
	if err != nil {
		return Entry{}, err
	}
	if ack.Expect != "" {
		actual := "bound"
		if unboundReason != "" {
			actual = "unbound"
		}
		if ack.Expect != actual {
			return Entry{}, fmt.Errorf("%w (the confirmation showed a %s start and this machine now gives a %s one); nothing was started", ErrModeChanged, ack.Expect, actual)
		}
	}
	// The probe is part of the entry itself, not of the CLI verb: no starter can skip it. It also builds the witness
	// (the pinned connection), and runs before anything is created.
	if err := e.Containment(); err != nil {
		return Entry{}, fmt.Errorf("the entry is refused, containment is not available: %w", err)
	}
	if e.BeforeStart != nil {
		if err := e.BeforeStart(ctx); err != nil {
			return Entry{}, fmt.Errorf("a begun merge of an earlier run could not be revisited, so nothing was started: %w", err)
		}
	}
	if e.CreateUnit == nil {
		return Entry{}, errNoUnit
	}
	if e.BeginEntry != nil {
		if err := e.BeginEntry(ctx, sc.Generation); err != nil {
			return Entry{}, fmt.Errorf("the entry is refused before anything was created: %w", err)
		}
	}
	discard, err := e.CreateUnit(ctx, sc.Generation)
	if err != nil {
		return Entry{}, fmt.Errorf("the containment unit could not be created, so nothing was started: %w", err)
	}
	enterCtx := ctx
	if unboundReason != "" {
		enterCtx = store.WithUnboundStart(ctx, unboundReason) // the run.unbound row is written in the entry's own transaction
	}
	run, err := e.Store.Enter(enterCtx, sc, confirmed, "ack:"+ack.Kind)
	if errors.Is(err, store.ErrCommitUnknown) {
		// The commit reported an error, so the run may exist. Read it: found, it is this entry's run and the entry goes on; not
		// there, the entry was refused; unreadable, the outcome is unknown and nothing is torn down (the unit stays).
		got, gerr := e.Store.GetRun(ctx, sc.Profile, sc.Generation)
		switch {
		case gerr == nil && got.CharterID == sc.ID():
			run, err = got, nil
		case gerr == nil:
			err = fmt.Errorf("another run holds the profile (the entry's own was not recorded): %w", err) // refused below
		case errors.Is(gerr, sql.ErrNoRows):
			// no run row: refused below
		default:
			return Entry{}, unknownEntry(fmt.Errorf("the run may have started but the outcome of its commit could not be read (run `doomsday stop` if it is running): %v: %w", gerr, err))
		}
	}
	if err != nil {
		if derr := discard(ctx); derr != nil {
			err = fmt.Errorf("%w (and the unit created for it could not be removed: %v)", err, derr)
		}
		return Entry{}, err
	}
	// The audit row is the stream's own record that a script, not a person, may have supplied the lift.
	if _, err := e.Store.AppendAudit(ctx, run.Profile, run.Generation, "start", fmt.Sprintf("ack=%s lines=%d", ack.Kind, ack.Lines)); err != nil {
		return Entry{}, recorded(fmt.Errorf("the run started but its audit record failed: %w", err))
	}
	warning := ""
	if unboundReason != "" {
		warning = "running without peer-credential binding: " + unboundReason
	}
	if e.AfterEnter != nil {
		if err := e.AfterEnter(ctx, run.Generation); err != nil {
			return Entry{}, recorded(fmt.Errorf("run %s/%d started but its stop secret could not be created (run `doomsday stop`): %w", run.Profile, run.Generation, err))
		}
	}
	ent := Entry{RunID: fmt.Sprintf("%s/%d", run.Profile, run.Generation), CharterID: run.CharterID, Hash: canon.Hash, Generation: run.Generation, Warning: warning}
	if e.Anchored != nil {
		bound, why, err := e.Anchored(ctx, run.Generation)
		if err != nil {
			return Entry{}, recorded(fmt.Errorf("run %s started but its anchor and generation counter could not be recorded (run `doomsday stop`): %w", ent.RunID, err))
		}
		ent.AnchorBound, ent.AnchorNote = bound, why
	}
	return ent, nil
}

func (e *StoreEngine) Stop(ctx context.Context) (StopOutcome, error) {
	if e.StopFn == nil {
		return StopOutcome{}, errors.New("stop is not wired on this install; nothing was stopped")
	}
	return e.StopFn(ctx)
}

// Status reads the latest generation of the profile.
func (e *StoreEngine) Status(ctx context.Context) (Status, error) {
	next, err := e.Store.NextGeneration(ctx, e.Profile)
	if err != nil {
		return Status{}, err
	}
	if next <= 1 {
		return Status{}, nil
	}
	gen := next - 1
	run, err := e.Store.GetRun(ctx, e.Profile, gen)
	if err != nil {
		return Status{}, err
	}
	sc, err := e.Store.LoadCharter(ctx, e.Profile, gen)
	if err != nil {
		return Status{}, err
	}
	members, err := e.Store.LiveMembers(ctx, e.Profile, gen)
	if err != nil {
		return Status{}, err
	}
	h := sc.Hash()
	var fin, finReason string
	var finRound int64
	if v, ok := e.Store.(finishView); ok {
		if fin, finReason, finRound, err = FinishStatus(ctx, v, e.Profile, run); err != nil {
			return Status{}, fmt.Errorf("the finish of generation %d cannot be read: %w", gen, err)
		}
	}
	var head store.AuditHead
	if r, ok := e.Store.(store.AuditHeadReader); ok {
		if head, err = r.AuditHead(ctx, e.Profile, gen); err != nil {
			return Status{}, fmt.Errorf("the audit chain of generation %d does not verify: %w", gen, err)
		}
	}
	return Status{AuditSeq: head.Seq, AuditHead: hex.EncodeToString(head.MAC[:min(len(head.MAC), 8)]), Active: run.State != store.StateQuiescent, RunID: fmt.Sprintf("%s/%d", e.Profile, gen), CharterID: run.CharterID,
		Hash: hex.EncodeToString(h[:]), State: string(run.State), Generation: gen, Lines: sc.Lines, Members: len(members),
		Finish: fin, FinishReason: finReason, FinishRound: finRound}, nil
}

func toStore(c Charter, profile string, gen int64) store.Charter {
	sc := store.Charter{
		Profile: profile, Generation: gen, Goal: c.Goal,
		Limits: store.Limits{TreeDepth: c.Limits.TreeDepth, LivePerTree: c.Limits.LivePerTree, SpawnRate: c.Limits.SpawnRate,
			OpenSessions: c.Limits.OpenSessions, MaxConcurrent: c.Limits.MaxConcurrent, MaxTotal: c.Limits.MaxTotal,
			BudgetMicro: c.Limits.BudgetMicro, NoCeiling: c.Limits.NoCeiling,
			QueueMaxRows: c.Limits.QueueMaxRows, QueueMaxBytes: c.Limits.QueueMaxBytes, SafeMinConcurrent: c.Limits.SafeMinConcurrent},
		BossPin:     store.Pin{Provider: c.Pins.Boss.Provider, Model: c.Pins.Boss.Model, Version: c.Pins.Boss.Version, PurposePolicy: c.Pins.Judging},
		VerifierPin: store.Pin{Provider: c.Pins.Verifier.Provider, Model: c.Pins.Verifier.Model, Version: c.Pins.Verifier.Version, PurposePolicy: c.Pins.Judging},
	}
	for _, l := range c.Lines {
		sc.Lines = append(sc.Lines, string(l))
	}
	for _, k := range c.Criteria {
		if k.Kind == "command" {
			sc.Criteria = append(sc.Criteria, store.Criterion{Kind: "command", Spec: k.Command, Expected: k.Expected})
		} else {
			sc.Criteria = append(sc.Criteria, store.Criterion{Kind: "rubric", Spec: k.Text})
		}
	}
	if c.PerAsk.AutoApproves() {
		sc.PerAsk = store.PerAsk{Declared: true, SpendMicro: c.PerAsk.SpendMicro, Tasks: c.PerAsk.Tasks, Access: c.PerAsk.Access, Depth: c.PerAsk.Depth,
			RunSpendMicro: c.PerAsk.RunSpendMicro, RunTasks: c.PerAsk.RunTasks, AnswerClasses: slices.Clone(c.PerAsk.AnswerClasses)}
	}
	return sc
}

// VaultKeyer derives the store's MAC keys from the profile's vault data key
// (secrets.DeriveKeyIfExists: it never creates a key, so a profile without one
// fails closed).
type VaultKeyer struct {
	DB      *sql.DB
	Profile string
}

// keyTTL bounds how long a derived key is reused in this process. Deriving it reads the OS keyring (a `security` process
// on macOS, about 25 ms), and the witness checks every record of a generation on each admission, so without it a turn
// start made hundreds of reads and outlasted the bound child's wait for its credentials. Only a success is kept: a
// profile without a key still fails closed on every call.
const keyTTL = 5 * time.Minute

// deriveKey is the vault derivation (a seam for the test of the cache).
var deriveKey = secrets.DeriveKeyIfExists

type cachedKey struct {
	key []byte
	at  time.Time
}

var (
	keyCacheMu sync.Mutex
	keyCache   = map[string]cachedKey{}
)

func (k VaultKeyer) derive() ([]byte, error) {
	id := fmt.Sprintf("%p/%s", k.DB, k.Profile)
	keyCacheMu.Lock()
	c, ok := keyCache[id]
	keyCacheMu.Unlock()
	if ok && time.Since(c.at) < keyTTL {
		return c.key, nil
	}
	key, err := deriveKey(context.Background(), k.DB, k.Profile, "doomsday/mac")
	if err != nil {
		return nil, err
	}
	keyCacheMu.Lock()
	keyCache[id] = cachedKey{key: key, at: time.Now()}
	keyCacheMu.Unlock()
	return key, nil
}

func (k VaultKeyer) MAC(domain string, parts ...[]byte) ([]byte, error) {
	key, err := k.derive()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrUnverifiable, err)
	}
	return store.NewHMACKeyer(key).MAC(domain, parts...)
}

// ErrRunRecorded marks an Enter failure that happened AFTER this call recorded the run: the run exists and is this call's. A
// failure without it happened before the record (a refusal), so a run that exists then is somebody else's.
var ErrRunRecorded = errors.New("the run was recorded by this entry")

type recordedErr struct{ err error }

func (r recordedErr) Error() string      { return r.err.Error() }
func (r recordedErr) Unwrap() error      { return r.err }
func (recordedErr) Is(target error) bool { return target == ErrRunRecorded }

func recorded(err error) error { return recordedErr{err} }

// ErrEntryUnknown marks an Enter failure whose effect on the run is unknown (the commit's outcome could not be read): the run may
// exist, nothing was torn down, and a caller that made anything for the run keeps it.
var ErrEntryUnknown = errors.New("the outcome of the entry is unknown")

type unknownErr struct{ err error }

func (u unknownErr) Error() string { return u.err.Error() }
func (u unknownErr) Unwrap() error { return u.err }
func (unknownErr) Is(t error) bool { return t == ErrEntryUnknown }

func unknownEntry(err error) error { return unknownErr{err} }
