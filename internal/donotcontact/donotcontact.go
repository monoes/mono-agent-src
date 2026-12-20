// Package donotcontact finds the people a send must not reach (#1929): a
// person is suppressed when people.suppressed is set or their consent is
// withdrawn; unknown consent does not block. The rule itself is
// peoplecontact's (Suppressed, MatchClause); this package finds the person
// behind an id, an address, a phone, a platform handle or a synced message,
// and words the refusal with their name.
//
// Every send path asks here: the send guard (internal/hilsend), the browser
// nodes for their target lists (internal/nodes), the Gmail reply
// (internal/nodes/service) and the people commands (internal/cli/people).
package donotcontact

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/storage"
)

// Querier is what the lookups need: a *sql.DB, *sql.Tx or *sql.Conn.
type Querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

// Block is one person a send must not reach.
type Block struct {
	PersonID  string
	Name      string // full name, else username, else id
	Withdrawn bool   // consent withdrawn (and not marked do-not-contact)
	ConsentAt string // when consent was withdrawn, YYYY-MM-DD, or ""
}

// Error is the neutral refusal: "<name> is marked do-not-contact" or
// "<name> withdrew consent on <date>".
func (b *Block) Error() string {
	switch {
	case !b.Withdrawn:
		return b.Name + " is marked do-not-contact"
	case b.ConsentAt != "":
		return b.Name + " withdrew consent on " + b.ConsentAt
	}
	return b.Name + " withdrew consent"
}

// Refusal joins blocks into one error for a send that is not made, or nil.
func Refusal(blocks []*Block) error {
	if len(blocks) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var parts []string
	for _, b := range blocks {
		if msg := b.Error(); !seen[msg] {
			seen[msg] = true
			parts = append(parts, msg)
		}
	}
	return &RefusalError{Blocks: blocks, msg: "not sent: " + strings.Join(parts, "; ")}
}

// RefusalError is a send refused because a recipient must not be contacted.
type RefusalError struct {
	Blocks []*Block
	msg    string
}

func (e *RefusalError) Error() string { return e.msg }

// DoNotContact marks the error for the workflow engine, which skips the item
// of a per-item send that gets it and goes on with the others.
func (e *RefusalError) DoNotContact() {}

// suppressedRow is the condition of a suppressed person, as peoplecontact
// rules it.
const suppressedRow = `(COALESCE(suppressed, 0) != 0 OR LOWER(COALESCE(consent, '')) = '` + peoplecontact.ConsentWithdrawn + `')`

// Person is the block of the person with id personID, or nil when they may
// be contacted or do not exist. The id is not scoped to a profile: a
// suppressed person stays suppressed whoever names them.
func Person(ctx context.Context, q Querier, personID string) (*Block, error) {
	if strings.TrimSpace(personID) == "" {
		return nil, nil
	}
	ok, _, err := peoplecontact.Suppressed(ctx, q, personID)
	if err != nil || !ok {
		return nil, schemaless(err)
	}
	return describe(ctx, q, personID)
}

// describe reads who personID is and why they are suppressed.
func describe(ctx context.Context, q Querier, personID string) (*Block, error) {
	var name, user string
	var suppressed int
	var consentAt sql.NullString
	err := q.QueryRowContext(ctx, `SELECT COALESCE(full_name, ''), COALESCE(platform_username, ''), COALESCE(suppressed, 0), consent_at
		FROM people WHERE id = ?`, personID).Scan(&name, &user, &suppressed, &consentAt)
	if err != nil {
		return nil, fmt.Errorf("reading person %s: %w", personID, err)
	}
	b := &Block{PersonID: personID, Name: firstNonEmpty(strings.TrimSpace(name), strings.TrimSpace(user), personID), Withdrawn: suppressed == 0}
	if b.Withdrawn && consentAt.Valid {
		b.ConsentAt = day(consentAt.String)
	}
	return b, nil
}

// day is a stored timestamp as YYYY-MM-DD, or the text as it is.
func day(s string) string {
	s = strings.TrimSpace(s)
	if t, ok := storage.ParseStoredTime(s); ok {
		return t.Format("2006-01-02")
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	return s
}

// first is the first suppressed person a query finds, or nil.
func first(ctx context.Context, q Querier, query string, args ...any) (*Block, error) {
	var id string
	err := q.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, schemaless(err)
	}
	return describe(ctx, q, id)
}

