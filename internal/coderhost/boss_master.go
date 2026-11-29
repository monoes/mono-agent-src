package coderhost

import (
	"context"
	"errors"

	"github.com/monoes/mono-agent/internal/tasks"
)

// BossMasterTx makes the coder session of an open-ended run's boss a master, so the boss can create the sessions of its run.
// x is the transaction that binds the boss to the run (tasks.StartBossSession's bind): the operator-gated start of a run
// (cli/doomsday's designateBoss) is its one caller, which an inventory test holds. The boss is a top-level session, so one
// that is a child of another is refused, and the binding with it.
func (s *Store) BossMasterTx(ctx context.Context, x tasks.Queryer, profileID, conversationID string) error {
	if profileID == "" || conversationID == "" {
		return errors.New("the boss has no conversation, so it cannot lead the run's sessions")
	}
	now := s.stamp()
	if err := ensureSessionOn(ctx, x, profileID, conversationID, now); err != nil {
		return err
	}
	res, err := x.ExecContext(ctx, `UPDATE coder_sessions SET role = 'master', updated_at = ?
		WHERE profile_id = ? AND conversation_id = ? AND role IN ('solo', 'master') AND COALESCE(parent_conversation_id, '') = ''`,
		now, profileID, conversationID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("the boss's coder session is a child of another session, so it cannot lead the run")
	}
	return nil
}
