package workflow

// A workflow's file can be changed outside the store, by anyone who can write it. The change is taken
// in and its approvals removed (ImportFile); an active workflow whose runs it would change is also
// switched off, so triggers don't run what nobody looked at. The user reads why in `workflow list` and
// `workflow get` (SwitchedOffNotes) and in the log, and switches it on again by activating it.

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"
)

// switchedOffKeyPrefix keys the settings rows that say a workflow was switched off by a change of its
// file, with when.
const switchedOffKeyPrefix = "workflow.switched_off:"

// runHash is the hash of what a run of w would do: its definition without what only titles it or
// places it on a canvas (the workflow's name and description, node positions, connection ids).
func runHash(w *Workflow) (string, error) {
	s := snapshotOf(w)
	s.Name, s.Description = "", ""
	if len(s.Settings) == 0 {
		s.Settings = nil
	}
	for i := range s.Nodes {
		s.Nodes[i].PositionX, s.Nodes[i].PositionY = 0, 0
	}
	for i := range s.Connections {
		c := &s.Connections[i]
		c.ID = ""
		if c.SourceHandle == "" {
			c.SourceHandle = "main"
		}
		if c.TargetHandle == "" {
			c.TargetHandle = "main"
		}
	}
	return s.hash()
}

// switchesOff reports whether taking file in over the committed rows must switch the workflow off:
// it is active, the file's definition is not the one last taken in (known; with no record, nothing
// tells an edit from an older file, and it stays as it is), and a run of it would do something else
// than a run of the rows.
func switchesOff(rows, file *Workflow, known, fileDef string) (bool, error) {
	if rows == nil || !rows.IsActive || !file.IsActive || known == "" || known == fileDef {
		return false, nil
	}
	was, err := runHash(rows)
	if err != nil {
		return false, err
	}
	is, err := runHash(file)
	if err != nil {
		return false, err
	}
	return was != is, nil
}

// noteSwitchedOff records, in the transaction that switches the workflow off, that its file did.
func noteSwitchedOff(ctx context.Context, tx *sql.Tx, w *Workflow) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)`,
		switchedOffKeyPrefix+w.ID, time.Now().UTC().Format(time.RFC3339)); err != nil && !isNoTable(err) {
		return fmt.Errorf("noting that workflow %s was switched off: %w", w.ID, err)
	}
	log.Printf("workflow %s (%q, profile %s) was switched off: its file was changed outside MonoAgent in a way that changes what it runs. "+
		"Review it and activate it again (`monoagentcli workflow get %s --profile %s`).", w.ID, w.Name, w.ProfileID, w.ID, w.ProfileID)
	return nil
}

// forgetSwitchedOff drops the notice: the workflow is on again, or gone.
func forgetSwitchedOff(ctx context.Context, db execContexter, id string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, switchedOffKeyPrefix+id); err != nil && !isNoTable(err) {
		return fmt.Errorf("removing workflow %s's notice: %w", id, err)
	}
	return nil
}

// SwitchedOffNotes is, by workflow id, the notice for each workflow a change of its file switched off
// and that has not been activated since.
func (h *HybridWorkflowStore) SwitchedOffNotes(ctx context.Context) (map[string]string, error) {
	rows, err := h.sql.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key LIKE ?`, switchedOffKeyPrefix+"%")
	if err != nil {
		if isNoTable(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading the switched-off notices: %w", err)
	}
	defer rows.Close()
	notes := map[string]string{}
	for rows.Next() {
		var key, when string
		if err := rows.Scan(&key, &when); err != nil {
			return nil, err
		}
		notes[strings.TrimPrefix(key, switchedOffKeyPrefix)] = "switched off " + when +
			": its file was changed outside MonoAgent. Review it, then activate it again."
	}
	return notes, rows.Err()
}
