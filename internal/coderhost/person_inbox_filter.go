package coderhost

import (
	"context"
	"database/sql"

	"github.com/monoes/mono-agent/internal/tasks"
)

// SuppressForPersonInbox returns true when a person item is stale, already
// being acted on, or is internal child-session noise owned by an active
// Open-Ended boss (which must resolve child issues autonomously and only
// escalate to the human via a clear boss_paused / finish / critical item).
//
// Shared by `task session person inbox` and `summary --section hil` so the
// sidebar/dashboard HIL badge count and the HIL drawer always agree.
func SuppressForPersonInbox(ctx context.Context, db *sql.DB, profileID string, it PersonItem) bool {
	if db == nil {
		return false
	}
	switch it.Kind {
	case ItemBossPaused:
		// If the boss already has a pending or running turn (e.g. the user
		// just replied or steered it), the pause is resolved — hide it now.
		var active int
		if err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM coder_session_commands
			 WHERE profile_id = ? AND conversation_id = ? AND status IN ('pending', 'running')`,
			profileID, it.ConversationID).Scan(&active); err == nil && active > 0 {
			return true
		}
		return false

	case ItemChildStuck:
		// ItemChildStuck is already the post-boss escalation raised only after
		// ChildStallMaxAttempts have been exhausted on the boss. Hide it only
		// if the child session itself is paused or stopped.
		if inboxSessionIsPausedOrStopped(ctx, db, profileID, it.ConversationID) {
			return true
		}
		return false

	case ItemBlockedTask:
		// Hide if the task's session is paused/stopped OR is a child of an
		// active Open-Ended boss — EXCEPT when the lead has proposed dropping
		// the task, because only the human can approve or deny a drop proposal.
		if inboxSessionIsPausedOrStopped(ctx, db, profileID, it.ConversationID) {
			return true
		}
		if inboxConversationUnderOpenEndedBoss(ctx, db, profileID, it.ConversationID) {
			if it.RefID > 0 && inboxTaskHasPendingDrop(ctx, db, it.RefID) {
				return false
			}
			return true
		}
		return false
	}
	return false
}

func inboxSessionIsPausedOrStopped(ctx context.Context, db *sql.DB, profileID, conversationID string) bool {
	if conversationID == "" {
		return false
	}
	var csState string
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(state, '') FROM coder_sessions WHERE profile_id = ? AND conversation_id = ?`,
		profileID, conversationID).Scan(&csState); err == nil && (csState == "paused" || csState == "stopped") {
		return true
	}
	var state string
	if err := db.QueryRowContext(ctx,
		`SELECT state FROM task_sessions WHERE profile_id = ? AND conversation_id = ? AND archived_at = '' ORDER BY id DESC LIMIT 1`,
		profileID, conversationID).Scan(&state); err == nil && state != "" && state != "running" {
		return true
	}
	return false
}

func inboxIsActiveOpenEndedBoss(ctx context.Context, db *sql.DB, profileID string, sessionID int64) bool {
	var ok int
	err := db.QueryRowContext(ctx,
		`SELECT 1 FROM task_sessions
		 WHERE profile_id = ? AND id = ? AND state = 'running' AND archived_at = ''
		   AND COALESCE(doomsday_charter_id, '') <> ''`,
		profileID, sessionID).Scan(&ok)
	return err == nil && ok == 1
}

func inboxConversationUnderOpenEndedBoss(ctx context.Context, db *sql.DB, profileID, conversationID string) bool {
	if conversationID == "" {
		return false
	}
	var curID int64
	var parent sql.NullInt64
	var charter string
	err := db.QueryRowContext(ctx,
		`SELECT id, parent_session_id, COALESCE(doomsday_charter_id, '')
		 FROM task_sessions
		 WHERE profile_id = ? AND conversation_id = ? AND archived_at = ''
		 ORDER BY id DESC LIMIT 1`,
		profileID, conversationID).Scan(&curID, &parent, &charter)
	if err != nil {
		return false
	}
	if charter != "" {
		return false // the boss's own session, not a child
	}
	// Walk up to 8 ancestors looking for a running open-ended boss.
	for depth := 0; depth < 8 && parent.Valid && parent.Int64 > 0; depth++ {
		if inboxIsActiveOpenEndedBoss(ctx, db, profileID, parent.Int64) {
			return true
		}
		var nextParent sql.NullInt64
		if err := db.QueryRowContext(ctx,
			`SELECT parent_session_id FROM task_sessions WHERE profile_id = ? AND id = ?`,
			profileID, parent.Int64).Scan(&nextParent); err != nil {
			break
		}
		parent = nextParent
	}
	return false
}

// inboxTaskHasPendingDrop reports whether taskID has an unanswered drop_proposed event.
func inboxTaskHasPendingDrop(ctx context.Context, db *sql.DB, taskID int64) bool {
	var ok int
	err := db.QueryRowContext(ctx,
		`SELECT 1 FROM task_events WHERE task_id = ? AND kind = ?
		 AND id > COALESCE((SELECT MAX(id) FROM task_events WHERE task_id = ? AND kind IN (?, ?)), 0)
		 ORDER BY id DESC LIMIT 1`,
		taskID, tasks.EventDropProposed, taskID, tasks.EventDropDenied, tasks.EventDropped).Scan(&ok)
	return err == nil && ok == 1
}
