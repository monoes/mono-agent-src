package doomsday

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// The boss's finish is checked before the run stops (#1816; note 13.6 section 7, as changed by the owner on 2026-11-29). The
// boss's finish.begin no longer stops the run: it records a request, and the coder host (FinishDriver, on the strategy loop)
// holds the run (no new turn starts; running turns go on), snapshots the subject and runs the charter's machine criteria on
// the snapshot, in the run's own unit. Only when every one passes does it stop the run (cause finish) and drive the finish as
// far as it goes (freeze, the criteria again on the frozen subject, the pinned verifier, the commit). A failure lifts the hold
// and goes back to the boss as a message naming what failed, up to MaxFinishChecks rounds; after that the boss's finish.begin
// is refused and the person decides. A check the host could not run lifts the hold too but does not count against the boss
// (checkFault; a check that overruns finishCheckMax is one); after MaxFinishFaults of them in a row the boss's finish.begin is refused too, until the person decides. Rubrics are not checked here: the person still judges them in the finish itself. The
// operator's `doomsday finish --begin` stays the direct path (FinishBegin): the person may finish without the check.

const (
	// KindFinishRequest is the audit row of a boss's finish.begin that was accepted: payload "round=N at=UNIX subject=PATH".
	KindFinishRequest = "finish-check-request"
	// KindFinishChecked is the audit row of a finished check: payload "round=N pass", "round=N fail: WHAT" or, for a check
	// the host could not run, "round=N fault: WHY" (it closes the request but is not one of the boss's MaxFinishChecks).
	KindFinishChecked = "finish-check"
	// checkPassedSQL and checkFailedSQL pick the check rows by their outcome word, the field after "round=N", so a detail
	// that happens to end in " pass" does not make a failed check read as passed. 'pass, stopping' is written durably
	// before Stop so a host crash mid-stop still counts as host-checked and can be resumed.
	checkPassedSQL         = "kind = '" + KindFinishChecked + "' AND substr(payload, instr(payload, ' ') + 1) IN ('pass', 'pass, stopping')"
	checkFailedSQL         = "kind = '" + KindFinishChecked + "' AND substr(payload, instr(payload, ' ') + 1) LIKE 'fail:%'"
	checkAwaitingPersonSQL = "kind = '" + KindFinishChecked + "' AND substr(payload, instr(payload, ' ') + 1) LIKE 'awaiting_person:%'"
	// MaxFinishChecks is how many failed checks the boss gets before the person decides.
	MaxFinishChecks = 3
	// MaxFinishFaults is how many checks in a row the host may fail to run before the boss's next request is refused without
	// a check: a host that cannot check does not take a boss turn per request for good. A check that ran (passed or failed)
	// ends the streak.
	MaxFinishFaults = 3
	// finishHoldMax bounds the hold of one request: a request older than this holds no turn (a host that died mid-check
	// does not keep the run held for good; the next host checks again).
	finishHoldMax = 2 * time.Hour
	// finishCheckMax bounds the whole of one check (the snapshot and every criterion), well below finishHoldMax: a check
	// that overruns it ends as a check the host could not run, so the hold is lifted and the boss may ask again. The check
	// runs on the strategy loop, so this also bounds how long it can delay the judge's next tick.
	finishCheckMax = 30 * time.Minute
)

func (e *FinishEngine) checkTimeout() time.Duration {
	if e.CheckTimeout > 0 {
		return e.CheckTimeout
	}
	return finishCheckMax
}

// finishRequest is an open request: the newest request row of the generation with no check row after it.
type finishRequest struct {
	Round   int64
	At      int64
	Subject string
}