// Address is the block of a suppressed person of the profile who holds the
// email address addr: in their emails, as their username (a contact made
// from a mailbox) or in their contact details.
func Address(ctx context.Context, q Querier, profileID, addr string) (*Block, error) {
	a := peoplecontact.NormalizeEmail(bareAddress(addr))
	if a == "" {
		return nil, nil
	}
	match, _, _ := peoplecontact.MatchClause("email", a)
	b, err := first(ctx, q, `SELECT id FROM people WHERE profile_id = ? AND `+suppressedRow+
		` AND (`+match+` OR LOWER(TRIM(platform_username)) = ?) ORDER BY id LIMIT 1`, profileID, a, a)
	if b != nil || err != nil {
		return b, err
	}
	// contact_details is free text: a LIKE finds candidates, the whole
	// address must then be one of its addresses (da@x is not ada@x).
	rows, err := q.QueryContext(ctx, `SELECT id, COALESCE(contact_details, '') FROM people WHERE profile_id = ? AND `+suppressedRow+
		` AND LOWER(contact_details) LIKE ? ESCAPE '\' LIMIT 50`, profileID, "%"+escapeLike(a)+"%")
	if err != nil {
		return nil, schemaless(err)
	}
	var hit string
	for rows.Next() && hit == "" {
		var id, details string
		if rows.Scan(&id, &details) != nil {
			continue
		}
		for _, found := range emailRE.FindAllString(details, -1) {
			if strings.EqualFold(found, a) {
				hit = id
				break
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, schemaless(err)
	}
	if hit == "" {
		return nil, nil
	}
	return describe(ctx, q, hit)
}

// Phone is the block of a suppressed person of the profile one of whose
// phones is phone.
func Phone(ctx context.Context, q Querier, profileID, phone string) (*Block, error) {
	match, arg, _ := peoplecontact.MatchClause("phone", phone)
	if arg == "" {
		return nil, nil
	}
	return first(ctx, q, `SELECT id FROM people WHERE profile_id = ? AND `+suppressedRow+` AND `+match+` ORDER BY id LIMIT 1`, profileID, arg)
}

// Handle is the block of a suppressed person of the profile on platform
// whose username or profile URL is ref (a username, "@user" or a URL).
func Handle(ctx context.Context, q Querier, profileID, platform, ref string) (*Block, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, nil
	}
	user := strings.TrimPrefix(LastSegment(ref), "@")
	url := strings.TrimRight(strings.ToLower(ref), "/")
	return first(ctx, q, `SELECT id FROM people WHERE profile_id = ? AND `+suppressedRow+
		` AND (LOWER(platform) = LOWER(?) OR ? = '') AND (LOWER(platform_username) = LOWER(?) OR RTRIM(LOWER(COALESCE(profile_url, '')), '/') = ?)
		ORDER BY id LIMIT 1`, profileID, platform, platform, user, url)
}

// Name is the block of a suppressed person of the profile on platform whose
// full name is name, for a conversation or a post known only by the name it
// shows. A name is not unique: two people who share it are both matched, so
// the one who may be contacted is skipped too. Not reaching someone is the
// safe side of that.
func Name(ctx context.Context, q Querier, profileID, platform, name string) (*Block, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	return first(ctx, q, `SELECT id FROM people WHERE profile_id = ? AND `+suppressedRow+
		` AND (LOWER(platform) = LOWER(?) OR ? = '') AND LOWER(TRIM(full_name)) = LOWER(?) ORDER BY id LIMIT 1`, profileID, platform, platform, name)
}

// ExternalID is the block of a suppressed person of the profile on platform
// whose stored external id is id (a Telegram chat id kept apart from the
// username), or nil.
func ExternalID(ctx context.Context, q Querier, profileID, platform, id string) (*Block, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.TrimSpace(platform) == "" {
		return nil, nil
	}
	return first(ctx, q, `SELECT id FROM people WHERE profile_id = ? AND `+suppressedRow+
		` AND LOWER(platform) = LOWER(?) AND external_id = ? ORDER BY id LIMIT 1`, profileID, platform, id)
}

// Message is the block of the person a synced message of the profile with
// the mailbox id externalID belongs to (what a reply or a draft send
// reaches), or nil when no such message is known.
func Message(ctx context.Context, q Querier, profileID, externalID string) (*Block, error) {
	if strings.TrimSpace(externalID) == "" {
		return nil, nil
	}
	var personID string
	err := q.QueryRowContext(ctx, `SELECT person_id FROM person_messages WHERE profile_id = ? AND external_id = ? ORDER BY id LIMIT 1`,
		profileID, externalID).Scan(&personID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, schemaless(err)
	}
	return Person(ctx, q, personID)
}

// schemaless drops the error of a database that predates the contact
// fields (migration 179) or People itself: no one in it can be marked, so
// nothing is blocked. Every other error stands, and the caller refuses.
func schemaless(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "no such column") || strings.Contains(msg, "no such table") {
		return nil
	}
	return err
}

var emailRE = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// Addresses are the email addresses in s ("Ada <ada@x.example>, b@y.example").
func Addresses(s string) []string { return emailRE.FindAllString(s, -1) }

// bareAddress is the address in "Name <a@b>", or s.
func bareAddress(s string) string {
	if m := emailRE.FindString(s); m != "" {
		return m
	}
	return s
}

// LastSegment is the username at the end of a profile URL, or s itself.
func LastSegment(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		if j := strings.IndexAny(rest, "?#"); j >= 0 {
			rest = rest[:j]
		}
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) > 1 {
			return parts[len(parts)-1]
		}
		return ""
	}
	return s
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}
