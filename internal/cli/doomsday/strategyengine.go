package doomsday

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/stop"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/epoch"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/judge"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/sstore"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/types"
	"github.com/monoes/mono-agent/internal/missionpursuit"
	"github.com/monoes/mono-agent/internal/missionpursuit/judgecost"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The production construction of the strategy layer over a wiring. Nothing here starts anything by itself: the host is
// ticked by the engine's loop (cmd/monoagentcli), and the operations are taken by the boss tools of the MCP server. With
// no run open, a tick reads one query and does nothing.

// witnessSeq is sstore.Sequencer over the profile's sequencer. A strategy write is an ordinary transition: it is never
// an ending one and never ends a generation, whatever the caller asks.
type witnessSeq struct{ s *stop.Sequencer }

func (w witnessSeq) SequenceRows(ctx context.Context, gen int64, kind string, rows int, fn func(context.Context) error) error {
	return w.s.SequenceRows(ctx, gen, kind, false, false, rows, fn)
}

// WitnessSequencer adapts the stop package's sequencer for the strategy store.
func WitnessSequencer(s *stop.Sequencer) sstore.Sequencer { return witnessSeq{s: s} }

// runnerJudgeModel is judge.Model over the product's monomind runner (the same path as the finish verifier): one turn, no
// tools, the pinned model of the run's charter.
type runnerJudgeModel struct {
	pin       StrategyPin
	exec      func(ctx context.Context, opts monomind.ExecOptions, onEvent func(monomind.Event)) (*monomind.TurnResult, error)
	workspace func() (string, error)
	timeout   time.Duration
	budgetUSD float64
}

func (m runnerJudgeModel) Pin() string { return m.pin.String() }

func (m runnerJudgeModel) Complete(ctx context.Context, req judge.Request) ([]byte, error) {
	cwd, err := m.workspace()
	if err != nil {
		judgecost.Report(ctx, 0, true) // no turn was started: nothing was spent
		return nil, err
	}
	// The reply is bounded while it streams: past the cap the turn is cancelled, so an oversized answer is never held
	// whole. The cap is the judgment's own (judge.ReadReply applies it to what is left).
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var seen int
	over := false
	res, err := m.exec(ctx, monomind.ExecOptions{
		Runtime: m.pin.Provider, Model: m.pin.Model, Prompt: req.User, SystemPrompt: req.System,
		Cwd: cwd, Timeout: m.timeout, BudgetUSD: m.budgetUSD, MaxTurns: 1, Sandbox: monomind.TurnSandboxMode,
	}, func(ev monomind.Event) {
		if seen += len(ev.Text); seen > types.MaxJudgmentBytes && !over {
			over = true
			cancel()
		}
	})
	if res != nil && res.HasCostUSD {
		judgecost.Report(ctx, res.CostUSD, true)
	} else {
		judgecost.Report(ctx, 0, false) // a turn ran (or tried to) and the runtime said nothing: the run is charged the cap
	}
	if over {
		return nil, judge.ErrReplyTooLong
	}
	if err != nil {
		return nil, err
	}
	if res == nil || res.Err != nil || !res.SawDone || res.ExitCode != 0 {
		return nil, errors.New("the judging turn did not complete")
	}
	if len(res.ResultText) > types.MaxJudgmentBytes {
		return nil, judge.ErrReplyTooLong
	}
	return judge.ReadReply(strings.NewReader(res.ResultText))
}

// StrategyExtras are the seams a test replaces; the zero value is production.
type StrategyExtras struct {
	// JudgeExec is monomind.Exec; tests give a fake.
	JudgeExec func(ctx context.Context, opts monomind.ExecOptions, onEvent func(monomind.Event)) (*monomind.TurnResult, error)
	Clock     epoch.Clock
	// JudgeStopPoll is how often a judge call in flight looks whether its run is still running (0: judgeStopPoll).
	JudgeStopPoll time.Duration
	// Similar is the memory and knowledge lookup of the novelty gate. Nil is the production default today: no source is set up,
	// and the gate accepts at most types.MaxUncheckedNoSource unchecked proposals per epoch (#1818), still ledgered; the run's
	// own ledger and directions still refuse a repeated key.
	Similar SimilarFunc
}

