package tasks

import (
	"context"
	"fmt"
)

// ApprovalCharter is the approval basis of the boss session of an open-ended run: the operator's start of the run started it
// when it bound it as the run's boss, so the charter the person confirmed stands for its plan and it needs no tasks of its own.
// Only StartBossSession writes it.
const ApprovalCharter = "charter"

// StartBossSession binds a top-level mission session as the boss of an open-ended run and starts it, in one write transaction.
// bind runs first, on the transaction (the caller's stamp of the run on the row and whatever else the binding needs); then a
// draft moves to running with the charter as its basis, with no tasks needed. What the session had committed before is
// recorded as the run's base (setRunBase). A session that already runs keeps its approval,
// and a paused one stays paused (the operator paused it). Only the operator does this: the operator-gated start of a run
// (cli/doomsday's designateBoss) is its one caller, which an inventory test holds, and any other actor is refused before
// anything is written.
func (s *Store) StartBossSession(ctx context.Context, profileID string, id int64, actor Actor, bind func(ctx context.Context, x Queryer) error) (Session, error) {
	if actor.Kind != Human {
		return Session{}, operatorOnly("start the boss session of an open-ended run")
	}
	if bind == nil {
		return Session{}, invalid("starting the boss session of a run needs the run's binding")
	}
	return s.sessionWrite(ctx, profileID, id, func(x dbx, se Session) error {
		if se.ParentSessionID != 0 || se.Kind != SessionKindMission || se.Archived {
			return invalid("session #%d is not an open top-level mission session, so it cannot be a run's boss", id)
		}
		if err := bind(ctx, x); err != nil {
			return err
		}
		var stamped bool
		if err := x.QueryRowContext(ctx, `SELECT doomsday_charter_id <> '' FROM task_sessions WHERE id = ?`, id).Scan(&stamped); err != nil {
			return fmt.Errorf("tasks: reading session #%d: %w", id, err)
		}
		if !stamped {
			return invalid("session #%d was not bound to a run, so it was not started", id)
		}
		if err := s.setRunBase(ctx, x, profileID, id); err != nil {
			return err
		}
		if se.State != SessionDraft {
			return nil
		}
		if _, err := x.ExecContext(ctx, `UPDATE task_sessions SET state = 'running', approved_by = ?, approved_at = ?, approval_basis = ? WHERE id = ? AND state = 'draft'`,
			actor.Label(), s.stamp(), ApprovalCharter, id); err != nil {
			return fmt.Errorf("tasks: starting session #%d: %w", id, err)
		}
		return s.sessionEvent(ctx, x, id, actor, "approved", "started as the boss of an open-ended run (basis charter)")
	})
}

// setRunBase records what the boss session has committed at its binding (spent, held, given below) as the run's base, and
// puts its budget on top of it: a reused session's earlier spend is not counted against the run, which gets the whole
// charter budget. A session with no budget (no ceiling) keeps none.
func (s *Store) setRunBase(ctx context.Context, x dbx, profileID string, id int64) error {
	c, err := s.commitmentTx(ctx, x, profileID, id)
	if err != nil {
		return err
	}
	base := fromMicros(toMicros(c.Total()))
	if _, err := x.ExecContext(ctx, `UPDATE task_sessions SET doomsday_base_usd = ?, budget_usd = CASE WHEN budget_usd > 0 THEN MIN(budget_usd + ?, ?) ELSE 0 END WHERE id = ?`,
		base, base, MaxBudgetUSD, id); err != nil {
		return fmt.Errorf("tasks: recording the run's base of session #%d: %w", id, err)
	}
	return nil
}
