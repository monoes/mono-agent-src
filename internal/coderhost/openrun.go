package coderhost

import (
	"context"
	"database/sql"

	"github.com/monoes/mono-agent/internal/doomsday/stop"
)

// OpenRunProfiles lists, sorted, the profiles that have an open-ended run that is open (not quiescent). `coder host restart`
// names each one's stop command when it refuses (#1861), without the CLI layer naming the run tables.
func OpenRunProfiles(ctx context.Context, q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT profile FROM doomsday_runs WHERE state <> 'quiescent' ORDER BY profile`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RunTurnsNeedTheHost says whether an open-ended run's turns run in a process group this host makes (macOS), which a new host
// cannot take over, so stopping the host stops the run (stop.UnitNeedsHost).
func RunTurnsNeedTheHost() bool { return stop.UnitNeedsHost() }

// OpenRunCount is how many open-ended runs are open (not quiescent) in the database. `coder set` asks it inside the transaction
// that saves the setting, so a setting a run depends on is not changed under it without the CLI layer naming the run tables.
func OpenRunCount(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_runs WHERE state <> 'quiescent'`).Scan(&n)
	return n, err
}

// BoundRunsOpen counts the open-ended runs that are open and did NOT start unbound (no run.unbound audit row): their turns must be
// bound whatever the machine check says now.
func BoundRunsOpen(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_runs r WHERE r.state <> 'quiescent' AND NOT EXISTS
		(SELECT 1 FROM doomsday_audit a WHERE a.profile = r.profile AND a.generation = r.generation AND a.kind = 'run.unbound')`).Scan(&n)
	return n, err
}
