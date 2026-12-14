package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/monoes/mono-agent/internal/dbconn"
	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/peoplepatch"
	"github.com/monoes/mono-agent/internal/peoplereview"
	"github.com/monoes/mono-agent/internal/storage"
)

// contactSummary is the contact fields of a row of the people list (#1929).
type contactSummary struct {
	Kind       string   `json:"kind,omitempty"`
	Emails     []string `json:"emails,omitempty"`
	Phones     []string `json:"phones,omitempty"`
	Company    string   `json:"company,omitempty"`
	City       string   `json:"city,omitempty"`
	Country    string   `json:"country,omitempty"`
	ExternalID string   `json:"external_id,omitempty"`
	Source     string   `json:"source,omitempty"`
	Consent    string   `json:"consent,omitempty"`
	Suppressed bool     `json:"suppressed,omitempty"`
}

// contactListColumns are the contact columns of the people list, in the order
// scanContact reads them.
const contactListColumns = `COALESCE(kind,''), COALESCE(emails,''), COALESCE(phones,''), COALESCE(company,''),
	COALESCE(city,''), COALESCE(country,''), COALESCE(external_id,''), COALESCE(source,''), COALESCE(consent,''),
	COALESCE(suppressed,0) != 0`

// scanContact is the scan destinations for contactListColumns and what turns
// them into the summary.
func scanContact(c *contactSummary) ([]any, func()) {
	var emails, phones string
	dest := []any{&c.Kind, &emails, &phones, &c.Company, &c.City, &c.Country, &c.ExternalID, &c.Source, &c.Consent, &c.Suppressed}
	return dest, func() {
		_ = json.Unmarshal([]byte(emails), &c.Emails)
		_ = json.Unmarshal([]byte(phones), &c.Phones)
	}
}

