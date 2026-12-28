package secrets

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

type sqlConnQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// revokeNamedGrantTx removes the given secret names from the profile's explicit
// (named-secret) agent grant inside the caller's BEGIN IMMEDIATE transaction, so
// concurrent revocations cannot suffer lost updates and a failed vault mutation
// rolls back the revocation too. A grant naming no secret (the blanket default)
// is left alone; a grant whose last name goes is deleted outright, since an empty
// list would mean every secret. A database without the table is fine.
func revokeNamedGrantTx(ctx context.Context, q sqlConnQuerier, profileID string, drop ...string) error {
	var raw sql.NullString
	err := q.QueryRowContext(ctx, `SELECT secret_names FROM profile_agent_secret_access WHERE profile_id = ?`, profileID).Scan(&raw)
	if err == sql.ErrNoRows || (err != nil && strings.Contains(err.Error(), "no such table")) {
		return nil
	}
	if err != nil {
		return err
	}
	if !raw.Valid || raw.String == "" {
		return nil
	}
	var names []string
	if json.Unmarshal([]byte(raw.String), &names) != nil || len(names) == 0 {
		return nil
	}
	var keep []string
	for _, n := range names {
		dropped := false
		for _, d := range drop {
			if d != "" && n == d {
				dropped = true
			}
		}
		if !dropped {
			keep = append(keep, n)
		}
	}
	if len(keep) == len(names) {
		return nil
	}
	if len(keep) == 0 {
		_, err = q.ExecContext(ctx, `DELETE FROM profile_agent_secret_access WHERE profile_id = ?`, profileID)
		return err
	}
	b, _ := json.Marshal(keep)
	_, err = q.ExecContext(ctx, `UPDATE profile_agent_secret_access SET secret_names = ? WHERE profile_id = ?`, string(b), profileID)
	return err
}

// entryNameTx is the current name of entry id on q, "" when it does not exist.
func entryNameTx(ctx context.Context, q sqlConnQuerier, profileID, id string) string {
	var n string
	_ = q.QueryRowContext(ctx, `SELECT name FROM vault_secrets WHERE id = ? AND profile_id = ?`, id, profileID).Scan(&n)
	return n
}