// openFinishRequest reads the open request of generation gen, if any.
func openFinishRequest(ctx context.Context, db *sql.DB, profile string, gen int64) (finishRequest, bool, error) {
	if db == nil {
		return finishRequest{}, false, errors.New("no database to read the finish request from")
	}
	var kind, payload string
	err := db.QueryRowContext(ctx, `SELECT kind, payload FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind IN (?, ?)
		ORDER BY seq DESC LIMIT 1`, profile, gen, KindFinishRequest, KindFinishChecked).Scan(&kind, &payload)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != KindFinishRequest) {
		return finishRequest{}, false, nil
	}
	if err != nil {
		return finishRequest{}, false, err
	}
	head, subject, _ := strings.Cut(payload, " subject=")
	var r finishRequest
	for _, f := range strings.Fields(head) {
		k, v, _ := strings.Cut(f, "=")
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "round":
			r.Round = n
		case "at":
			r.At = n
		}
	}
	r.Subject = subject
	return r, true, nil
}

// failedFinishChecks counts the failed checks of generation gen.
func failedFinishChecks(ctx context.Context, db *sql.DB, profile string, gen int64) (int64, error) {
	return (AuditCounter{DB: db}).count(ctx, profile, gen, checkFailedSQL)
}

// finishAwaitingPerson reports whether generation gen already held a finish check for the person
// because the charter has no machine criteria to verify automatically.
func finishAwaitingPerson(ctx context.Context, db *sql.DB, profile string, gen int64) (bool, error) {
	n, err := (AuditCounter{DB: db}).count(ctx, profile, gen, checkAwaitingPersonSQL)
	return n > 0, err
}

// finishFaultStreak counts the checks the host could not run since the newest one it ran (passed or failed), up to
// MaxFinishFaults: only the newest rows are read.
func finishFaultStreak(ctx context.Context, db *sql.DB, profile string, gen int64) (int64, error) {
	if db == nil {
		return 0, errors.New("no database to read the finish checks from")
	}
	rows, err := db.QueryContext(ctx, `SELECT substr(payload, instr(payload, ' ') + 1) FROM doomsday_audit
		WHERE profile = ? AND generation = ? AND kind = ? ORDER BY seq DESC LIMIT ?`, profile, gen, KindFinishChecked, MaxFinishFaults)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var n int64
	for rows.Next() {
		var outcome string
		if err := rows.Scan(&outcome); err != nil {
			return 0, err
		}
		if !strings.HasPrefix(outcome, "fault:") {
			break
		}
		n++
	}
	return n, rows.Err()
}

// FinishHeld says whether the profile's running run is held for the check of its finish: an open request younger than
// finishHoldMax. A read that fails holds nothing (the gate and the governor still apply).
func (w Wiring) FinishHeld(ctx context.Context) bool {
	_, held := w.finishHeldGen(ctx)
	return held
}

// bossFolder is the boss's task session, its conversation and its working folder: what the check verifies when no subject
// is recorded.
func (e *FinishEngine) bossFolder(ctx context.Context, run store.Run) (boss int64, conv, cwd string, err error) {
	w := e.W
	boss, ok, err := (BossSource{Wiring: w}).BossOf(ctx, ops.Active{ID: run.CharterID, Generation: run.Generation, Profile: w.Profile})
	if err != nil || !ok {
		return 0, "", "", errors.Join(errors.New("the run has no recorded boss"), err)
	}
	var c, d sql.NullString
	err = w.DB.QueryRowContext(ctx, `SELECT s.conversation_id, c.cwd FROM task_sessions s LEFT JOIN ai_chat_conversations c ON c.id = s.conversation_id AND c.profile_id = s.profile_id
		WHERE s.profile_id = ? AND s.id = ?`, w.Profile, boss).Scan(&c, &d)
	return boss, c.String, d.String, err
}

