package tasks

import (
	"context"
	"fmt"
)

// BlockSessionTask flags a task waiting in Review for the operator: the scheduler's way to
// stop a task nothing can judge (a verifier that keeps ending without a verdict). The task
// stays in Review, the flag is set, and the note goes in its history and the session's. It is
// the operator's or an unbound agent's (the scheduler's) to do; an agent bound to a task is
// refused. A task that is not in Review, is blocked already or is verified is left alone.
//
// It does not call noUnboundInManaged: it is reached only from the conductor (internal/dynorg),
// never from the CLI, MCP or HTTP, so no agent without a binding gets here. Do not expose it
// to those without adding that check.
func (s *Store) BlockSessionTask(ctx context.Context, profileID string, sessionID, id int64, note string, actor Actor) (Task, error) {
	return s.blockSessionTask(ctx, profileID, sessionID, id, note, actor, StatusReview)
}

// BlockReadySessionTask flags a Ready task for the operator: the scheduler's way to stop a task it may not start
// again (it was started as often as one task may be, #1825). The task stays in Ready, unclaimed, and the note goes in
// its history and the session's; nothing starts it until the operator moves it (a move clears the flag). A task that
// is not Ready, is claimed or is blocked already is left alone. Like BlockSessionTask it is reached only from the
// conductor.
func (s *Store) BlockReadySessionTask(ctx context.Context, profileID string, sessionID, id int64, note string, actor Actor) (Task, error) {
	return s.blockSessionTask(ctx, profileID, sessionID, id, note, actor, StatusReady)
}

// blockSessionTask flags a task of the given status (Review or Ready) for the operator.
func (s *Store) blockSessionTask(ctx context.Context, profileID string, sessionID, id int64, note string, actor Actor, in Status) (Task, error) {
	if err := actorIn(actor, sessionID); err != nil {
		return Task{}, err
	}
	if err := noPicking(actor, "block a task"); err != nil {
		return Task{}, err
	}
	note = cutBytes(cleanText(note), MaxCommentBytes)
	if note == "" {
		return Task{}, invalid("blocking a task needs a note: the operator reads it")
	}
	var out Task
	err := s.tx(ctx, func(x dbx) error {
		if _, err := s.profileOf(ctx, x, profileID); err != nil {
			return err
		}
		se, err := s.openSession(ctx, x, profileID, sessionID)
		if err != nil {
			return err
		}
		if err := s.checkScope(ctx, x, profileID, id, sessionID, actor); err != nil {
			return err
		}
		cur, err := s.getTx(ctx, x, profileID, id)
		if err != nil {
			return err
		}
		switch {
		case in == StatusReview && (cur.Status != StatusReview || cur.Blocked || cur.Verified):
			return invalid("task #%d is %s: only a task in Review that is not blocked or verified is blocked", id, cur.Status)
		case in == StatusReady && (cur.Status != StatusReady || cur.Blocked || cur.Claim != nil):
			return invalid("task #%d is %s: only a Ready task that is not claimed or blocked is blocked here", id, cur.Status)
		}
		stamp := s.stamp()
		if _, err := x.ExecContext(ctx, `UPDATE tasks SET blocked = 1, updated_at = ? WHERE id = ?`, stamp, id); err != nil {
			return fmt.Errorf("tasks: blocking #%d: %w", id, err)
		}
		if err := s.event(ctx, x, id, stamp, actor.Label(), "blocked", string(in), string(in), note); err != nil {
			return err
		}
		if err := s.sessionEvent(ctx, x, se.ID, actor, "blocked", fmt.Sprintf("#%d %s", cur.ID, cur.Title)); err != nil {
			return err
		}
		if err := s.touchSession(ctx, x, sessionID); err != nil {
			return err
		}
		out, err = s.sessionTaskTx(ctx, x, profileID, id)
		return err
	})
	return out, err
}
