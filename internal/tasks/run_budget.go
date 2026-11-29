package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// The budget of an open-ended run is the budget of its boss session, and the run's total is that session's commitment
// (Commitment) since the boss was bound: what it had committed before is its base (StartBossSession adds it to the boss's
// budget, so the run gets its whole budget on top, and leaves it out of the total): the boss's own turns and the strategy judge's calls (both charged to the boss's spend), the reservations of
// its workers and what every session below it holds or spent, at any depth (a child session's budget is carved out of
// its parent's, so the tree's money is counted once, at the root). No separate ledger is kept: the run's total is read
// from the same rows the reservation and carve checks read.

// RunBudget is the spend state of the open-ended run a session belongs to.
type RunBudget struct {
	Boss       int64  // the run's boss session (the root of the tree)
	CharterID  string // the run the boss is stamped with
	Generation int64
	BudgetUSD  float64 // 0: the charter chose no ceiling
	// BaseUSD is what the boss session had committed when it was bound (doomsday_base_usd): its budget holds the run's
	// budget on top of it, and the run's total leaves it out.
	BaseUSD float64
	// Committed is the boss session's commitment: spent (its turns and the judge), held and what the sessions below it hold.
	Committed Commitment
	// IsBoss is true when the session asked about is the boss itself (its turns run on what is left of the run's budget);
	// a session below it runs on what was carved for it, which Committed already counts.
	IsBoss bool
}

// Bounded says whether the run has a budget at all.
func (rb RunBudget) Bounded() bool { return rb.BudgetUSD > 0 }

// CommittedUSD is the run's total: what the boss's tree committed since the boss was bound.
func (rb RunBudget) CommittedUSD() float64 {
	return fromMicros(max(toMicros(rb.Committed.Total())-toMicros(rb.BaseUSD), 0))
}

// LeftUSD is what is left of the run's budget for the boss's next turn or the judge's next call (0 when none is; the run
// has no limit when it is not Bounded).
func (rb RunBudget) LeftUSD() float64 {
	left, _ := rb.Committed.leftMicros()
	return fromMicros(left)
}

// Spent says whether the run's budget is used up: nothing new may start in the boss's name (a turn of the boss, a judge
// call). A run with no budget is never spent.
func (rb RunBudget) Spent() bool { return rb.Bounded() && rb.LeftUSD() < minReservationUSD }

// Over says whether the run is committed past its budget: then no turn anywhere in the run's tree starts.
func (rb RunBudget) Over() bool { return overCommitOf(rb.Boss, rb.Boss, rb.Committed).Over }

// Words is the short, factual line for a refusal and for the status: ids and dollars only.
func (rb RunBudget) Words() string {
	return fmt.Sprintf("the run's budget of $%.2f is used up ($%.2f counted for the boss #%d, its sessions and the strategy judge): nothing new starts and the run waits; it is not stopped by this (press Stop to end it)",
		rb.BudgetUSD, rb.CommittedUSD(), rb.Boss)
}

// ErrRunBudgetSpent is the refusal of a turn or a judge call once the run's budget is used up. It matches ErrLimit.
var ErrRunBudgetSpent = fmt.Errorf("%w: the run's budget is used up", ErrLimit)

// RunBudgetError carries the numbers of a refusal; it matches ErrRunBudgetSpent and ErrLimit.
type RunBudgetError struct{ RunBudget }

func (e *RunBudgetError) Error() string { return e.Words() }
func (e *RunBudgetError) Unwrap() error { return ErrRunBudgetSpent }

