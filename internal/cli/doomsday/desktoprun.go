package doomsday

import (
	"context"
	"database/sql"
	"errors"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/tasks"
)

// DesktopRole is what a conversation's turn is in an open-ended run, for the
// desktop grant: the run's boss, a session of the run below it, or nothing ("").
func DesktopRole(ctx context.Context, db *sql.DB, profile, conversation string) (string, desktopctl.GrantRun, error) {
	run := desktopctl.GrantRun{Profile: profile}
	err := db.QueryRowContext(ctx, `SELECT s.doomsday_charter_id, s.doomsday_generation FROM task_sessions s
		JOIN doomsday_runs r ON r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id AND r.generation = s.doomsday_generation AND r.state = 'running'
		WHERE s.profile_id = ? AND s.conversation_id = ? AND s.kind = 'mission' AND s.doomsday_charter_id <> '' AND s.archived_at = '' LIMIT 1`,
		profile, conversation).Scan(&run.Charter, &run.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", run, nil
	}
	if err != nil {
		return "", run, err
	}
	front, stamped, ok, err := tasks.BossFrontDesk(ctx, db, profile, conversation)
	if err != nil {
		return "", run, err
	}
	if ok && stamped {
		conv, _, err := tasks.OpenBossConversation(ctx, db, profile, front)
		if err != nil {
			return "", run, err
		}
		if conv == conversation {
			return desktopctl.RoleBoss, run, nil
		}
	}
	return desktopctl.RoleChild, run, nil
}

// DesktopRunRunning says the run still runs within its budget: the desktop
// grant is renewed only then.
func DesktopRunRunning(ctx context.Context, db *sql.DB, run desktopctl.GrantRun) (bool, error) {
	var state string
	err := db.QueryRowContext(ctx, `SELECT state FROM doomsday_runs WHERE profile = ? AND charter_id = ? AND generation = ?`,
		run.Profile, run.Charter, run.Generation).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "running") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var boss string
	err = db.QueryRowContext(ctx, `SELECT conversation_id FROM task_sessions WHERE profile_id = ? AND doomsday_charter_id = ? AND doomsday_generation = ?
		AND kind = 'mission' AND COALESCE(parent_session_id, 0) = 0 AND archived_at = '' ORDER BY id DESC LIMIT 1`,
		run.Profile, run.Charter, run.Generation).Scan(&boss)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil // the boss is not recorded yet: the run is just starting
	}
	if err != nil {
		return false, err
	}
	rb, ok, err := tasks.NewStore(db).RunBudgetOfConversation(ctx, run.Profile, boss)
	if err != nil {
		return false, err
	}
	return !ok || !rb.Spent(), nil
}
