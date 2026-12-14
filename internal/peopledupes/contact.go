package peopledupes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/peoplepatch"
	"github.com/monoes/mono-agent/internal/storage"
)

// Groups by a contact field (#1929): rows of one profile that share a
// normalized email, phone or external id are one person, whatever their
// platform. A chain counts: A and B share an email, B and C a phone.
const (
	ReasonEmail      = "email"       // same email address in emails (or the username of platform email)
	ReasonPhone      = "phone"       // same phone number, compared normalized
	ReasonExternalID = "external_id" // same external id
)

// contactRow is the contact state of one people row.
type contactRow struct {
	emails, phones []string
	externalID     string
	custom         map[string]string
	consent        string
	consentAt      storage.NullStoredTime
	suppressed     bool
}

type contactQueryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func loadContacts(ctx context.Context, q contactQueryer, profileID string, ids []string) (map[string]contactRow, error) {
	query := `SELECT id, COALESCE(emails,''), COALESCE(phones,''), COALESCE(external_id,''), COALESCE(custom_fields,''),
		COALESCE(consent,''), CAST(consent_at AS TEXT), COALESCE(suppressed,0) FROM people WHERE profile_id = ?`
	args := []any{profileID}
	if ids != nil {
		query += " AND id IN (" + placeholders(len(ids)) + ")"
		args = append(args, strs(ids)...)
	}
	rs, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading contact fields: %w", err)
	}
	defer rs.Close()
	out := map[string]contactRow{}
	for rs.Next() {
		var id, emails, phones, custom string
		var c contactRow
		var suppressed int64
		if err := rs.Scan(&id, &emails, &phones, &c.externalID, &custom, &c.consent, &c.consentAt, &suppressed); err != nil {
			return nil, fmt.Errorf("reading contact fields: %w", err)
		}
		_ = json.Unmarshal([]byte(emails), &c.emails)
		_ = json.Unmarshal([]byte(phones), &c.phones)
		_ = json.Unmarshal([]byte(custom), &c.custom)
		c.externalID = strings.TrimSpace(c.externalID)
		c.suppressed = suppressed != 0
		out[id] = c
	}
	return out, rs.Err()
}

// groupRows groups rows by groupKey and, across that, by a shared email,
// phone or external id. It returns the groups by a key of their first member
// and the reason of each group that a contact field joined.
func groupRows(rows []row, contacts map[string]contactRow) (map[string][]row, map[string]string) {
	parent := make([]int, len(rows))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	why := map[int]string{} // root of a set joined by a contact key -> reason
	union := func(a, b int, reason string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra > rb {
			ra, rb = rb, ra
		}
		parent[rb] = ra
		if reason != "" {
			why[ra] = reason
		} else if r, ok := why[rb]; ok {
			why[ra] = r
		}
	}
	first := map[string]int{}
	join := func(i int, key, reason string) {
		if j, ok := first[key]; ok {
			union(j, i, reason)
		} else {
			first[key] = i
		}
	}
	for i, r := range rows {
		join(i, "case\x00"+groupKey(r.Platform, r.Username), "")
		c := contacts[r.ID]
		emails := append([]string{}, c.emails...)
		if isEmail(r.Platform) {
			emails = append(emails, r.Username)
		}
		for _, e := range emails {
			if n := peoplecontact.NormalizeEmail(e); n != "" {
				join(i, ReasonEmail+"\x00"+n, ReasonEmail)
			}
		}
		for _, p := range c.phones {
			if n := peoplecontact.NormalizePhone(p); n != "" {
				join(i, ReasonPhone+"\x00"+n, ReasonPhone)
			}
		}
		if c.externalID != "" {
			join(i, ReasonExternalID+"\x00"+c.externalID, ReasonExternalID)
		}
	}
	byKey := map[string][]row{}
	reasons := map[string]string{}
	keyOf := map[int]string{}
	for i, r := range rows {
		root := find(i)
		k, ok := keyOf[root]
		if !ok {
			k = groupKey(rows[root].Platform, rows[root].Username)
			if reason, joined := why[root]; joined {
				k = reason + "\x00" + groupKey(rows[root].Platform, rows[root].Username)
				reasons[k] = reason
			}
			keyOf[root] = k
		}
		byKey[k] = append(byKey[k], r)
	}
	return byKey, reasons
}

func isGeneric(platform string) bool {
	return strings.EqualFold(platform, peoplecontact.PlatformGeneric)
}

// identityConflict says why a group must be merged by hand: it holds two
// different people of a platform (two social profiles, or a profile and a
// mailbox) that only share a contact field. Merging would remove one of them.
func identityConflict(rs []row) string {
	seen := map[string]bool{}
	for _, r := range rs {
		if !isGeneric(r.Platform) {
			seen[groupKey(r.Platform, r.Username)] = true
		}
	}
	if len(seen) > 1 {
		return "two different profiles share an email, phone or external id: decide by hand"
	}
	return ""
}

// contactSets are the assignments that give the winner the contact fields of
// the merged rows: emails, phones and custom fields are merged (the winner's
// custom values win), the do-not-contact mark of any row is kept, and a
// withdrawn consent of any row is kept with its time; else the winner keeps
// its consent unless it is unknown and a loser has one.
func contactSets(win contactRow, losers []contactRow) ([]string, []any) {
	emails, phones := win.emails, win.phones
	custom := map[string]string{}
	for i := len(losers) - 1; i >= 0; i-- {
		custom = peoplepatch.MergeCustom(custom, losers[i].custom)
	}
	custom = peoplepatch.MergeCustom(custom, win.custom)
	suppressed := win.suppressed
	consent, consentAt := win.consent, win.consentAt
	for _, l := range losers {
		emails = peoplepatch.MergeEmails(emails, l.emails)
		phones = peoplepatch.MergePhones(phones, l.phones)
		suppressed = suppressed || l.suppressed
		switch {
		case strings.EqualFold(consent, peoplecontact.ConsentWithdrawn):
		case strings.EqualFold(l.consent, peoplecontact.ConsentWithdrawn),
			(consent == "" || strings.EqualFold(consent, peoplecontact.ConsentUnknown)) && l.consent != "" && !strings.EqualFold(l.consent, peoplecontact.ConsentUnknown):
			consent, consentAt = l.consent, l.consentAt
		}
	}
	var sets []string
	var args []any
	if !sameList(emails, win.emails) {
		sets, args = append(sets, "emails = ?"), append(args, jsonText(emails))
	}
	if !sameList(phones, win.phones) {
		sets, args = append(sets, "phones = ?"), append(args, jsonText(phones))
	}
	if len(custom) > len(win.custom) {
		sets, args = append(sets, "custom_fields = ?"), append(args, jsonText(custom))
	}
	if suppressed && !win.suppressed {
		sets, args = append(sets, "suppressed = ?"), append(args, 1)
	}
	if consent != win.consent {
		sets, args = append(sets, "consent = ?", "consent_at = ?"), append(args, consent, consentAt.Ptr())
	}
	return sets, args
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
