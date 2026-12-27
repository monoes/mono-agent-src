// Package peopledupes finds people stored twice and merges them: the same
// username under a platform spelled "instagram" and "INSTAGRAM" (the CLI
// import lowercases, workflow nodes uppercase), the same email address
// written with different case (platform "email") — the schema's
// UNIQUE(platform_username, platform, profile_id) is case-sensitive, so both
// slipped in — and rows that share a normalized email, phone or external id
// (contact.go).
//
// Find only reads. Apply merges each group in one transaction, after writing
// a JSON file with everything it is about to remove or re-point. No schema
// change: it uses UPDATE and DELETE on the existing tables.
package peopledupes

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Why a group is a group.
const (
	ReasonPlatformCase = "platform_case" // same username, platform differs only in case
	ReasonEmailCase    = "email_case"    // same email address, differs only in case
)

const (
	categoryApproved = "approved"
	categoryRejected = "rejected"
)

// Member is one row of a group, with what ranks it.
type Member struct {
	ID        string `json:"id"`
	Platform  string `json:"platform"`
	Username  string `json:"platform_username"`
	FullName  string `json:"full_name,omitempty"`
	Category  string `json:"category,omitempty"`
	Score     int    `json:"score"`    // how many data fields the row fills
	Messages  int    `json:"messages"` // person_messages rows
	Tags      int    `json:"tags"`
	CreatedAt string `json:"created_at,omitempty"`
}

// Group is one person stored more than once. Members is ordered best first;
// the first is the Winner.
type Group struct {
	Reason  string   `json:"reason"`
	Key     string   `json:"key"`
	Winner  string   `json:"winner"`
	Members []Member `json:"members"`
	// Repoint counts, per table, the rows that would really move to the
	// winner. Dropped counts the rows that point at a loser but would be
	// dropped with it instead, because the winner already has a row with the
	// same unique key (for a message: person, source and external id, so two
	// notes with an empty external id collide).
	Repoint map[string]int `json:"repoint"`
	Dropped map[string]int `json:"dropped,omitempty"`
	// Conflict is set when the group is not safe to merge unseen: one row
	// is approved and another rejected. Apply skips it.
	Conflict string `json:"conflict,omitempty"`
}

