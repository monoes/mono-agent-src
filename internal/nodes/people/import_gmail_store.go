package peoplenodes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/monoes/mono-agent/internal/dbconn"
	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/storage"
)

// The People side of people.import_gmail_contacts.

// Custom fields an import sets on each contact.
const (
	gmailFieldLastMessage = "gmail_last_message_at"
	gmailFieldThreads     = "gmail_thread_count"
	gmailFieldMessages    = "gmail_message_count"
)

// gmailImportSource is the source of a contact an import creates.
const gmailImportSource = "inbox"

// gmailImportDB is what the writes need: a *sql.DB (dry run) or a *sql.Tx.
type gmailImportDB interface {
	peoplecontact.Querier
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

// errGmailStoredJSON marks a person whose stored emails or custom fields
// are not valid JSON: it is skipped rather than overwritten.
var errGmailStoredJSON = errors.New("its stored emails or custom fields are not valid JSON; left as it is")

// writeGmailSenders decides each sender's action and, unless dryRun, writes
// all of them in one BEGIN IMMEDIATE write transaction.
func writeGmailSenders(ctx context.Context, db *sql.DB, profileID, self string, senders []*gmailSenderAgg, dryRun bool) error {
	if dryRun {
		return writeGmailSendersOn(ctx, db, profileID, self, senders, true)
	}
	return dbconn.WithWriteTx(ctx, db, func(conn *sql.Conn) error {
		return writeGmailSendersOn(ctx, conn, profileID, self, senders, false)
	})
}

func writeGmailSendersOn(ctx context.Context, q gmailImportDB, profileID, self string, senders []*gmailSenderAgg, dryRun bool) error {
	now := time.Now().UTC()
	for _, s := range senders {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case self != "" && s.Email == self:
			s.Action, s.Reason = "skipped", "the account's own address"
			continue
		case isAutomatedSender(s.Email):
			s.Action, s.Reason = "skipped", "automated sender"
			continue
		}
		id, err := findGmailPerson(ctx, q, profileID, s.Email)
		if err != nil {
			return err
		}
		if id != "" {
			s.PersonID, s.Action = id, "merged"
			if dryRun {
				continue
			}
			if err := mergeGmailSender(ctx, q, id, s, now); errors.Is(err, errGmailStoredJSON) {
				s.Action, s.Reason = "skipped", "person "+id+": "+err.Error()
			} else if err != nil {
				return err
			}
			continue
		}
		s.Action = "created"
		if dryRun {
			continue
		}
		if s.PersonID, err = createGmailSender(ctx, q, profileID, s, now); err != nil {
			return err
		}
	}
	return nil
}

// findGmailPerson is the person of the profile holding addr: in its emails
// (peoplecontact.FindMatch), else as the username of an email-platform row
// (people.sync_outlook_message's) or a generic contact written before it had
// an emails list.
func findGmailPerson(ctx context.Context, q gmailImportDB, profileID, addr string) (string, error) {
	id, err := peoplecontact.FindMatch(ctx, q, profileID, "email", addr)
	if err != nil || id != "" {
		return id, err
	}
	err = q.QueryRowContext(ctx, `SELECT id FROM people WHERE profile_id = ?
		AND LOWER(platform) IN ('email', LOWER(?)) AND LOWER(platform_username) = ?
		ORDER BY created_at, id LIMIT 1`, profileID, peoplecontact.PlatformGeneric, addr).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("looking up %s: %w", addr, err)
	}
	return id, nil
}

// createGmailSender inserts a generic contact for s and returns its id.
func createGmailSender(ctx context.Context, q gmailImportDB, profileID string, s *gmailSenderAgg, now time.Time) (string, error) {
	emails, _ := json.Marshal([]string{s.Email})
	custom, _ := json.Marshal(gmailCustomFields(map[string]interface{}{}, s))
	id := storage.NewID()
	var name interface{}
	if s.Name != "" {
		name = s.Name
	}
	_, err := q.ExecContext(ctx, `INSERT INTO people (id, platform_username, platform, full_name,
		emails, custom_fields, source, consent, profile_id, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		id, peoplecontact.GenericUsername("", []string{s.Email}, nil, ""), peoplecontact.PlatformGeneric, name,
		string(emails), string(custom), gmailImportSource, peoplecontact.ConsentUnknown, profileID, now, now)
	if err != nil {
		return "", fmt.Errorf("creating contact %s: %w", s.Email, err)
	}
	return id, nil
}

// mergeGmailSender adds s's address and gmail_* fields to person id. A name
// is filled only when the person has none; consent, suppression and source
// are never touched.
func mergeGmailSender(ctx context.Context, q gmailImportDB, id string, s *gmailSenderAgg, now time.Time) error {
	var emailsRaw, customRaw, name sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT emails, custom_fields, full_name FROM people WHERE id = ?`, id).
		Scan(&emailsRaw, &customRaw, &name); err != nil {
		return fmt.Errorf("reading person %s: %w", id, err)
	}
	var emails []string
	if emailsRaw.String != "" {
		if err := json.Unmarshal([]byte(emailsRaw.String), &emails); err != nil {
			return errGmailStoredJSON
		}
	}
	custom := map[string]interface{}{}
	if customRaw.String != "" {
		if err := json.Unmarshal([]byte(customRaw.String), &custom); err != nil {
			return errGmailStoredJSON
		}
		if custom == nil { // stored "null"
			custom = map[string]interface{}{}
		}
	}
	has := false
	for _, e := range emails {
		if peoplecontact.NormalizeEmail(e) == s.Email {
			has = true
			break
		}
	}
	if !has {
		emails = append(emails, s.Email)
	}
	newName := name.String
	if newName == "" {
		newName = s.Name
	}
	var nameArg interface{}
	if newName != "" {
		nameArg = newName
	}
	emailsJSON, _ := json.Marshal(emails)
	customJSON, _ := json.Marshal(gmailCustomFields(custom, s))
	if _, err := q.ExecContext(ctx, `UPDATE people SET emails = ?, custom_fields = ?, full_name = ?, updated_at = ? WHERE id = ?`,
		string(emailsJSON), string(customJSON), nameArg, now, id); err != nil {
		return fmt.Errorf("merging %s into person %s: %w", s.Email, id, err)
	}
	return nil
}

// gmailCustomFields sets the gmail_* fields of s on custom (string values,
// as custom_fields holds them). A value already stored that is later or
// larger is kept, so a narrower re-run never moves them back.
func gmailCustomFields(custom map[string]interface{}, s *gmailSenderAgg) map[string]interface{} {
	if !s.LastMessageAt.IsZero() {
		last := s.LastMessageAt
		if old, ok := custom[gmailFieldLastMessage].(string); ok {
			if t, err := time.Parse(time.RFC3339, old); err == nil && t.After(last) {
				last = t
			}
		}
		custom[gmailFieldLastMessage] = last.UTC().Format(time.RFC3339)
	}
	for key, n := range map[string]int{gmailFieldThreads: s.ThreadCount, gmailFieldMessages: s.MessageCount} {
		if old := storedCount(custom[key]); old > n {
			n = old
		}
		custom[key] = strconv.Itoa(n)
	}
	return custom
}

// storedCount reads a count stored as a string or a JSON number; anything
// else is 0.
func storedCount(v interface{}) int {
	switch t := v.(type) {
	case string:
		n, _ := strconv.Atoi(t)
		return n
	case float64:
		return int(t)
	}
	return 0
}
