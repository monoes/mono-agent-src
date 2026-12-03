package workflow

// An active workflow runs on its triggers, so only the user changes or deletes it. The check sits where
// the definition is written: Publish (every change through HybridWorkflowStore) and the row writes of
// SQLiteWorkflowStore. A change passes only when its context carries the user's approval (WithApproval,
// which operator.ApprovingContext gives the user's own terminal and the app, and nobody else), so a new
// path is refused until it says it is the user's. Switching a workflow on or off is not a change of its
// definition and is judged by its own rules. TestWorkflowTableWritersAreReviewed lists every file that
// writes the workflow tables.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrActiveWorkflow: a change or delete of an active workflow without the user's approval. Nothing was
// changed.
var ErrActiveWorkflow = errors.New("the workflow is active")

type activeWorkflowError struct{ profile, id string }

func (e activeWorkflowError) Error() string {
	return fmt.Sprintf("workflow %s is active, so it cannot be changed or deleted from here and nothing was changed: ask the user to deactivate it "+
		"(in the app, or `monoagentcli workflow deactivate %s --profile %s`) and then change it, or to make the change themselves, "+
		"in the app or their own terminal, which approves it", e.id, e.id, e.profile)
}

func (e activeWorkflowError) Is(target error) bool { return target == ErrActiveWorkflow }

// refuseActive refuses a change of w, a workflow as it is committed, when it is active and ctx does not
// carry the user's approval.
func refuseActive(ctx context.Context, w *Workflow) error {
	if w == nil || !w.IsActive || approvalFrom(ctx) {
		return nil
	}
	return activeWorkflowError{profile: w.ProfileID, id: w.ID}
}

// RefuseActiveChange is the store's refusal (ErrActiveWorkflow) ahead of time, for a command that does
// something else (revokes grants, writes a backup, installs a package) before it changes or deletes
// workflow id. A workflow that is not there passes.
func RefuseActiveChange(ctx context.Context, db *sql.DB, id string) error {
	w := &Workflow{ID: id}
	var active int
	err := db.QueryRowContext(ctx, `SELECT is_active, profile_id FROM workflows WHERE id = ?`, id).Scan(&active, &w.ProfileID)
	switch {
	case errors.Is(err, sql.ErrNoRows) || (err != nil && isNoTable(err)):
		return nil
	case err != nil:
		return fmt.Errorf("checking whether workflow %s is active: %w", id, err)
	}
	w.IsActive = active != 0
	return refuseActive(ctx, w)
}