// BossFinishRequest is the boss's finish.begin (#1816): the preconditions of FinishBegin, then, instead of the Stop, a request
// the host checks. A request already open is answered as accepted again without a new row. After MaxFinishChecks failed
// checks it is refused: the person decides.
func (e *FinishEngine) BossFinishRequest(ctx context.Context) (BeginReport, error) {
	run, rep, why, err := e.beginPreconditions(ctx)
	if err != nil || run == nil {
		return rep, err
	}
	if why != "" {
		return e.denyBegin(ctx, *run, rep, why)
	}
	w := e.W
	if req, ok, err := openFinishRequest(ctx, w.DB, w.Profile, run.Generation); err != nil {
		return BeginReport{}, err
	} else if ok {
		rep.Accepted, rep.State = true, "checking"
		rep.Lines = []string{fmt.Sprintf("check %d of the finish is already waiting: the run is held until it is done", req.Round)}
		return rep, nil
	}
	failed, err := failedFinishChecks(ctx, w.DB, w.Profile, run.Generation)
	if err != nil {
		return BeginReport{}, err
	}
	if failed >= MaxFinishChecks {
		return e.denyBegin(ctx, *run, rep, fmt.Sprintf("the finish was checked %d times and failed each time: the person decides now (the run goes on)", failed))
	}
	faults, err := finishFaultStreak(ctx, w.DB, w.Profile, run.Generation)
	if err != nil {
		return BeginReport{}, err
	}
	if faults >= MaxFinishFaults {
		return e.denyBegin(ctx, *run, rep, fmt.Sprintf("the host could not run the check the last %d times: it cannot check this run's finish, so the person decides now (the item in their inbox asks them; the run goes on)", faults))
	}
	awaiting, err := finishAwaitingPerson(ctx, w.DB, w.Profile, run.Generation)
	if err != nil {
		return BeginReport{}, err
	}
	if awaiting {
		return e.denyBegin(ctx, *run, rep, "this charter has no machine criteria and your finish is already awaiting the person's review via their inbox item (the run goes on)")
	}
	// The subject is only checked here; it is recorded when a check passes (checkOpenRequest), so a check that did not pass
	// leaves the person free to name another for their own finish.
	subject, _, err := e.resolveSubject(run.Generation, "")
	if err != nil {
		_, _, cwd, ferr := e.bossFolder(ctx, *run)
		if ferr != nil || cwd == "" {
			return e.denyBegin(ctx, *run, rep, "there is no folder to check: the boss's working folder is not known")
		}
		if subject, _, err = e.resolveSubject(run.Generation, cwd); err != nil {
			return e.denyBegin(ctx, *run, rep, "the boss's working folder cannot be checked: "+err.Error())
		}
	}
	round := failed + 1
	payload := fmt.Sprintf("round=%d at=%d subject=%s", round, w.clock().Now().Unix(), subject)
	if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishRequest, payload); err != nil {
		return BeginReport{}, fmt.Errorf("the finish request could not be recorded, nothing was begun: %w", err)
	}
	rep.Accepted, rep.State = true, "checking"
	rep.Lines = []string{fmt.Sprintf("check %d of %d: the run is held while the criteria are checked on a snapshot of %s; it stops only if they all pass, and a failure comes back to you", round, MaxFinishChecks, subject)}
	return rep, nil
}

// FinishCheckResult is what one check found.
type FinishCheckResult struct {
	Round          int64
	Passed         bool
	MachineChecked int      // number of machine (non-rubric) criteria evaluated
	Failed         []string // "c1: fail (exit 1)" per machine criterion that did not pass
	Rubrics        []string // the rubric criteria, left to the person
}

