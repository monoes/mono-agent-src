package peopledupes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/dbconn"
	"github.com/monoes/mono-agent/internal/storage"
)

type sqlTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// backup is the undo file: the rows of every group as they were before.
type backup struct {
	CreatedAt string        `json:"created_at"`
	ProfileID string        `json:"profile_id"`
	Note      string        `json:"note"`
	Groups    []backupGroup `json:"groups"`
}

type backupGroup struct {
	Reason       string                      `json:"reason"`
	Winner       string                      `json:"winner"`
	WinnerBefore map[string]any              `json:"winner_before"`
	Removed      []map[string]any            `json:"removed"`
	Repointed    map[string][]map[string]any `json:"repointed"`
	// DroppedMessages are the messages a merge drops with a loser (the winner
	// has one with the same unique key): the database keeps no other copy.
	// They were scrubbed (storage.EnsureMessagesScrubbed) before they were read.
	DroppedMessages []map[string]any `json:"dropped_messages,omitempty"`
}

const backupNote = "Undo by hand: re-insert each row of 'removed' into people, then for every table in " +
	"'repointed' set the named column back to the removed person's id on the rows (matched by _rowid) " +
	"that were pointing at it; restore 'winner_before' over the winner. A message is listed in " +
	"'repointed' by id and metadata columns only, never its text; one a merge drops as a duplicate " +
	"of the winner's own is listed in 'dropped_messages' with its content (scrubbed)."

func scanRows(rs *sql.Rows) ([]map[string]any, error) {
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rs.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				vals[i] = string(b)
			}
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rs.Err()
}

func snapshot(ctx context.Context, db *sql.DB, profileID string, g Group, targets []fkTarget) (backupGroup, error) {
	bg := backupGroup{Reason: g.Reason, Winner: g.Winner, Repointed: map[string][]map[string]any{}}
	all := append([]string{g.Winner}, g.Losers()...)
	rs, err := db.QueryContext(ctx, `SELECT * FROM people WHERE profile_id = ? AND id IN (`+placeholders(len(all))+`)`, append([]any{profileID}, strs(all)...)...)
	if err != nil {
		return bg, err
	}
	people, err := scanRows(rs)
	if err != nil {
		return bg, err
	}
	for _, p := range people {
		if p["id"] == g.Winner {
			bg.WinnerBefore = p
		} else {
			bg.Removed = append(bg.Removed, p)
		}
	}
	losers := g.Losers()
	sim, err := simulateRepoint(ctx, db, g, targets)
	if err != nil {
		return bg, err
	}
	for _, t := range targets {
		cols := "*"
		if t.table == "person_messages" {
			cols = messageKeyColumns // never the text: see messageKeyColumns
		}
		rs, err := db.QueryContext(ctx, "SELECT rowid AS _rowid, "+cols+" FROM "+t.table+" WHERE "+t.column+" IN ("+placeholders(len(losers))+")", strs(losers)...)
		if err != nil {
			return bg, err
		}
		rows, err := scanRows(rs)
		if err != nil {
			return bg, err
		}
		if len(rows) > 0 {
			bg.Repointed[t.table+"."+t.column] = rows
		}
		if ids := sim.left[t.table+"."+t.column]; t.table == "person_messages" && len(ids) > 0 {
			rs, err := db.QueryContext(ctx, "SELECT rowid AS _rowid, * FROM person_messages WHERE rowid IN ("+placeholders(len(ids))+")", int64s(ids)...)
			if err != nil {
				return bg, err
			}
			if bg.DroppedMessages, err = scanRows(rs); err != nil {
				return bg, err
			}
		}
	}
	return bg, nil
}

// messageKeyColumns are the columns of person_messages the undo file keeps for
// a message that is only re-pointed: what identifies it and where it was, none
// of its text (sender, subject, body, metadata). Message text is private and
// older rows may still carry a secret the scrub of #1594 has not reached.
const messageKeyColumns = "id, person_id, source, external_id, direction, status, sent_at, read_at, hil_ref, profile_id, created_at"

func int64s(in []int64) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// simulated is what re-pointing a group would do: per "table.column", how many
// rows would move and the rowids of the rows that would stay behind (to be
// dropped with the loser).
type simulated struct {
	moved map[string]int
	left  map[string][]int64
}

// simulateRepoint runs the re-pointing of mergeGroup inside a transaction it
// always rolls back, so a dry run and the undo file know exactly which rows
// the unique keys would drop. It changes nothing.
func simulateRepoint(ctx context.Context, db *sql.DB, g Group, targets []fkTarget) (simulated, error) {
	sim := simulated{moved: map[string]int{}, left: map[string][]int64{}}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return sim, err
	}
	defer tx.Rollback()
	if sim.moved, err = repointTables(ctx, tx, g, targets); err != nil {
		return sim, err
	}
	losers := g.Losers()
	for _, t := range targets {
		if t.table == "person_links" {
			continue
		}
		rs, err := tx.QueryContext(ctx, "SELECT rowid FROM "+t.table+" WHERE "+t.column+" IN ("+placeholders(len(losers))+")", strs(losers)...)
		if err != nil {
			return sim, err
		}
		for rs.Next() {
			var id int64
			if err := rs.Scan(&id); err != nil {
				rs.Close()
				return sim, err
			}
			k := t.table + "." + t.column
			sim.left[k] = append(sim.left[k], id)
		}
		if err := rs.Err(); err != nil {
			rs.Close()
			return sim, err
		}
		rs.Close()
	}
	return sim, nil
}

