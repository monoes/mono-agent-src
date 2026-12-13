// Package peoplecontact holds the rules for the contact fields of people
// (migration 179, #1929): how emails and phones are normalized, what a
// consent value may be, which username a contact with no social platform
// gets, how a contact is matched by email, phone, external id or website, and
// whether a person or an address must not be contacted.
//
// It imports nothing of this module, so storage and the commands can both use
// it.
package peoplecontact

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
)

// PlatformGeneric is the platform of a contact that has no social platform:
// a business from a directory, an inbox sender, a sign-up. It is upper case,
// the canonical spelling storage.ResolvePlatform and people.save write;
// readers compare platforms case-insensitively.
const PlatformGeneric = "GENERIC"

// Consent values of people.consent.
const (
	ConsentUnknown   = "unknown"
	ConsentGranted   = "granted"
	ConsentWithdrawn = "withdrawn"
)

// Querier is what the lookups here need: a *sql.DB, *sql.Tx or *sql.Conn.
type Querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// NormalizeEmail trims s, strips a leading "mailto:" and lowercases it. It
// returns "" unless the result has exactly one '@' with text on both sides.
func NormalizeEmail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 7 && strings.EqualFold(s[:7], "mailto:") {
		s = strings.TrimSpace(s[7:])
	}
	s = strings.ToLower(s)
	at := strings.IndexByte(s, '@')
	if at <= 0 || at == len(s)-1 || strings.Count(s, "@") != 1 {
		return ""
	}
	return s
}

// NormalizePhone keeps a leading '+' and the digits of s. It returns "" when
// there are fewer than 5 digits.
func NormalizePhone(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	if strings.HasPrefix(s, "+") {
		b.WriteByte('+')
	}
	digits := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
			digits++
		}
	}
	if digits < 5 {
		return ""
	}
	return b.String()
}

// ParseConsent returns the consent value s names, case-insensitively; ""
// is "unknown".
func ParseConsent(s string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "":
		return ConsentUnknown, nil
	case ConsentUnknown, ConsentGranted, ConsentWithdrawn:
		return v, nil
	}
	return "", fmt.Errorf("consent %q: want unknown, granted or withdrawn", s)
}

// GenericUsername is the platform_username of a generic contact: its
// external id if set, else its first valid email, else its first valid
// phone, else the lowercased host of its website, else "".
func GenericUsername(externalID string, emails, phones []string, website string) string {
	if id := strings.TrimSpace(externalID); id != "" {
		return id
	}
	for _, e := range emails {
		if n := NormalizeEmail(e); n != "" {
			return n
		}
	}
	for _, p := range phones {
		if n := NormalizePhone(p); n != "" {
			return n
		}
	}
	return websiteHost(website)
}

func websiteHost(website string) string {
	w := strings.TrimSpace(website)
	if w == "" {
		return ""
	}
	if !strings.Contains(w, "://") {
		w = "http://" + w
	}
	u, err := url.Parse(w)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// NormalizeWebsite is the form websites are compared in by FindMatch:
// trimmed, lowercased, without trailing slashes.
func NormalizeWebsite(s string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), "/")
}

// jsonArray is a JSON array column, or [] when the stored text is not valid
// JSON, so one bad row cannot fail a whole lookup.
func jsonArray(col string) string {
	return "CASE WHEN json_valid(" + col + ") THEN " + col + " ELSE '[]' END"
}

// phoneSQL strips the usual phone separators in SQL. It is the SQL side of
// NormalizePhone for numbers written with spaces, '-', '(', ')', '.' or '/';
// other characters in a stored phone make it not match.
func phoneSQL(expr string) string {
	for _, sep := range []string{" ", "-", "(", ")", ".", "/"} {
		expr = "REPLACE(" + expr + ", '" + sep + "', '')"
	}
	return expr
}