// checkCriteria snapshots the subject and runs the charter's machine criteria on the snapshot, in the run's own unit.
func (e *FinishEngine) checkCriteria(ctx context.Context, run store.Run, req finishRequest) (FinishCheckResult, error) {
	w := e.W
	out := FinishCheckResult{Round: req.Round}
	c, err := w.Store.LoadCharter(ctx, w.Profile, run.Generation)
	if err != nil {
		return out, err
	}
	facts, err := w.Chained().FinishFacts(ctx, w.Profile, run.Generation)
	if err != nil {
		return out, err
	}
	id := func(i int) string {
		if i < len(facts.Charter.Criteria) {
			return facts.Charter.Criteria[i].ID
		}
		return "c" + strconv.Itoa(i+1)
	}
	var hasMachine bool
	for i, k := range c.Criteria {
		if k.Kind == "rubric" {
			out.Rubrics = append(out.Rubrics, id(i))
		} else {
			hasMachine = true
		}
	}
	if !hasMachine {
		// No machine criteria to verify: never auto-pass and stop the run on
		// the boss's word alone. The caller holds the finish for the person.
		out.Passed = false
		return out, nil
	}
	dir := filepath.Join(e.area(), "checks", fmt.Sprintf("g%d-r%d", run.Generation, req.Round))
	finish.RemoveTree(dir) // a crashed earlier attempt
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return out, err
	}
	defer finish.RemoveTree(dir)
	snap := filepath.Join(dir, "snapshot")
	tree, err := finish.SnapshotCtx(ctx, req.Subject, snap)
	if err != nil {
		return out, fmt.Errorf("the subject could not be snapshotted: %w", err)
	}
	var sb finish.Sandbox
	var end func()
	if e.SandboxFor != nil {
		if sb, end, err = e.SandboxFor(run.Generation)(ctx, -req.Round); err != nil {
			return out, err
		}
	} else if sb, end, err = e.checkSandbox(run.Generation, filepath.Join(dir, "scratch")); err != nil {
		return out, err
	}
	defer end()
	for i, k := range c.Criteria {
		if k.Kind == "rubric" {
			continue
		}
		out.MachineChecked++
		m := finish.Measured{Result: finish.ResError}
		if plan, perr := finish.ParsePlan(k.Kind, k.Spec, k.Expected); perr != nil {
			m.Detail = perr.Error()
		} else if ctx.Err() != nil {
			return out, ctx.Err()
		} else {
			m = sb.Run(ctx, snap, tree, plan)
		}
		if m.Result != finish.ResPass {
			line := fmt.Sprintf("%s: %s", id(i), m.Result)
			if m.Detail != "" {
				line += " (" + cleanLine(m.Detail) + ")"
			} else if m.ExitCode != 0 {
				line += fmt.Sprintf(" (exit %d)", m.ExitCode)
			}
			out.Failed = append(out.Failed, line)
		}
	}
	out.Passed = out.MachineChecked > 0 && len(out.Failed) == 0
	return out, nil
}

// checkSandbox runs the check's criteria in the run's own unit: each is born in a ticket sub-cgroup of it, as a turn is, so
// a Stop ends what a check left running.
func (e *FinishEngine) checkSandbox(gen int64, scratch string) (finish.Sandbox, func(), error) {
	w := e.W
	if w.Kernel == nil {
		return finish.Sandbox{}, nil, errors.New("no containment kernel is wired, so no criterion can be placed in the run's unit")
	}
	pl, err := newPlacer(w.Kernel, w.RunDir, uint64(gen))
	if err != nil {
		return finish.Sandbox{}, nil, fmt.Errorf("the run's unit cannot take a criterion: %w", err)
	}
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return finish.Sandbox{}, nil, err
	}
	return finish.Sandbox{Place: pl.Place, Scratch: scratch, Limits: e.Limits, RequireNetDeny: e.RequireNetDeny}, func() {}, nil
}

