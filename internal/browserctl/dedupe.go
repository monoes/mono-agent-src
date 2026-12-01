package browserctl

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

// A page may try one submit several times (on input and again on change, on
// every keystroke). Each approval allows one send, so identical attempts
// share the card still waiting.

// findHeld returns the pending form-submit item of profile that would send
// what it would send, from the same tab, frame and page, by the same form and
// control. Items bound to a form compare by its digest, others by the fields
// shown.
func findHeld(ctx context.Context, db *sql.DB, profile string, it SubmitItem) (SubmitItem, bool, error) {
	if !isFormSubmit(it.Via) {
		return SubmitItem{}, false, nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id FROM hil_pending WHERE profile_id = ? AND workflow_id = ? AND status = 'pending'`, profile, SubmitKind)
	if err != nil {
		return SubmitItem{}, false, fmt.Errorf("looking for the same held submit: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return SubmitItem{}, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return SubmitItem{}, false, err
	}
	rows.Close()
	for _, id := range ids {
		old, err := GetSubmitItem(ctx, db, profile, id)
		if err != nil {
			continue // not a readable submit item: no match
		}
		if sameSubmit(old, it) {
			return old, true, nil
		}
	}
	return SubmitItem{}, false, nil
}

// isFormSubmit reports an item `browser submit` performs.
func isFormSubmit(via string) bool { return via == "click" || via == ViaPress || via == "guard" }

func sameSubmit(a, b SubmitItem) bool {
	f, g := a.Form, b.Form
	return isFormSubmit(a.Via) && a.TabID == b.TabID && a.Instance == b.Instance && a.FrameID == b.FrameID &&
		pagePath(a.URL) == pagePath(b.URL) && f.Selector == g.Selector && f.Submitter == g.Submitter &&
		f.Action == g.Action && f.Method == g.Method && a.FormDigest == b.FormDigest &&
		(a.FormDigest != "" || slices.Equal(f.Fields, g.Fields))
}