// RunBudgetOfConversation finds the open-ended run whose tree holds a session of the conversation and reads its budget, in
// one snapshot. ok is false when the conversation is in no open run's tree (most chats: the caller then applies no run
// budget). A run is open until it is quiescent, so a run on its way out still refuses what its budget does not cover.
func (s *Store) RunBudgetOfConversation(ctx context.Context, profileID, conversationID string) (rb RunBudget, ok bool, err error) {
	if conversationID == "" {
		return RunBudget{}, false, nil
	}
	// Most chats are in no run: one read answers them, without a snapshot of its own. A run opened after it has no session
	// of this conversation in its tree yet (a session joins a tree only by being made in it).
	var open int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_runs WHERE profile = ? AND state <> 'quiescent'`, profileID).Scan(&open); err != nil {
		return RunBudget{}, false, fmt.Errorf("tasks: reading the open runs: %w", err)
	}
	if open == 0 {
		return RunBudget{}, false, nil
	}
	err = s.snapshot(ctx, func(x dbx) error {
		var start int64
		// The session stamped for an open run comes first (a boss's conversation may also carry older sessions, archived
		// or not), then an open one, then a top-level one.
		err := x.QueryRowContext(ctx, `SELECT s.id FROM task_sessions s WHERE s.profile_id = ? AND s.conversation_id = ?
			ORDER BY (s.doomsday_charter_id <> '' AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id
				AND r.generation = s.doomsday_generation AND r.state <> 'quiescent')) DESC,
			s.archived_at = '' DESC, COALESCE(s.parent_session_id, 0) = 0 DESC, s.id LIMIT 1`,
			profileID, conversationID).Scan(&start)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("tasks: reading the session of %s: %w", conversationID, err)
		}
		rb, ok, err = s.runBudgetTx(ctx, x, profileID, start)
		return err
	})
	return rb, ok, err
}

// RunBudgetOf is RunBudgetOfConversation for a session id.
func (s *Store) RunBudgetOf(ctx context.Context, profileID string, sessionID int64) (rb RunBudget, ok bool, err error) {
	err = s.snapshot(ctx, func(x dbx) error {
		rb, ok, err = s.runBudgetTx(ctx, x, profileID, sessionID)
		return err
	})
	return rb, ok, err
}

// runBudgetTx walks from the session to its root; the root is a run's boss when it is a top-level mission stamped with the
// charter and generation of an open run of the profile.
func (s *Store) runBudgetTx(ctx context.Context, x dbx, profileID string, sessionID int64) (RunBudget, bool, error) {
	root, err := s.rootTx(ctx, x, profileID, sessionID)
	if err != nil {
		return RunBudget{}, false, err
	}
	rb := RunBudget{Boss: root, IsBoss: root == sessionID}
	var budget float64
	err = x.QueryRowContext(ctx, `SELECT s.doomsday_charter_id, s.doomsday_generation, s.budget_usd, s.doomsday_base_usd FROM task_sessions s
		JOIN doomsday_runs r ON r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id AND r.generation = s.doomsday_generation AND r.state <> 'quiescent'
		WHERE s.profile_id = ? AND s.id = ? AND s.kind = ? AND s.doomsday_charter_id <> ''`, profileID, root, SessionKindMission).Scan(&rb.CharterID, &rb.Generation, &budget, &rb.BaseUSD)
	if errors.Is(err, sql.ErrNoRows) {
		return RunBudget{}, false, nil
	}
	if err != nil {
		return RunBudget{}, false, fmt.Errorf("tasks: reading the run of session #%d: %w", root, err)
	}
	if budget > 0 {
		rb.BudgetUSD = fromMicros(max(toMicros(budget)-toMicros(rb.BaseUSD), 0))
	}
	if rb.Committed, err = s.commitmentTx(ctx, x, profileID, root); err != nil {
		return RunBudget{}, false, err
	}
	return rb, true, nil
}

// rootTx is the top-level session above id (id itself when it has no parent). A cycle or a chain deeper than the walk
// limit is refused.
func (s *Store) rootTx(ctx context.Context, x dbx, profileID string, id int64) (int64, error) {
	seen := map[int64]bool{}
	maxDepth := s.walkLimit(ctx, id)
	for cur, step := id, 0; ; step++ {
		if seen[cur] || step > maxDepth {
			return 0, invalid("session #%d is in a cycle of parents or deeper than %d levels", id, maxDepth)
		}
		seen[cur] = true
		var parent sql.NullInt64
		if err := x.QueryRowContext(ctx, `SELECT parent_session_id FROM task_sessions WHERE profile_id = ? AND id = ?`, profileID, cur).Scan(&parent); err != nil {
			return 0, sessionLookup(err, cur)
		}
		if !parent.Valid || parent.Int64 == 0 {
			return cur, nil
		}
		cur = parent.Int64
	}
}
