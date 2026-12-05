package doomsday

import (
	"context"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The host's side of the boss's finish around its check (#1816, #1861): which turns wait while the check runs, and which
// finishes the host carries on by itself.

// finishHeldGen is FinishHeld with the generation of the held run.
func (w Wiring) finishHeldGen(ctx context.Context) (int64, bool) {
	if w.DB == nil {
		return 0, false
	}
	var gen int64
	if err := w.DB.QueryRowContext(ctx, `SELECT generation FROM doomsday_runs WHERE profile = ? AND state = 'running' ORDER BY generation DESC LIMIT 1`, w.Profile).Scan(&gen); err != nil {
		return 0, false
	}
	r, ok, err := openFinishRequest(ctx, w.DB, w.Profile, gen)
	return gen, err == nil && ok && w.clock().Now().Sub(time.Unix(r.At, 0)) < finishHoldMax
}

// FinishHolds says whether a turn of conversation conv waits for the check of the run's finish (#1861): the run is held
// (FinishHeld) and the conversation has a session in the run's tree (the boss's session and every session below it, the
// tree the run's budget counts: tasks.RunBudgetOfConversation). Another chat of the profile is not held. A tree that cannot
// be read, or a turn with no conversation, is held, as every turn of the profile was before.
func (w Wiring) FinishHolds(ctx context.Context, conv string) bool {
	gen, held := w.finishHeldGen(ctx)
	if !held {
		return false
	}
	if conv == "" {
		return true
	}
	rb, ok, err := tasks.NewStore(w.DB).RunBudgetOfConversation(ctx, w.Profile, conv)
	return err != nil || (ok && rb.Generation == gen)
}

// hostCheckedFinish says whether generation gen's finish passed the host's check, so the host carries it on by itself
// (advanceStoppedFinish); a finish the operator began has no passed check. A read that fails says no.
func (w Wiring) hostCheckedFinish(ctx context.Context, gen int64) bool {
	n, err := (AuditCounter{DB: w.DB}).count(ctx, w.Profile, gen, checkPassedSQL)
	return err == nil && n > 0
}

// hostCarries says whether the host takes a finish it checked on by itself from here (FinishInfo.ByHost): it waits only for
// the person's rubric answers, after which the host advances it, or the host advances it now (hostAdvances). A finish the host
// leaves alone, such as one that crashed before its evidence or its review was complete, is the person's to drive.
func hostCarries(f finish.Facts) bool {
	return len(f.WaitingRubrics()) > 0 || hostAdvances(f)
}

// hostAdvances says whether the host takes a finish it checked further: one not frozen yet, or a frozen one whose rubrics
// are all answered and whose rest needs no person and calls no verifier again (only the live recheck and the commit are
// left). The ledger's facts are read again on every step, so an answer recorded from the app is seen on the next one; a
// finish that crashed before its evidence or its review is complete, one that waits for a rubric, and a parked or finished
// one are left alone, so a step never repeats work that failed. The commit is the ledger's conditional insert: a finish
// the operator's own `doomsday finish` commits at the same time is committed once.
func hostAdvances(f finish.Facts) bool {
	if f.State == string(store.StateQuiescent) {
		return f.Round.N == 0
	}
	if f.State != finish.StateVerifying || len(f.WaitingRubrics()) > 0 {
		return false
	}
	v := finish.Evaluate(f)
	return v.Outcome == finish.Commit || (v.Outcome == finish.Wait && v.Reason == finish.WaitRecheck)
}
