package workflowrun

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/monoes/mono-agent/internal/workflow"
)

// CancelResult is what a cancel did, as `workflow cancel --json` prints it.
type CancelResult = cancelResultJSON

// CancelForAgent is `workflow cancel` for a server whose caller is an agent
// (MCP). It stops no process: a running engine ends a run marked CANCELLED.
// And it decides no review the agent could not decide itself: refusal is asked
// for every pending review of the run and of its unfinished sub-workflow runs,
// and an error from it refuses the whole cancel.
func CancelForAgent(ctx context.Context, db *sql.DB, profileID, executionID string, refusal func(ctx context.Context, itemID string) error) (CancelResult, error) {
	seen := map[string]bool{}
	var check func(id string) error
	check = func(id string) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		items, err := pendingReviews(ctx, db, profileID, id)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := refusal(ctx, item); err != nil {
				return fmt.Errorf("cancelling execution %s would reject a review that is not yours to decide: %w", id, err)
			}
		}
		children, err := workflow.UnfinishedSubWorkflowChildren(ctx, db, id)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := check(child); err != nil {
				return err
			}
		}
		return nil
	}
	// The run itself first: another profile's is not found, and nothing is read of it.
	var own int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_executions WHERE id = ? AND profile_id = ?`, executionID, profileID).Scan(&own); err != nil {
		return CancelResult{}, fmt.Errorf("get execution: %w", err)
	}
	if own > 0 {
		if err := check(executionID); err != nil {
			return CancelResult{}, err
		}
	}
	// A review that appeared after the check is asked about again.
	return cancelAs(ctx, db, profileID, executionID, canceller{
		mayReject: func(ctx context.Context, itemID string) bool { return refusal(ctx, itemID) == nil },
	})
}

func pendingReviews(ctx context.Context, db *sql.DB, profileID, executionID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM hil_pending WHERE execution_id=? AND status='pending' AND profile_id = ?`, executionID, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// rejectReviews rejects the run's pending reviews: all of them, or those
// mayReject allows.
func rejectReviews(ctx context.Context, db *sql.DB, profileID, executionID string, mayReject func(context.Context, string) bool) error {
	if mayReject == nil {
		_, err := db.ExecContext(ctx, `UPDATE hil_pending SET status='rejected', updated_at=CURRENT_TIMESTAMP WHERE execution_id=? AND status='pending' AND profile_id = ?`,
			executionID, profileID)
		return err
	}
	ids, err := pendingReviews(ctx, db, profileID, executionID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !mayReject(ctx, id) {
			continue
		}
		if _, err := db.ExecContext(ctx, `UPDATE hil_pending SET status='rejected', updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='pending' AND profile_id = ?`,
			id, profileID); err != nil {
			return err
		}
	}
	return nil
}
