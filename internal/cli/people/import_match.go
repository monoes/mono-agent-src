package people

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
)

// matchIndex maps the --match-on values of the profile's people to their ids,
// read once per import: peoplecontact.FindMatch scans every person's list for
// each value, which is too slow for thousands of rows. It follows FindMatch:
// values compare normalized, and the oldest person holding a value wins.
type matchIndex struct {
	matchOn string
	ids     map[string]string
}

// matchKey is the form a value of matchOn is compared in, "" for none.
func matchKey(matchOn, v string) string {
	switch matchOn {
	case "email":
		return peoplecontact.NormalizeEmail(v)
	case "phone":
		return peoplecontact.NormalizePhone(v)
	}
	return strings.TrimSpace(v)
}

// loadMatchIndex reads the matchOn values of every person of profileID.
func loadMatchIndex(ctx context.Context, tx *sql.Tx, profileID, matchOn string) (*matchIndex, error) {
	col := map[string]string{"email": "emails", "phone": "phones", "external_id": "external_id"}[matchOn]
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(`+col+`,'') FROM people
		WHERE profile_id = ? ORDER BY created_at, id`, profileID)
	if err != nil {
		return nil, fmt.Errorf("reading people to match on %s: %w", matchOn, err)
	}
	defer rows.Close()
	idx := &matchIndex{matchOn: matchOn, ids: map[string]string{}}
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			return nil, fmt.Errorf("reading people to match on %s: %w", matchOn, err)
		}
		values := []string{v}
		if matchOn != "external_id" {
			values = jsonList(v)
		}
		idx.add(id, values)
	}
	return idx, rows.Err()
}

// add records that person id holds values, unless an older person does.
func (m *matchIndex) add(id string, values []string) {
	for _, v := range values {
		if k := matchKey(m.matchOn, v); k != "" {
			if _, taken := m.ids[k]; !taken {
				m.ids[k] = id
			}
		}
	}
}

// find is the id of the person holding one of values, or "".
func (m *matchIndex) find(values []string) string {
	for _, v := range values {
		if id := m.ids[matchKey(m.matchOn, v)]; id != "" {
			return id
		}
	}
	return ""
}

// rowValues are the values of the row c that --match-on compares.
func (m *matchIndex) rowValues(c contactRow) []string {
	switch m.matchOn {
	case "email":
		return c.emails
	case "phone":
		return c.phones
	}
	if v := c.text["external_id"]; v != "" {
		return []string{v}
	}
	return nil
}