// repointTables moves, in every referencing table but person_links (see
// moveLinks), the rows of the losers to the winner. A row that would duplicate
// one the winner already has is ignored and stays on its loser.
func repointTables(ctx context.Context, tx sqlTx, g Group, targets []fkTarget) (map[string]int, error) {
	losers := g.Losers()
	moved := map[string]int{}
	for _, t := range targets {
		if t.table == "person_links" {
			continue
		}
		res, err := tx.ExecContext(ctx, "UPDATE OR IGNORE "+t.table+" SET "+t.column+" = ? WHERE "+t.column+" IN ("+placeholders(len(losers))+")",
			append([]any{g.Winner}, strs(losers)...)...)
		if err != nil {
			return nil, fmt.Errorf("re-pointing %s.%s: %w", t.table, t.column, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			moved[t.table+"."+t.column] = int(n)
		}
	}
	return moved, nil
}

// Apply merges every group that is safe to merge, each in its own
// transaction. Before it changes anything it writes backupPath (mode 0600,
// refusing to overwrite): without that file nothing is merged. A group whose
// transaction fails is rolled back whole and reported in its result; the
// other groups still go through.
func Apply(ctx context.Context, db *sql.DB, profileID string, groups []Group, backupPath string) ([]GroupResult, error) {
	targets, err := referencing(ctx, db)
	if err != nil {
		return nil, err
	}
	// A raw read of person_messages must follow the scrub of #1594, or the
	// undo file would write back a value it removed (hilscrub guard test).
	storage.EnsureMessagesScrubbed(db, profileID)
	results := make([]GroupResult, len(groups))
	doc := backup{CreatedAt: time.Now().UTC().Format(time.RFC3339), ProfileID: profileID, Note: backupNote}
	todo := make([]int, 0, len(groups))
	for i, g := range groups {
		results[i].Winner = g.Winner
		switch {
		case g.Conflict != "":
			results[i].Skipped = g.Conflict
		case len(g.Losers()) == 0:
			results[i].Skipped = "nothing to merge"
		default:
			bg, err := snapshot(ctx, db, profileID, g, targets)
			if err != nil {
				return nil, fmt.Errorf("saving the undo file: %w", err)
			}
			doc.Groups = append(doc.Groups, bg)
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		return results, nil
	}
	if err := writeBackup(backupPath, doc); err != nil {
		return nil, err
	}
	for _, i := range todo {
		moved, err := mergeGroup(ctx, db, profileID, groups[i], targets)
		if err != nil {
			results[i].Err = err.Error()
			continue
		}
		results[i].Merged = len(groups[i].Losers())
		results[i].Moved = moved
	}
	return results, nil
}

func writeBackup(path string, doc backup) error {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the undo file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("writing the undo file (nothing was merged): %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		os.Remove(path)
		return fmt.Errorf("writing the undo file (nothing was merged): %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return fmt.Errorf("writing the undo file (nothing was merged): %w", err)
	}
	return f.Close()
}

func mergeGroup(ctx context.Context, db *sql.DB, profileID string, g Group, targets []fkTarget) (map[string]int, error) {
	var moved map[string]int
	err := dbconn.WithWriteTx(ctx, db, func(conn *sql.Conn) error {
		tx := conn
		losers := g.Losers()
		cur, err := loadRows(ctx, tx, profileID, append([]string{g.Winner}, losers...))
		if err != nil {
			return err
		}
		if len(cur) != len(losers)+1 {
			return fmt.Errorf("the group changed since it was listed; run people dedupe again")
		}
		byID := map[string]row{}
		for _, r := range cur {
			byID[r.ID] = r
		}
		win := byID[g.Winner]
		var ordered []row
		for _, m := range g.Members {
			if m.ID != g.Winner {
				ordered = append(ordered, byID[m.ID])
			}
		}

		// Read before the losers go.
		contacts, err := loadContacts(ctx, tx, profileID, append([]string{g.Winner}, losers...))
		if err != nil {
			return err
		}
		var loserContacts []contactRow
		for _, l := range ordered {
			loserContacts = append(loserContacts, contacts[l.ID])
		}

		moved, err = repointTables(ctx, tx, g, targets)
		if err != nil {
			return err
		}
		if n, err := moveLinks(ctx, tx, profileID, g.Winner, losers); err != nil {
			return err
		} else if n > 0 {
			moved["person_links"] = n
		}

		// The losers go first: the winner may take over their spelling. A row
		// that still points at a loser (a duplicate of one the winner has) goes
		// with it by ON DELETE CASCADE; one without a cascade fails the delete
		// and so rolls the group back.
		for _, id := range losers {
			if _, err := tx.ExecContext(ctx, `DELETE FROM people WHERE id = ? AND profile_id = ?`, id, profileID); err != nil {
				return fmt.Errorf("removing %s: %w", id, err)
			}
		}

		var sets []string
		var args []any
		for _, f := range textFields {
			if strings.TrimSpace(win.text[f]) != "" {
				continue
			}
			for _, l := range ordered {
				if v := l.text[f]; strings.TrimSpace(v) != "" {
					sets, args = append(sets, f+" = ?"), append(args, v)
					break
				}
			}
		}
		for _, f := range numFields {
			best := win.num[f]
			for _, l := range ordered {
				if l.num[f] > best {
					best = l.num[f]
				}
			}
			if best != win.num[f] {
				sets, args = append(sets, f+" = ?"), append(args, best)
			}
		}
		// Review state: an approved person is never demoted, and keeps the
		// introduction that was approved.
		var approved *row
		for i := range ordered {
			if ordered[i].Category == categoryApproved {
				approved = &ordered[i]
				break
			}
		}
		switch {
		case win.Category == categoryApproved:
		case approved != nil:
			sets, args = append(sets, "category = ?"), append(args, categoryApproved)
			if v := approved.text["introduction"]; strings.TrimSpace(v) != "" {
				// replaces any introduction set above from another loser
				sets, args = dropSet(sets, args, "introduction = ?")
				sets, args = append(sets, "introduction = ?"), append(args, v)
			}
		case win.Category == "":
			for _, l := range ordered {
				if l.Category != "" {
					sets, args = append(sets, "category = ?"), append(args, l.Category)
					break
				}
			}
		}
		cs, ca := contactSets(contacts[g.Winner], loserContacts)
		sets, args = append(sets, cs...), append(args, ca...)
		if isEmail(win.Platform) && win.Username != strings.ToLower(win.Username) {
			sets, args = append(sets, "platform_username = ?"), append(args, strings.ToLower(win.Username))
		}
		if len(sets) > 0 {
			sets = append(sets, "updated_at = CURRENT_TIMESTAMP")
			args = append(args, g.Winner, profileID)
			if _, err := tx.ExecContext(ctx, "UPDATE people SET "+strings.Join(sets, ", ")+" WHERE id = ? AND profile_id = ?", args...); err != nil {
				return fmt.Errorf("updating the winner: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

// dropSet removes the assignment set (and its argument) when present.
func dropSet(sets []string, args []any, set string) ([]string, []any) {
	for i, s := range sets {
		if s == set {
			return append(sets[:i:i], sets[i+1:]...), append(args[:i:i], args[i+1:]...)
		}
	}
	return sets, args
}

// moveLinks re-points person_links, which order their two ends (person_a <
// person_b) and so cannot be moved with a plain UPDATE. A link between the
// merged rows themselves disappears; one the winner already has with the
// same person is kept once.
func moveLinks(ctx context.Context, tx sqlTx, profileID, winner string, losers []string) (int, error) {
	ph := placeholders(len(losers))
	args := append(append([]any{profileID}, strs(losers)...), strs(losers)...)
	rs, err := tx.QueryContext(ctx, `SELECT id, person_a, person_b, relation, status, confidence, source, model, created_at, updated_at
		FROM person_links WHERE profile_id = ? AND (person_a IN (`+ph+`) OR person_b IN (`+ph+`))`, args...)
	if err != nil {
		return 0, fmt.Errorf("reading person_links: %w", err)
	}
	type link struct {
		id, a, b, relation, status, source, model, created, updated string
		confidence                                                  sql.NullFloat64
	}
	var links []link
	for rs.Next() {
		var l link
		if err := rs.Scan(&l.id, &l.a, &l.b, &l.relation, &l.status, &l.confidence, &l.source, &l.model, &l.created, &l.updated); err != nil {
			rs.Close()
			return 0, err
		}
		links = append(links, l)
	}
	if err := rs.Err(); err != nil {
		rs.Close()
		return 0, err
	}
	rs.Close()
	isMerged := map[string]bool{winner: true}
	for _, id := range losers {
		isMerged[id] = true
	}
	moved := 0
	for _, l := range links {
		if _, err := tx.ExecContext(ctx, `DELETE FROM person_links WHERE id = ?`, l.id); err != nil {
			return 0, err
		}
		other := l.a
		if isMerged[l.a] {
			other = l.b
		}
		if isMerged[other] {
			continue
		}
		a, b := winner, other
		if b < a {
			a, b = b, a
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO person_links (id, profile_id, person_a, person_b, relation, status, confidence, source, model, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, l.id, profileID, a, b, l.relation, l.status, l.confidence, l.source, l.model, l.created, l.updated); err != nil {
			return 0, fmt.Errorf("re-pointing person_links: %w", err)
		}
		moved++
	}
	return moved, nil
}
