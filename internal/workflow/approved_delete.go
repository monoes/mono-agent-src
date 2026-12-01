package workflow

// A workflow the user approved is the user's to delete, active or not: switching it off must not be the
// way around the active guard (active_guard.go). Approvals are taken back when a definition changes
// outside the user's sight, so taking them back leaves a mark that the workflow was approved once.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrApprovedWorkflow: a delete, without the user's approval, of a workflow the user approved. Nothing
// was changed.
var ErrApprovedWorkflow = errors.New("the user approved this workflow")

// approvedOnceKeyPrefix keys the settings rows that mark a workflow whose approvals were taken back.
const approvedOnceKeyPrefix = "workflow_approvals.revoked:"

// revokeApprovalsSQL is revokeApprovals' statement.
const revokeApprovalsSQL = `DELETE FROM workflow_approvals WHERE workflow_id = ?`

type approvedDeleteError struct{ profile, id string }

func (e approvedDeleteError) Error() string {
	return fmt.Sprintf("workflow %s is one the user approved, so only the user deletes it and nothing was changed: ask the user to delete it "+
		"(in the app, or `monoagentcli workflow delete %s --profile %s` in their own terminal)", e.id, e.id, e.profile)
}

func (e approvedDeleteError) Is(target error) bool { return target == ErrApprovedWorkflow }

type execContexter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// revokeApprovals removes every stored approval of workflow id, and marks a workflow that had one. A
// database without a settings table (a test's schema) keeps no mark.
func revokeApprovals(ctx context.Context, db execContexter, id string) error {
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO settings (key, value)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM workflow_approvals WHERE workflow_id = ?)`,
		approvedOnceKeyPrefix+id, time.Now().UTC().Format(time.RFC3339), id); err != nil && !isNoTable(err) {
		return fmt.Errorf("marking workflow %s as approved before: %w", id, err)
	}
	if _, err := db.ExecContext(ctx, revokeApprovalsSQL, id); err != nil && !isNoTable(err) {
		return fmt.Errorf("revoking approvals: %w", err)
	}
	return nil
}

// forgetApproved removes the mark with the workflow, so a new one of the same id starts clean.
func forgetApproved(ctx context.Context, db execContexter, id string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, approvedOnceKeyPrefix+id); err != nil && !isNoTable(err) {
		return fmt.Errorf("removing workflow %s's approval mark: %w", id, err)
	}
	return nil
}

// refuseApprovedDelete refuses a delete of workflow id, owned by profile, when the user approved a
// definition of it and ctx does not carry the user's approval. A workflow that is still only a file
// counts when it was there as the approvals arrived (approvalsBackfillFilePrefix).
func refuseApprovedDelete(ctx context.Context, q rowQuerier, id, profile string) error {
	if approvalFrom(ctx) {
		return nil
	}
	for _, query := range []struct {
		sql string
		arg string
	}{
		{`SELECT COUNT(*) FROM workflow_approvals WHERE workflow_id = ?`, id},
		{`SELECT COUNT(*) FROM settings WHERE key = ?`, approvedOnceKeyPrefix + id},
		{`SELECT COUNT(*) FROM settings WHERE key = ?`, approvalsBackfillFilePrefix + id},
	} {
		var n int
		if err := q.QueryRowContext(ctx, query.sql, query.arg).Scan(&n); err != nil {
			if isNoTable(err) {
				continue
			}
			return fmt.Errorf("checking whether workflow %s was approved: %w", id, err)
		}
		if n > 0 {
			return approvedDeleteError{profile: profile, id: id}
		}
	}
	return nil
}

// RefuseDelete is the store's refusal of a delete of workflow id ahead of time (ErrActiveWorkflow,
// ErrApprovedWorkflow), for a command that does something else (revokes grants, writes a backup)
// before it deletes.
func RefuseDelete(ctx context.Context, db *sql.DB, id string) error {
	if err := RefuseActiveChange(ctx, db, id); err != nil {
		return err
	}
	var profile string
	if err := db.QueryRowContext(ctx, `SELECT profile_id FROM workflows WHERE id = ?`, id).Scan(&profile); err != nil &&
		!errors.Is(err, sql.ErrNoRows) && !isNoTable(err) {
		return fmt.Errorf("reading the owner of workflow %s: %w", id, err)
	}
	return refuseApprovedDelete(ctx, db, id, profile)
}
