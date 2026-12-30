package operator

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/commsync"
	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/hilsend"
)

// ItemRefusal reads HIL item id of profileID and, when only the operator
// decides it, refuses it to a path an agent can reach (the MCP server's and
// the HTTP API's hil tools): a browser form submit or a site an agent asked
// to use (internal/browserctl), a send (internal/hilsend), a desktop control item
// (internal/desktopctl), or a workflow
// Human-in-Loop item whose approval lets a message to a person go out, or
// that was queued before that was recorded (commsync.OutboundHIL). Any other
// workflow item, and one that isn't there (the caller reports that), give nil.
func ItemRefusal(ctx context.Context, db *sql.DB, profileID, id string) error {
	var nc string
	err := db.QueryRowContext(ctx, `SELECT COALESCE(node_config, '') FROM hil_pending WHERE id = ? AND profile_id = ?`, id, profileID).Scan(&nc)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("read HIL item %s: %w", id, err)
	case browserctl.IsSubmitItem(nc), browserctl.IsSiteItem(nc), hilsend.IsSend(nc), desktopctl.IsDesktopItem(nc):
		return &ItemError{ID: id, Profile: profileID}
	}
	if _, pair := extension.IsPairCard(nc); pair {
		return &ItemError{ID: id, Profile: profileID, Pairing: true}
	}
	if commsync.OutboundHIL(nc) {
		return &ItemError{ID: id, Profile: profileID, Message: true}
	}
	return nil
}

// ItemError is ItemRefusal's refusal. Message says the item lets a
// message to a person go out.
type ItemError struct {
	ID, Profile string
	Message     bool
	// Pairing: the item is a browser's request to pair, which gives it access to the user's data.
	Pairing bool
}

func (e *ItemError) Error() string {
	what := "is for the user to decide, not an agent"
	switch {
	case e.Pairing:
		what = "is a browser's request to pair, which would give it access to the user's data, so the user decides it, not an agent"
	case e.Message:
		what = "may let a message to a person go out once approved, so the user decides it, not an agent"
	}
	return fmt.Sprintf("HIL item %s %s: the user approves or rejects it in their own terminal "+
		"(`monoagentcli %s hil approve %s`, or `hil reject %s`) or on the Human in Loop page", e.ID, what, browserctl.ProfileFlag(e.Profile), e.ID, e.ID)
}

// WorkflowReviewRefusal refuses a path an agent can reach a delete of workflowID while one of its runs
// waits on a review only the user decides (ItemRefusal): the delete takes the run, and its review, away.
func WorkflowReviewRefusal(ctx context.Context, db *sql.DB, profileID, workflowID string) error {
	rows, err := db.QueryContext(ctx, `SELECT id FROM hil_pending WHERE status = 'pending' AND profile_id = ?
		AND execution_id IN (SELECT id FROM workflow_executions WHERE workflow_id = ?)`, profileID, workflowID)
	if err != nil {
		return fmt.Errorf("read the reviews of workflow %s: %w", workflowID, err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close() // ItemRefusal needs the connection
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := ItemRefusal(ctx, db, profileID, id); err != nil {
			return fmt.Errorf("deleting workflow %s would drop a review that is not yours to decide: %w", workflowID, err)
		}
	}
	return nil
}