// MatchClause is the SQL condition FindMatch puts on a people row (columns
// unqualified, so the query must read people without an alias) for matchOn
// and value, and the one argument it binds: "email" or "phone" (any entry of
// the person's emails or phones, compared normalized), "external_id" (exact)
// or "website" (compared by NormalizeWebsite). arg is "" when value
// normalizes to nothing.
//
// Phones are stored as given; the SQL side strips only the separators
// phoneSQL knows, so a stored number with other characters does not match.
func MatchClause(matchOn, value string) (clause, arg string, err error) {
	switch matchOn {
	case "email":
		return `EXISTS (SELECT 1 FROM json_each(` + jsonArray("emails") + `) e WHERE LOWER(TRIM(e.value)) = ?)`,
			NormalizeEmail(value), nil
	case "phone":
		return `EXISTS (SELECT 1 FROM json_each(` + jsonArray("phones") + `) e WHERE ` + phoneSQL("TRIM(e.value)") + ` = ?)`,
			NormalizePhone(value), nil
	case "external_id":
		return `external_id = ?`, strings.TrimSpace(value), nil
	case "website":
		return `RTRIM(LOWER(TRIM(website)), '/') = ?`, NormalizeWebsite(value), nil
	}
	return "", "", fmt.Errorf("match on %q: want email, phone, external_id or website", matchOn)
}

// FindMatch returns the id of the person of the profile whose matchOn field
// equals value (see MatchClause). The oldest match wins. It returns "" and
// no error when nothing matches or value normalizes to nothing; an unknown
// matchOn is an error.
func FindMatch(ctx context.Context, q Querier, profileID, matchOn, value string) (string, error) {
	where, arg, err := MatchClause(matchOn, value)
	if err != nil || arg == "" {
		return "", err
	}
	var id string
	err = q.QueryRowContext(ctx, `SELECT id FROM people WHERE profile_id = ? AND `+where+
		` ORDER BY created_at, id LIMIT 1`, profileID, arg).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("matching person by %s: %w", matchOn, err)
	}
	return id, nil
}

// Suppressed reports whether the person must not be contacted: marked
// suppressed, or consent withdrawn. Unknown consent is not suppressed. A
// person that does not exist is not suppressed.
func Suppressed(ctx context.Context, q Querier, personID string) (bool, string, error) {
	var suppressed int
	var consent string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(suppressed, 0), COALESCE(consent, '') FROM people WHERE id = ?`, personID).
		Scan(&suppressed, &consent)
	if err == sql.ErrNoRows {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("reading suppression of person %s: %w", personID, err)
	}
	ok, reason := suppressionReason(suppressed != 0, consent)
	return ok, reason, nil
}

func suppressionReason(suppressed bool, consent string) (bool, string) {
	switch {
	case suppressed:
		return true, "marked do-not-contact"
	case strings.EqualFold(consent, ConsentWithdrawn):
		return true, "consent withdrawn"
	}
	return false, ""
}

// SuppressedAddress reports whether any person of the profile holding email
// (compared normalized) is suppressed or has withdrawn consent.
func SuppressedAddress(ctx context.Context, q Querier, profileID, email string) (bool, string, error) {
	addr := NormalizeEmail(email)
	if addr == "" {
		return false, "", nil
	}
	var id string
	var suppressed int
	var consent string
	match, _, _ := MatchClause("email", addr)
	err := q.QueryRowContext(ctx, `SELECT id, COALESCE(suppressed, 0), COALESCE(consent, '') FROM people
		WHERE profile_id = ? AND (COALESCE(suppressed, 0) != 0 OR LOWER(consent) = 'withdrawn') AND `+match+`
		ORDER BY suppressed DESC, id LIMIT 1`, profileID, addr).Scan(&id, &suppressed, &consent)
	if err == sql.ErrNoRows {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("checking suppression of %s: %w", addr, err)
	}
	_, reason := suppressionReason(suppressed != 0, consent)
	return true, fmt.Sprintf("%s: person %s %s", addr, id, reason), nil
}