// evidenceGap is the most often a growth of the run's evidence can start an epoch: agents can add artifact rows at will.
const evidenceGap = 30 * time.Minute

// bossEvidence is the new-evidence source of the strategy engine (#1818): the highest artifact id of the tasks of the run's boss
// session and the sessions below it, a change signal the host reads from its own rows. A growth is shown at most once per
// evidenceGap, the first sight is the baseline and a drop never lowers it; a run with no boss has none.
type bossEvidence struct {
	db      *sql.DB
	profile string
	runs    StrategyRunSource
	clock   epoch.Clock

	mu      sync.Mutex
	shown   int64
	shownAt time.Time
	seen    bool
}

func (b *bossEvidence) seq(ctx context.Context) (int64, error) {
	run, ok, err := b.runs.Current(ctx)
	if err != nil {
		return 0, err
	}
	var actual int64
	if ok && run.HasBoss {
		f, err := missionpursuit.ReadWorkFacts(ctx, b.db, b.profile, run.Boss)
		if err != nil {
			return 0, err
		}
		actual = f.EvidenceSeq
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	switch {
	case !b.seen:
		b.shown, b.shownAt, b.seen = actual, now, true
	case actual > b.shown && now.Sub(b.shownAt) >= evidenceGap:
		b.shown, b.shownAt = actual, now
	}
	return b.shown, nil
}

// StrategyDeps builds the dependencies of the strategy host over the wiring: the witnessed sequence, the store's strategy
// writer, the run source with its boss registry, and the judge on the runner. A wiring without a witness has no strategy
// layer (the error says why).
func (w Wiring) StrategyHostDeps(ctx context.Context, x StrategyExtras) (StrategyHostDeps, error) {
	if w.Witness == nil || w.DB == nil || w.Store == nil {
		return StrategyHostDeps{}, errors.New("strategy: the witness, the database and the store are required")
	}
	seq, err := w.Sequencer(ctx)
	if err != nil {
		return StrategyHostDeps{}, err
	}
	exec := x.JudgeExec
	if exec == nil {
		exec = monomind.Exec
	}
	clock := x.Clock
	if clock == nil {
		clock = epoch.RealClock{}
	}
	runs := StoreRunSource{Profile: w.Profile, Runs: w.Store, Bosses: BossSource{Wiring: w}, DB: w.DB}
	d := StrategyHostDeps{
		DB: w.DB, Keys: w.Witness.Keys, Audit: NewStoreTxAppender(w.Store), Seq: WitnessSequencer(seq), Profile: w.Profile,
		Runs:  runs,
		Clock: clock, Timeout: 3 * time.Minute,
		ModelFor: func(run StrategyRun) judge.Model {
			if run.Judge.String() == "" {
				return nil
			}
			inner := runnerJudgeModel{pin: run.Judge, exec: exec, timeout: 3 * time.Minute, budgetUSD: judgecost.PerCallCapUSD,
				workspace: func() (string, error) { return monomind.SandboxWorkspaceDir("doomsday-judge") }}
			return runBudgetJudge{inner: inner, db: w.DB, profile: w.Profile, run: run, poll: x.JudgeStopPoll}
		},
		// The judge may equal the boss (Q2), never the finish verifier.
		RefuseFor: func(run StrategyRun) func(string) bool {
			v := run.Verifier.String()
			return func(pin string) bool { return v == "" || pin == v }
		},
		SubjectChangedAt: w.subjectChangedAt,
		Similar:          x.Similar,
		Evidence:         (&bossEvidence{db: w.DB, profile: w.Profile, runs: runs, clock: clock}).seq,
	}
	return d, nil
}

// subjectChangedAt is the last change of the verified subject. While a run is running there is no freeze (a freeze row
// exists only after finish.begin has stopped the run), so the subject has not changed since the run began and the answer is
// the zero time. A generation that already has a freeze row answers "now": every judgment is then older than the subject,
// which makes the policy wait.
func (w Wiring) subjectChangedAt(ctx context.Context, gen int64) (time.Time, error) {
	return w.subjectChangedAtOn(w.DB)(ctx, gen)
}

// subjectChangedAtOn is subjectChangedAt over a given database handle (the read-only verbs open their own).
func (w Wiring) subjectChangedAtOn(db *sql.DB) func(ctx context.Context, gen int64) (time.Time, error) {
	return func(ctx context.Context, gen int64) (time.Time, error) {
		return subjectChanged(ctx, db, w.Profile, gen)
	}
}

func subjectChanged(ctx context.Context, db *sql.DB, profile string, gen int64) (time.Time, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind = 'finish.freeze'`, profile, gen).Scan(&n)
	if err != nil {
		return time.Time{}, err
	}
	if n > 0 {
		return time.Now(), nil
	}
	return time.Time{}, nil
}

// StrategyHost is the ticking host over the wiring. It holds no finish engine and calls none: all it can do about a finish
// is record the ready marker (strategyready.go); the boss's own finish.begin is the only way one starts.
func (w Wiring) StrategyHost(ctx context.Context, x StrategyExtras) (*StrategyHost, error) {
	d, err := w.StrategyHostDeps(ctx, x)
	if err != nil {
		return nil, err
	}
	return NewStrategyHost(d)
}

// StrategyReader is the read-only verbs' reader over the wiring's database. It needs no witness and writes nothing.
func (w Wiring) StrategyReader(db *sql.DB, keys sstore.Keyer) StrategyReader {
	r := NewStrategyReader(sstore.New(sstore.WrapDB(db), keys, nil), w.Store, w.Profile).(strategyReader)
	src := StoreRunSource{Profile: w.Profile, Runs: w.Store, Bosses: BossSource{Wiring: w}, DB: db}
	c := readyCalc{st: r.st, db: db, profile: w.Profile, now: w.clock().Now, subject: w.subjectChangedAtOn(db), runs: src}
	return r.withRuns(src).withReady(c)
}

// BossStrategy runs one session-callable strategy operation for the verified lead session of the profile (the boss tools'
// body). With no running run it is refused as ops.ErrNoCharter and nothing is written. The operation is taken by
// ops.StrategyOps, whose own allowlist (AllowedStrategy) is the only one it reads: finish.begin, strategy.epoch and every
// unknown name are refused there.
func (w Wiring) BossStrategy(ctx context.Context, session int64, op string, args json.RawMessage) (ops.StrategyResult, error) {
	return w.BossStrategyWith(ctx, StrategyExtras{}, session, op, args)
}

// BossStrategyWith is BossStrategy with the seams of the host replaced (tests).
func (w Wiring) BossStrategyWith(ctx context.Context, x StrategyExtras, session int64, op string, args json.RawMessage) (ops.StrategyResult, error) {
	o := w.Ops(nil)
	act, ok, err := o.Adapter.Active(ctx, w.Profile)
	if err != nil {
		return ops.StrategyResult{}, err
	}
	if !ok {
		return ops.StrategyResult{}, ops.ErrNoCharter
	}
	d, err := w.StrategyHostDeps(ctx, x)
	if err != nil {
		return ops.StrategyResult{}, err
	}
	h, err := NewStrategyOpsHost(d)
	if err != nil {
		return ops.StrategyResult{}, err
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ops.StrategyResult{}, fmt.Errorf("a call id cannot be made: %w", err)
	}
	so := &ops.StrategyOps{E: o.Enforcer, Sink: h.Sink()}
	return so.Handle(ctx, ops.StrategyRequest{Profile: w.Profile, CharterID: act.ID, Hash: act.Hash, Generation: act.Generation, Op: op,
		CallID: hex.EncodeToString(id[:]), Caller: ops.Caller{Session: session}, Addressed: session, Args: args})
}

// The strategy judge is part of the run's budget, like the boss and its sessions (tasks.RunBudget). Each call:
//   - starts only while the run's budget has something left, and is asked to stay under the lower of that and its own
//     per-call cap (judgecost.PerCallCapUSD);
//   - is charged to the boss session's spend when it ends, at the cost the runtime reported, else at the cap it ran under;
//   - ends when the run's generation stops running (Stop, a finish, any end), not only when the host process does.

// judgeStopPoll is how often a judge call in flight looks at its run's state.
const judgeStopPoll = 2 * time.Second

// errJudgeRunEnded is the cause of a judge call cancelled because its run stopped running.
var errJudgeRunEnded = errors.New("the run stopped running, so the judge call was cancelled")

// runBudgetJudge is the judge model of a run: the runner's model under the run's budget and the run's lifetime.
type runBudgetJudge struct {
	inner   runnerJudgeModel
	db      *sql.DB
	profile string
	run     StrategyRun
	poll    time.Duration
	logf    func(format string, args ...any) // nil: the standard logger
}

// The charge of a judge call is retried: a failed write (a busy database) must not leave the call's cost uncounted.
// judgeChargeTries attempts, judgeChargeBackoff before the second and doubling after, all within judgeChargeGrace of the
// call's end (the call's own context may already be cancelled by a Stop: the charge still runs, for that long).
var (
	judgeChargeTries   = 4
	judgeChargeBackoff = 250 * time.Millisecond
	judgeChargeGrace   = 10 * time.Second
)

// chargeJudge runs charge until it succeeds, judgeChargeTries times at most; every failure is logged with what (the amount
// and the session), and the last error is returned.
func chargeJudge(ctx context.Context, charge func(context.Context) error, logf func(string, ...any), what string) error {
	if logf == nil {
		logf = log.Printf
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), judgeChargeGrace)
	defer cancel()
	wait := judgeChargeBackoff
	for try := 1; ; try++ {
		err := charge(cctx)
		if err == nil {
			return nil
		}
		if try >= judgeChargeTries || cctx.Err() != nil {
			logf("doomsday strategy: the judge's call could not be charged (%s) after %d attempt(s): %v", what, try, err)
			return err
		}
		logf("doomsday strategy: charging the judge's call (%s) failed, retrying: %v", what, err)
		select {
		case <-cctx.Done():
		case <-time.After(wait):
		}
		wait *= 2
	}
}

func (m runBudgetJudge) Pin() string { return m.inner.Pin() }

func (m runBudgetJudge) Complete(ctx context.Context, req judge.Request) ([]byte, error) {
	if !m.run.HasBoss || m.run.Boss == 0 {
		return nil, errors.New("the run has no boss session to count the judge's calls on, so the judge was not called")
	}
	ts := tasks.NewStore(m.db)
	rb, ok, err := ts.RunBudgetOf(ctx, m.profile, m.run.Boss)
	if err != nil {
		return nil, fmt.Errorf("the run's budget could not be read, so the judge was not called: %w", err)
	}
	if !ok || rb.CharterID != m.run.CharterID || rb.Generation != m.run.Generation {
		return nil, errors.New("the boss session is not that of the open run, so the judge was not called")
	}
	capUSD := m.inner.budgetUSD
	if rb.Bounded() {
		if rb.Spent() {
			return nil, &tasks.RunBudgetError{RunBudget: rb}
		}
		capUSD = min(capUSD, rb.LeftUSD())
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stopWatch := m.watchRun(ctx, cancel)
	defer stopWatch()
	cost := capUSD // unknown is never free: a call that reports nothing is charged the cap it ran under
	ctx = judgecost.With(ctx, func(usd float64, known bool) {
		if known {
			cost = usd
		}
	})
	defer func() {
		if cost <= 0 {
			return
		}
		_ = chargeJudge(ctx, func(cctx context.Context) error {
			_, err := ts.AddSessionSpend(cctx, m.profile, m.run.Boss, cost, "the strategy judge's call", bossActor)
			return err
		}, m.logf, fmt.Sprintf("$%.6f to the boss session #%d", cost, m.run.Boss))
	}()
	inner := m.inner
	inner.budgetUSD = capUSD
	out, err := inner.Complete(ctx, req)
	if cause := context.Cause(ctx); errors.Is(cause, errJudgeRunEnded) {
		return nil, cause
	}
	return out, err
}

// watchRun cancels ctx once the run's generation is no longer running, and returns the function that ends the watch.
func (m runBudgetJudge) watchRun(ctx context.Context, cancel context.CancelCauseFunc) func() {
	poll := m.poll
	if poll <= 0 {
		poll = judgeStopPoll
	}
	done := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				var n int
				err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_runs WHERE profile = ? AND charter_id = ? AND generation = ? AND state = 'running'`,
					m.profile, m.run.CharterID, m.run.Generation).Scan(&n)
				if err == nil && n == 0 {
					cancel(errJudgeRunEnded)
					return
				}
			}
		}
	}()
	return func() { close(done); <-ended }
}