// DriveFinish is one step of the host's finish driver: it checks an open request of the running run (stopping the run on a
// pass, giving a failure back to the boss), then takes a finish that has stopped but is not frozen as far as it goes. It
// returns a line for the log ("" when there was nothing to do).
func (e *FinishEngine) DriveFinish(ctx context.Context) (string, error) {
	// The cheap look first: with no check asked for in the newest run, a step is this one count.
	var asked int
	if e.W.DB == nil {
		return "", nil
	}
	if err := e.W.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_audit WHERE profile = ? AND kind = ?
		AND generation = (SELECT MAX(generation) FROM doomsday_runs WHERE profile = ?)`, e.W.Profile, KindFinishRequest, e.W.Profile).Scan(&asked); err != nil || asked == 0 {
		return "", err
	}
	line, err := e.checkOpenRequest(ctx)
	if err != nil || line != "" {
		if err == nil {
			if more, aerr := e.advanceStoppedFinish(ctx); aerr != nil {
				return line, aerr
			} else if more != "" {
				line += "; " + more
			}
		}
		return line, err
	}
	return e.advanceStoppedFinish(ctx)
}

// pendingPassStop reports whether the newest finish-check row of gen is a
// durable 'pass, stopping' left behind by a host that stopped or crashed
// before finishing Stop.
func pendingPassStop(ctx context.Context, db *sql.DB, profile string, gen int64) (int64, bool, error) {
	if db == nil {
		return 0, false, nil
	}
	var kind, payload string
	err := db.QueryRowContext(ctx, `SELECT kind, payload FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind IN (?, ?)
		ORDER BY seq DESC LIMIT 1`, profile, gen, KindFinishRequest, KindFinishChecked).Scan(&kind, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if kind != KindFinishChecked {
		return 0, false, nil
	}
	head, outcome, ok := strings.Cut(payload, " ")
	if !ok || outcome != "pass, stopping" {
		return 0, false, nil
	}
	_, roundStr, _ := strings.Cut(head, "=")
	round, _ := strconv.ParseInt(roundStr, 10, 64)
	return round, true, nil
}

func (e *FinishEngine) checkOpenRequest(ctx context.Context) (string, error) {
	w := e.W
	runs, err := w.Store.OpenRuns(ctx, w.Profile)
	if err != nil {
		return "", err
	}
	var run *store.Run
	for i := range runs {
		if runs[i].State == store.StateRunning {
			run = &runs[i]
		}
	}
	if run == nil {
		return "", nil
	}
	// Resume a stop that crashed after recording 'pass, stopping'.
	if round, resuming, err := pendingPassStop(ctx, w.DB, w.Profile, run.Generation); err != nil {
		return "", err
	} else if resuming {
		if w.Tokens == nil {
			return "", errors.New("token revocation is not wired; the passed finish check did not stop the run")
		}
		rep := w.Stopper("finish", e.ender()).Stop(ctx, uint64(run.Generation), run.CharterID, store.FinishCause)
		if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d pass", round)); err != nil {
			return "", err
		}
		line := fmt.Sprintf("finish check %d passed (resumed stop): the run is stopping (cause finish), state %s", round, rep.Final)
		if runEnded(rep) {
			if l := e.endFinishSessions(ctx, *run); len(l) > 0 {
				line += "; " + strings.Join(l, "; ")
			}
		}
		return line, nil
	}
	req, ok, err := openFinishRequest(ctx, w.DB, w.Profile, run.Generation)
	if err != nil || !ok {
		return "", err
	}
	limit := e.checkTimeout()
	cctx, cancel := context.WithTimeout(ctx, limit)
	res, err := e.checkCriteria(cctx, *run, req)
	overran := cctx.Err() != nil
	cancel()
	if ctx.Err() != nil {
		return "", ctx.Err() // the host is going down: the request stays open and the next host checks it
	}
	if overran { // a criterion killed at the deadline did not fail: the check did not finish
		return e.checkFault(ctx, *run, req.Round, fmt.Sprintf("the check did not finish within %s", limit))
	}
	if err != nil {
		return e.checkFault(ctx, *run, req.Round, cleanLine(err.Error()))
	}
	if res.MachineChecked == 0 && len(res.Failed) == 0 {
		if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d awaiting_person: no machine criteria", res.Round)); err != nil {
			return "", err
		}
		line := fmt.Sprintf("finish check %d held for person: charter has no machine criteria (run stays active)", res.Round)
		if err := e.tellPerson(ctx, *run); err != nil {
			line += fmt.Sprintf("; the person could not be told: %v", err)
		}
		if err := e.tellBoss(ctx, *run, finishNeedsPersonMessage(res)); err != nil {
			line += fmt.Sprintf("; the boss could not be told: %v", err)
		}
		return line, nil
	}
	if !res.Passed {
		if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d fail: %s", res.Round, strings.Join(res.Failed, "; "))); err != nil {
			return "", err
		}
		line := fmt.Sprintf("finish check %d failed: %s", res.Round, strings.Join(res.Failed, "; "))
		if err := e.tellBoss(ctx, *run, finishFailedMessage(res)); err != nil {
			line = fmt.Sprintf("finish check %d failed; the boss could not be told: %v", res.Round, err)
		}
		if res.Round >= MaxFinishChecks { // the boss's checks are used up: the person decides
			if err := e.tellPerson(ctx, *run); err != nil {
				line += fmt.Sprintf("; the person could not be told: %v", err)
			}
		}
		return line, nil
	}
	if w.Tokens == nil {
		return "", errors.New("token revocation is not wired; the passed finish check did not stop the run")
	}
	if _, err := e.subjectRoot(run.Generation, req.Subject); err != nil {
		return e.checkFault(ctx, *run, req.Round, "the subject cannot be recorded: "+cleanLine(err.Error()))
	}
	// Record durable intent BEFORE Stop so a crash between Stop and the final
	// 'pass' row is still recognized as host-checked and resumed.
	if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d pass, stopping", res.Round)); err != nil {
		return "", err
	}
	rep := w.Stopper("finish", e.ender()).Stop(ctx, uint64(run.Generation), run.CharterID, store.FinishCause)
	if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d pass", res.Round)); err != nil {
		return "", err
	}
	line := fmt.Sprintf("finish check %d passed: the run is stopping (cause finish), state %s", res.Round, rep.Final)
	if runEnded(rep) {
		if l := e.endFinishSessions(ctx, *run); len(l) > 0 {
			line += "; " + strings.Join(l, "; ")
		}
	}
	return line, nil
}

// checkFault records a check the host could not run (no containment kernel, a snapshot or placement error): it closes the
// request and lifts the hold like a failed check, but it is not one of the boss's MaxFinishChecks (MaxFinishFaults in a row
// stop the boss's requests instead). The boss is told so, and the person gets an item: while the host cannot check, only
// the person can finish the run.
func (e *FinishEngine) checkFault(ctx context.Context, run store.Run, round int64, why string) (string, error) {
	w := e.W
	if _, err := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishChecked, fmt.Sprintf("round=%d fault: the check could not run: %s", round, why)); err != nil {
		return "", err
	}
	line := fmt.Sprintf("finish check %d could not run (it does not count): %s", round, why)
	if err := e.tellBoss(ctx, run, finishFaultMessage(why)); err != nil {
		line += fmt.Sprintf("; the boss could not be told: %v", err)
	}
	if err := e.tellPerson(ctx, run); err != nil {
		line += fmt.Sprintf("; the person could not be told: %v", err)
	}
	return line, nil
}

// advanceStoppedFinish takes the newest generation's finish as far as it goes when the run stopped for a finish the host
// checked: once when it is quiescent but not yet frozen, and again once the person has answered every rubric it waited on
// (hostAdvances). A finish that waits for the person (a rubric) or is parked is left to the person, and a finish the
// operator began to the operator's `doomsday finish` verbs.
func (e *FinishEngine) advanceStoppedFinish(ctx context.Context) (string, error) {
	w := e.W
	run, _, err := e.latest(ctx)
	if err != nil || run.State != store.StateQuiescent || run.Cause != store.FinishCause {
		return "", nil
	}
	passed, err := (AuditCounter{DB: w.DB}).count(ctx, w.Profile, run.Generation, checkPassedSQL)
	if err != nil {
		return "", err
	}
	if passed == 0 {
		// Also recover a finish whose Stop succeeded with cause=finish while a
		// host finish-check-request was still open (e.g. crash before pass row).
		if _, open, oerr := openFinishRequest(ctx, w.DB, w.Profile, run.Generation); oerr != nil || !open {
			return "", oerr // a finish the operator began: the person drives it
		}
	}
	f, err := w.Chained().FinishLedger(w.Profile, run.Generation).Facts(ctx)
	if err == nil && f.State == string(store.StateQuiescent) && f.Round.N == 0 {
		e.endFinishSessions(ctx, run) // a stop that was proven only after the check's own step (idempotent)
	}
	if err != nil || !hostAdvances(f) {
		return "", err // waiting for the person, parked, done (or not readable): nothing for the host to do
	}
	r, err := e.FinishAdvance(ctx, FinishOptions{})
	if err != nil {
		return "", fmt.Errorf("the finish of generation %d could not be advanced: %w", run.Generation, err)
	}
	if r.Done {
		return fmt.Sprintf("the finish of generation %d is finished", run.Generation), nil
	}
	return fmt.Sprintf("the finish of generation %d is %s %s", run.Generation, r.State, strings.Join(r.Waiting, ", ")), nil
}

// finishNeedsPersonMessage is what the boss is told when the charter has no machine criteria to verify automatically.
func finishNeedsPersonMessage(r FinishCheckResult) string {
	return fmt.Sprintf("[CHECK-IN] Your finish request (check %d) cannot be auto-verified because this charter has no machine criteria (only rubric criteria, or none). "+
		"The run was NOT stopped and goes on while the person reviews your work via their inbox item. "+
		"Wait for the person to approve and finish the run, or address any feedback they send.\n"+
		"This message was written by the host, not by the person or by any session.", r.Round)
}

// finishFailedMessage is what the boss is told when a check failed: what failed, how many checks are left.
func finishFailedMessage(r FinishCheckResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[CHECK-IN] Your finish was checked (check %d of %d) and did not pass, so the run was not stopped and goes on.\n", r.Round, MaxFinishChecks)
	b.WriteString("What failed, as the host measured it on a snapshot of the subject:\n")
	for _, f := range r.Failed {
		b.WriteString("- " + f + "\n")
	}
	if r.Round >= MaxFinishChecks {
		b.WriteString("That was the last check you can ask for: the person decides whether the run finishes. Go on with the work the failures show, or wait.\n")
	} else {
		b.WriteString("Direct the work that makes these pass, then call session_boss_finish_begin again.\n")
	}
	b.WriteString("This message was written by the host, not by the person or by any session.")
	return b.String()
}

// finishFaultMessage is what the boss is told when the host could not run the check: why, and that it does not count.
func finishFaultMessage(why string) string {
	return fmt.Sprintf("[CHECK-IN] Your finish could not be checked: the check could not run on this host (%s). "+
		"This does not count as one of your %d checks; the run was not stopped and goes on, and the person is told.\n"+
		"You may call session_boss_finish_begin again later, but after %d checks in a row that could not run it is refused; "+
		"while the host cannot check, the person decides whether the run finishes.\n"+
		"This message was written by the host, not by the person or by any session.", why, MaxFinishChecks, MaxFinishFaults)
}

// tellBoss queues a host-made message to the boss's conversation, retrying briefly on transient DB errors.
func (e *FinishEngine) tellBoss(ctx context.Context, run store.Run, msg string) error {
	_, conv, _, err := e.bossFolder(ctx, run)
	if err != nil || conv == "" {
		return errors.Join(errors.New("the boss's conversation is not known"), err)
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	cmd := coderhost.Command{ProfileID: e.W.Profile, ConversationID: conv, Kind: coderhost.KindSend,
		TurnID: coderhost.CheckinTurnPrefix + hex.EncodeToString(b), Message: msg}
	st := coderhost.NewStore(e.W.DB)
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := st.Enqueue(cmd); err == nil {
			return nil
		} else {
			last = err
			if errors.Is(err, coderhost.ErrQueueFull) || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(25 * time.Millisecond):
		}
	}
	return last
}

// tellPerson raises the person item of a finish the host's check did not settle (coderhost.ItemFinishDecide): the person
// decides whether the run finishes.
func (e *FinishEngine) tellPerson(ctx context.Context, run store.Run) error {
	boss, conv, _, err := e.bossFolder(ctx, run)
	if err != nil || conv == "" {
		return errors.Join(errors.New("the boss's conversation is not known"), err)
	}
	return coderhost.NewStore(e.W.DB).RaiseFinishDecide(e.W.Profile, conv, boss)
}
