package workflow

// A workflow the user approved is the user's to delete, active or not: switching it off must not be the
// way around the active guard (active_guard.go). So is pruning its versions: what the user approved
// stays among them. Approvals are taken back when a definition changes outside the user's sight, so
// taking them back leaves a mark that the workflow was approved once.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrApprovedWorkflow: a delete or a version prune, without the user's approval, of a workflow the user
// approved. Nothing was changed.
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
// definition of it and ctx does not carry the user's approval.
func refuseApprovedDelete(ctx context.Context, q rowQuerier, id, profile string) error {
	if approvalFrom(ctx) {
		return nil
	}
	approved, err := approvedOnce(ctx, q, id)
	if err != nil || !approved {
		return err
	}
	return approvedDeleteError{profile: profile, id: id}
}

// approvedOnce reports whether the user ever approved a definition of workflow id. A workflow that is
// still only a file counts when it was there as the approvals arrived (approvalsBackfillFilePrefix).
func approvedOnce(ctx context.Context, q rowQuerier, id string) (bool, error) {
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
			return false, fmt.Errorf("checking whether workflow %s was approved: %w", id, err)
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

type approvedPruneError struct{ profile, id string }

func (e approvedPruneError) Error() string {
	return fmt.Sprintf("workflow %s is one the user approved, so only the user prunes its versions and nothing was changed: ask the user to run "+
		"`monoagentcli workflow versions prune %s --keep <n> --profile %s` in their own terminal", e.id, e.id, e.profile)
}

func (e approvedPruneError) Is(target error) bool { return target == ErrApprovedWorkflow }

// refuseVersionPrune refuses, without the user's approval on ctx, a prune of the versions of a
// workflow that is active or that the user ever approved.
func refuseVersionPrune(ctx context.Context, q rowQuerier, id string) error {
	if approvalFrom(ctx) {
		return nil
	}
	var profile string
	var active int
	if err := q.QueryRowContext(ctx, `SELECT profile_id, is_active FROM workflows WHERE id = ?`, id).Scan(&profile, &active); err != nil &&
		!errors.Is(err, sql.ErrNoRows) && !isNoTable(err) {
		return fmt.Errorf("reading workflow %s: %w", id, err)
	}
	approved, err := approvedOnce(ctx, q, id)
	if err != nil {
		return err
	}
	if approved || active != 0 {
		return approvedPruneError{profile: profile, id: id}
	}
	return nil
}

// RefuseVersionPrune is the store's refusal of a version prune ahead of time (ErrApprovedWorkflow),
// for a command that prunes several workflows and must refuse before it touches any.
func RefuseVersionPrune(ctx context.Context, db *sql.DB, id string) error {
	return refuseVersionPrune(ctx, db, id)
}

// keepApprovedDefinition records, in the transaction about to replace it, the stored definition of
// workflow id as a version when the user approved it and no version holds it (a workflow stored
// before versions were recorded): replacing it must not destroy it.
func keepApprovedDefinition(ctx context.Context, tx *sql.Tx, id string) error {
	cur, err := getWorkflowFrom(ctx, tx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	hash, err := definitionHash(cur)
	if err != nil {
		return err
	}
	var unrecorded int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_approvals WHERE workflow_id = ? AND definition_hash = ?
		AND NOT EXISTS (SELECT 1 FROM workflow_versions WHERE workflow_id = ? AND definition_hash = ?)`,
		id, hash, id, hash).Scan(&unrecorded); err != nil {
		if isNoTable(err) {
			return nil
		}
		return fmt.Errorf("looking for the approved version of workflow %s: %w", id, err)
	}
	if unrecorded == 0 {
		return nil
	}
	_, _, err = recordVersionTx(ctx, tx, cur, cur.Version, true, "")
	return err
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