// Losers are the ids that would be merged into the winner.
func (g Group) Losers() []string {
	var ids []string
	for _, m := range g.Members {
		if m.ID != g.Winner {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// GroupResult is what Apply did with one group.
type GroupResult struct {
	Winner  string         `json:"winner"`
	Merged  int            `json:"merged"`            // people rows merged away
	Skipped string         `json:"skipped,omitempty"` // why the group was left alone
	Err     string         `json:"error,omitempty"`   // the group rolled back
	Moved   map[string]int `json:"moved,omitempty"`
}

// textFields are the people columns a loser can fill in on the winner when
// the winner has them empty.
var textFields = []string{"full_name", "image_url", "contact_details", "website", "follower_count",
	"introduction", "job_title", "profile_url", "headline", "location", "about", "experience",
	"education", "profile_details", "address", "city", "country", "company", "external_id", "source"}

// numFields are the integer columns; the merge keeps the largest.
var numFields = []string{"content_count", "following_count", "is_verified"}

type row struct {
	Member
	text map[string]string
	num  map[string]int64
}

func (r row) score() int {
	n := 0
	for _, f := range textFields {
		if strings.TrimSpace(r.text[f]) != "" {
			n++
		}
	}
	for _, f := range numFields {
		if r.num[f] > 0 {
			n++
		}
	}
	return n
}

func isEmail(platform string) bool { return strings.EqualFold(platform, "email") }

func groupKey(platform, username string) string {
	if isEmail(platform) {
		username = strings.ToLower(username)
	}
	return strings.ToUpper(platform) + "\x00" + username
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func loadRows(ctx context.Context, q queryer, profileID string, ids []string) ([]row, error) {
	cols := "id, platform, platform_username, COALESCE(category,''), COALESCE(CAST(created_at AS TEXT),'')"
	for _, f := range textFields {
		cols += ", COALESCE(CAST(" + f + " AS TEXT),'')"
	}
	for _, f := range numFields {
		cols += ", COALESCE(" + f + ",0)"
	}
	query := "SELECT " + cols + ` FROM people WHERE profile_id = ?`
	args := []any{profileID}
	if ids != nil {
		query += " AND id IN (" + placeholders(len(ids)) + ")"
		args = append(args, strs(ids)...)
	}
	rs, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading people: %w", err)
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		r := row{text: map[string]string{}, num: map[string]int64{}}
		dest := []any{&r.ID, &r.Platform, &r.Username, &r.Category, &r.CreatedAt}
		ts := make([]string, len(textFields))
		ns := make([]int64, len(numFields))
		for i := range ts {
			dest = append(dest, &ts[i])
		}
		for i := range ns {
			dest = append(dest, &ns[i])
		}
		if err := rs.Scan(dest...); err != nil {
			return nil, fmt.Errorf("reading a person: %w", err)
		}
		for i, f := range textFields {
			r.text[f] = ts[i]
		}
		for i, f := range numFields {
			r.num[f] = ns[i]
		}
		r.FullName = strings.TrimSpace(r.text["full_name"])
		r.Score = r.score()
		out = append(out, r)
	}
	return out, rs.Err()
}

func placeholders(n int) string {
	if n == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func strs(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// fkTarget is a column that references people(id).
type fkTarget struct{ table, column string }

func referencing(ctx context.Context, q queryer) ([]fkTarget, error) {
	rs, err := q.QueryContext(ctx, `SELECT m.name, f."from" FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table' AND f."table" = 'people' ORDER BY m.name, f."from"`)
	if err != nil {
		return nil, fmt.Errorf("listing the tables that point at people: %w", err)
	}
	defer rs.Close()
	var out []fkTarget
	for rs.Next() {
		var t fkTarget
		if err := rs.Scan(&t.table, &t.column); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rs.Err()
}

// Find lists the profile's duplicate groups. It changes nothing.
func Find(ctx context.Context, db *sql.DB, profileID string) ([]Group, error) {
	rows, err := loadRows(ctx, db, profileID, nil)
	if err != nil {
		return nil, err
	}
	contacts, err := loadContacts(ctx, db, profileID, nil)
	if err != nil {
		return nil, err
	}
	byKey, reasons := groupRows(rows, contacts)
	targets, err := referencing(ctx, db)
	if err != nil {
		return nil, err
	}
	var groups []Group
	for k, rs := range byKey {
		if len(rs) < 2 {
			continue
		}
		g := Group{Key: strings.ReplaceAll(k, "\x00", " "), Repoint: map[string]int{}}
		names := map[string]bool{}
		for i := range rs {
			names[rs[i].Username] = true
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM person_messages WHERE person_id = ?`, rs[i].ID).Scan(&rs[i].Messages); err != nil {
				return nil, err
			}
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM people_tags WHERE person_id = ?`, rs[i].ID).Scan(&rs[i].Tags); err != nil {
				return nil, err
			}
		}
		g.Reason = ReasonPlatformCase
		if isEmail(rs[0].Platform) && len(names) > 1 {
			g.Reason = ReasonEmailCase
		}
		if r, ok := reasons[k]; ok {
			g.Reason = r
		}
		sort.SliceStable(rs, func(i, j int) bool {
			a, b := rs[i], rs[j]
			switch {
			case isGeneric(a.Platform) != isGeneric(b.Platform):
				return !isGeneric(a.Platform) // a profile keeps its platform and username
			case a.Score != b.Score:
				return a.Score > b.Score
			case a.Messages+a.Tags != b.Messages+b.Tags:
				return a.Messages+a.Tags > b.Messages+b.Tags
			case a.CreatedAt != b.CreatedAt:
				return a.CreatedAt < b.CreatedAt
			}
			return a.ID < b.ID
		})
		approved, rejected := false, false
		for _, r := range rs {
			g.Members = append(g.Members, r.Member)
			approved = approved || r.Category == categoryApproved
			rejected = rejected || r.Category == categoryRejected
		}
		g.Winner = rs[0].ID
		if approved && rejected {
			g.Conflict = "one row is approved and another rejected: decide by hand"
		} else if c := identityConflict(rs, contacts, g.Reason); c != "" {
			g.Conflict = c
		}
		losers := g.Losers()
		sim, err := simulateRepoint(ctx, db, g, targets)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			k := t.table + "." + t.column
			var n int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.table+" WHERE "+t.column+" IN ("+placeholders(len(losers))+")", strs(losers)...).Scan(&n); err != nil {
				return nil, err
			}
			if n == 0 {
				continue
			}
			left := len(sim.left[k])
			if g.Repoint[k] = n - left; g.Repoint[k] == 0 {
				delete(g.Repoint, k)
			}
			if left > 0 {
				if g.Dropped == nil {
					g.Dropped = map[string]int{}
				}
				g.Dropped[k] = left
			}
		}
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Key < groups[j].Key })
	return groups, nil
}