// addContactFields puts the contact fields of the person into doc.
func addContactFields(db *sql.DB, profileID, personID string, doc map[string]interface{}) error {
	p, ok, err := peoplepatch.Load(context.Background(), db, profileID, personID)
	if err != nil || !ok {
		return err
	}
	doc["kind"] = p.Kind
	doc["emails"], doc["phones"] = nonNil(p.Emails), nonNil(p.Phones)
	doc["address"], doc["city"], doc["country"], doc["company"] = p.Address, p.City, p.Country, p.Company
	doc["external_id"], doc["source"], doc["consent"], doc["suppressed"] = p.ExternalID, p.Source, p.Consent, p.Suppressed
	custom := p.CustomFields
	if custom == nil {
		custom = map[string]string{}
	}
	doc["custom_fields"] = custom
	if p.ConsentAt != nil {
		doc["consent_at"] = p.ConsentAt.Format(time.RFC3339)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// upsertPersonArgs is a patch: a field the call leaves out (or sends as null)
// is nil and keeps its stored value; one named empty is cleared. The contact
// fields (peoplepatch.Keys) are read from the same object.
type upsertPersonArgs struct {
	PlatformUsername string  `json:"platform_username"`
	Platform         string  `json:"platform"`
	FullName         *string `json:"full_name"`
	Category         *string `json:"category"`
	JobTitle         *string `json:"job_title"`
	Introduction     *string `json:"introduction"`
	MatchOn          string  `json:"match_on"`
}

// ErrInvalidArgs is an upsert_person call whose arguments are not valid.
var ErrInvalidArgs = errors.New("invalid args")

// UpsertArgKeys are the keys an upsert_person call may hold.
var UpsertArgKeys = append([]string{"platform_username", "platform", "full_name", "category", "job_title",
	"introduction", "match_on"}, peoplepatch.Keys...)

// upsertPerson is the chat's and the MCP server's way to save a person. A
// model drives it, so it never approves anyone for outreach: only the user
// does (peoplereview.NotOperatorCategory), and it never makes a person
// contactable again (peoplepatch.GuardNotOperator).
func (mt *MonoagentTools) upsertPerson(args string) (string, error) {
	id, err := UpsertPerson(context.Background(), mt.db, mt.ProfileID(), []byte(args), "the chat or an agent's tool call")
	if err != nil {
		return "", err
	}
	return marshalJSON(map[string]interface{}{"person_id": id})
}

// UpsertPerson is upsert_person for profileID: it creates the person args
// names, or changes the fields args names, and returns the person's id. who
// says who writes (never the user): the write is refused when it would
// approve a person for outreach (peoplereview.ErrNotOperator) or lift a
// do-not-contact mark (peoplepatch.ErrNotOperator).
func UpsertPerson(ctx context.Context, db *sql.DB, profileID string, args []byte, who string) (string, error) {
	var a upsertPersonArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	var m map[string]any
	if err := json.Unmarshal(args, &m); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	patch, err := peoplepatch.Decode(m, false)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	if a.MatchOn, err = peoplepatch.ParseMatchOn(a.MatchOn); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	var id string
	// One write transaction: the checks read the row they then change.
	err = dbconn.WithWriteTx(ctx, db, func(conn *sql.Conn) error {
		var err error
		id, err = writePerson(dbconn.ConnTx{Ctx: ctx, Conn: conn}, profileID, a, patch, who)
		return err
	})
	return id, err
}

// resolveIdentity fills in the platform and username of the person a names:
// the person match_on finds, else the names a gives, else a generic contact
// keyed by its external id, email, phone or website.
func resolveIdentity(tx dbconn.ConnTx, profileID string, a *upsertPersonArgs, patch peoplepatch.Patch) error {
	if a.MatchOn != "" {
		value := patch.Key(a.MatchOn)
		if value == "" {
			return fmt.Errorf("%w: match_on %s needs the %s field", ErrInvalidArgs, a.MatchOn, map[string]string{
				"email": "emails", "phone": "phones", "external_id": "external_id"}[a.MatchOn])
		}
		id, err := peoplecontact.FindMatch(tx.Ctx, tx, profileID, a.MatchOn, value)
		if err != nil {
			return err
		}
		if id != "" {
			return tx.QueryRow(`SELECT platform, platform_username FROM people WHERE id = ? AND profile_id = ?`, id, profileID).
				Scan(&a.Platform, &a.PlatformUsername)
		}
	}
	a.Platform = strings.TrimSpace(a.Platform)
	if a.Platform == "" {
		a.Platform = peoplecontact.PlatformGeneric
	}
	if a.PlatformUsername == "" && strings.EqualFold(a.Platform, peoplecontact.PlatformGeneric) {
		a.PlatformUsername = patch.GenericUsername()
	}
	if a.PlatformUsername == "" {
		return fmt.Errorf("%w: name platform_username, or (for a contact with no social platform) give external_id, emails, phones or website", ErrInvalidArgs)
	}
	return nil
}

// writePerson creates the person a names, or changes the columns it names.
func writePerson(tx dbconn.ConnTx, profileID string, a upsertPersonArgs, patch peoplepatch.Patch, who string) (string, error) {
	if err := resolveIdentity(tx, profileID, &a, patch); err != nil {
		return "", err
	}
	// A person stored under another spelling of the platform is the same
	// person: update that row, keep its spelling; a new one gets the
	// canonical spelling.
	platform, err := storage.ResolvePlatform(tx, profileID, a.Platform, a.PlatformUsername)
	if err != nil {
		return "", err
	}
	stored, err := peoplereview.StoredPerson(tx.Ctx, tx, profileID, platform, a.PlatformUsername)
	if err != nil {
		return "", err
	}
	// What the row holds after the write.
	category, intro := stored.Category, stored.Introduction
	if a.Category != nil {
		category = *a.Category
	}
	if a.Introduction != nil {
		intro = *a.Introduction
	}
	named := a.Category != nil && *a.Category != ""
	final, err := peoplereview.NotOperatorCategory(stored, category, named, intro, who)
	if err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRow(
		`SELECT id FROM people WHERE platform_username = ? AND platform = ? AND profile_id = ?`,
		a.PlatformUsername, platform, profileID,
	).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("lookup person: %w", err)
	}
	contact, err := peoplepatch.StoredState(tx.Ctx, tx, profileID, id)
	if err != nil {
		return "", err
	}
	if err := peoplepatch.GuardNotOperator(contact, patch, who); err != nil {
		return "", err
	}
	if id == "" {
		id = "person-" + uuid.New().String()
		if _, err := tx.Exec(
			`INSERT INTO people (id, platform_username, platform, full_name, category, job_title, introduction, profile_id, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
			id, a.PlatformUsername, platform, deref(a.FullName), final, deref(a.JobTitle), intro, profileID); err != nil {
			return "", fmt.Errorf("insert person: %w", err)
		}
	} else {
		sets, params := []string{"updated_at = CURRENT_TIMESTAMP"}, []interface{}{}
		set := func(column string, v *string) {
			if v != nil {
				sets, params = append(sets, column+" = ?"), append(params, *v)
			}
		}
		set("full_name", a.FullName)
		set("job_title", a.JobTitle)
		set("introduction", a.Introduction)
		// A new text for an approved person queues them, named or not.
		if a.Category != nil || final != stored.Category {
			set("category", &final)
		}
		if _, err := tx.Exec(
			`UPDATE people SET `+strings.Join(sets, ", ")+` WHERE id = ? AND profile_id = ?`,
			append(params, id, profileID)...); err != nil {
			return "", fmt.Errorf("update person: %w", err)
		}
	}
	if err := peoplepatch.Apply(tx.Ctx, tx, profileID, id, patch); err != nil {
		return "", err
	}
	return id, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// UpsertPersonDescription and UpsertPersonParams are upsert_person's (and the
// MCP server's person_upsert) description and JSON-schema properties.
const UpsertPersonDescription = "Create a person or contact, or update one. The person is found by match_on (email, phone or external_id) " +
	"when given, else by platform_username+platform. platform is optional: without it the contact is GENERIC (no social platform) " +
	"and its username is its external_id, first email, first phone or website host. An update changes only the fields you pass " +
	"(an empty string clears a text field); emails, phones and custom_fields are merged with what is stored. " +
	"A new introduction for an approved person puts them back in the review queue. You may mark a person suppressed (do not contact) " +
	"or their consent withdrawn, but not the reverse, and not consent granted: only the user records those."

// UpsertPersonParams returns the properties of upsert_person's parameters.
func UpsertPersonParams() map[string]interface{} {
	list := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": desc}
	}
	return map[string]interface{}{
		"platform_username": strParam("Username on the platform (optional for a GENERIC contact)"),
		"platform":          strParam("Platform, e.g. instagram, linkedin; omit for a contact with no social platform (GENERIC)"),
		"match_on":          strParam("Optional: email, phone or external_id. Update the stored person whose field matches (the first email or phone given) instead of matching by username"),
		"full_name":         strParam("Optional full name (omit to leave unchanged)"),
		"category":          strParam("Optional category (omit to leave unchanged)"),
		"job_title":         strParam("Optional job title (omit to leave unchanged)"),
		"introduction":      strParam("Optional drafted outreach message, not the profile bio (omit to leave unchanged)"),
		"emails":            list("Optional email addresses, merged with the stored ones (a single string is accepted too)"),
		"phones":            list("Optional phone numbers, merged with the stored ones (a single string is accepted too)"),
		"website":           strParam("Optional website"),
		"address":           strParam("Optional street address"),
		"city":              strParam("Optional city"),
		"country":           strParam("Optional country"),
		"company":           strParam("Optional company or organisation"),
		"external_id":       strParam("Optional id of the contact in the system it came from (a directory listing, a CRM)"),
		"custom_fields":     map[string]interface{}{"type": "object", "description": "Optional key/value text pairs, merged by key with the stored ones"},
		"source":            strParam("Optional: where the contact came from, e.g. signup, crawl, inbox"),
		"consent":           strParam("Optional: unknown or withdrawn (granted is recorded by the user only)"),
		"consent_at":        strParam("Optional: when consent was given or withdrawn (RFC 3339 time or YYYY-MM-DD)"),
		"suppressed":        boolParam("Optional: true marks the person do-not-contact (only the user clears it)"),
		"kind":              strParam("Optional: person or company"),
	}
}
