// Package peoplepatch is how the write surfaces of the people CRM (the chat's
// and the MCP server's person tool, the HTTP API, the people.save node) take
// the contact fields of #1929: it decodes them from a JSON object, refuses
// what only the user may do when someone else writes, and merges them onto a
// stored person.
//
// Merge rules: emails, phones and custom fields are merged with what is
// stored (a new key of custom_fields overwrites that key only); a scalar field
// that is named overwrites, one left out keeps its value. Consent "unknown"
// never overwrites a stored consent, a write never lifts a do-not-contact
// mark, and a withdrawn consent (with its time) is never changed by a write,
// the user's included (as storage.UpsertPerson): only `people unsuppress` and
// `people consent` change them.
package peoplepatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/storage"
)

// Keys are the JSON keys Decode reads.
var Keys = []string{"emails", "phones", "website", "address", "city", "country", "company", "external_id",
	"custom_fields", "source", "consent", "consent_at", "suppressed", "kind"}

// Patch is the contact fields of one write. A nil field was not named.
type Patch struct {
	Emails, Phones                                                     []string
	Website, Address, City, Country, Company, ExternalID, Source, Kind *string
	CustomFields                                                       map[string]string
	Consent                                                            *string // a value ParseConsent accepts, lower case
	ConsentAt                                                          *time.Time
	Suppressed                                                         *bool
}

// Empty reports whether the patch names no field.
func (p Patch) Empty() bool {
	return p.Emails == nil && p.Phones == nil && p.Website == nil && p.Address == nil && p.City == nil &&
		p.Country == nil && p.Company == nil && p.ExternalID == nil && p.Source == nil && p.Kind == nil &&
		p.CustomFields == nil && p.Consent == nil && p.ConsentAt == nil && p.Suppressed == nil
}

// Key is the value of the field matchOn (email, phone or external_id) the
// patch carries: its first email or phone, or its external id.
func (p Patch) Key(matchOn string) string {
	switch matchOn {
	case "email":
		if len(p.Emails) > 0 {
			return p.Emails[0]
		}
	case "phone":
		if len(p.Phones) > 0 {
			return p.Phones[0]
		}
	case "external_id":
		if p.ExternalID != nil {
			return *p.ExternalID
		}
	}
	return ""
}

// GenericUsername is the username a generic contact with this patch gets
// (peoplecontact.GenericUsername), or "".
func (p Patch) GenericUsername() string {
	return peoplecontact.GenericUsername(deref(p.ExternalID), p.Emails, p.Phones, deref(p.Website))
}

// ParseMatchOn checks a match_on value: "", email, phone or external_id.
func ParseMatchOn(s string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "", "email", "phone", "external_id":
		return v, nil
	}
	return "", fmt.Errorf("match_on %q: want email, phone or external_id", s)
}

// Decode reads the contact fields from m. emails and phones take an array of
// strings or one string; custom_fields an object of strings (numbers and
// booleans are written as text); consent unknown, granted or withdrawn;
// consent_at an RFC 3339 time or a date (YYYY-MM-DD); suppressed a boolean;
// kind person or company. With skipEmpty, a field given as "" (or an empty
// list or object) counts as not named: a workflow item that lacks a value
// keeps the stored one.
func Decode(m map[string]any, skipEmpty bool) (Patch, error) {
	var p Patch
	var err error
	if p.Emails, err = list(m, "emails"); err != nil {
		return p, err
	}
	if p.Phones, err = list(m, "phones"); err != nil {
		return p, err
	}
	for key, dst := range map[string]**string{"website": &p.Website, "address": &p.Address, "city": &p.City,
		"country": &p.Country, "company": &p.Company, "external_id": &p.ExternalID, "source": &p.Source, "kind": &p.Kind} {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = strings.TrimSpace(x)
		case float64: // an id or a postcode read from JSON
			s = strconv.FormatFloat(x, 'f', -1, 64)
		default:
			return p, fmt.Errorf("%s must be a string", key)
		}
		if s == "" && skipEmpty {
			continue
		}
		*dst = &s
	}
	if p.Kind != nil {
		k := strings.ToLower(*p.Kind)
		if k != "person" && k != "company" {
			return p, fmt.Errorf("kind %q: want person or company", *p.Kind)
		}
		p.Kind = &k
	}
	if v, ok := m["custom_fields"]; ok && v != nil {
		obj, isObj := v.(map[string]any)
		if !isObj {
			return p, errors.New("custom_fields must be an object of key/value pairs")
		}
		p.CustomFields = map[string]string{}
		for k, val := range obj {
			k = strings.TrimSpace(k)
			if k == "" {
				return p, errors.New("custom_fields has an empty key")
			}
			switch x := val.(type) {
			case string:
				p.CustomFields[k] = x
			case float64, bool:
				p.CustomFields[k] = fmt.Sprint(x)
			case nil:
				p.CustomFields[k] = ""
			default:
				return p, fmt.Errorf("custom_fields.%s must be text, a number or a boolean", k)
			}
		}
	}
	if v, ok := m["consent"]; ok && v != nil {
		s, isStr := v.(string)
		if !isStr {
			return p, errors.New("consent must be a string: unknown, granted or withdrawn")
		}
		if !(skipEmpty && strings.TrimSpace(s) == "") {
			c, err := peoplecontact.ParseConsent(s)
			if err != nil {
				return p, err
			}
			p.Consent = &c
		}
	}
	if v, ok := m["consent_at"]; ok && v != nil {
		s, _ := v.(string)
		if s = strings.TrimSpace(s); s != "" {
			t, err := parseTime(s)
			if err != nil {
				return p, err
			}
			p.ConsentAt = &t
		}
	}
	if v, ok := m["suppressed"]; ok && v != nil {
		b, isBool := v.(bool)
		if !isBool {
			return p, errors.New("suppressed must be true or false")
		}
		p.Suppressed = &b
	}
	if skipEmpty {
		if len(p.Emails) == 0 {
			p.Emails = nil
		}
		if len(p.Phones) == 0 {
			p.Phones = nil
		}
		if len(p.CustomFields) == 0 {
			p.CustomFields = nil
		}
	}
	return p, nil
}

func list(m map[string]any, key string) ([]string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" {
			return []string{}, nil
		}
		return []string{strings.TrimSpace(x)}, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, isStr := e.(string)
			if !isStr {
				return nil, fmt.Errorf("%s must be a list of strings", key)
			}
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	case []string:
		return x, nil
	}
	return nil, fmt.Errorf("%s must be a string or a list of strings", key)
}

func parseTime(s string) (time.Time, error) {
	if t, ok := storage.ParseStoredTime(s); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("consent_at %q: want an RFC 3339 time or a date (YYYY-MM-DD)", s)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ErrNotOperator is a write by someone other than the user (an agent, the
// chat, an AI-started workflow run) that would make a person contactable
// again or record their consent: only the user does that.
var ErrNotOperator = errors.New("only the user records consent or lifts a do-not-contact mark")

// GuardDelete refuses, for a delete by who that is not the user's, deleting a
// person who is marked do-not-contact or whose consent is withdrawn: a new
// entry for them would start contactable, so the delete would lift the mark.
func GuardDelete(ctx context.Context, q peoplecontact.Querier, personID, who string) error {
	suppressed, reason, err := peoplecontact.Suppressed(ctx, q, personID)
	if err != nil {
		return err
	}
	if suppressed {
		return fmt.Errorf("%w: deleting person %s (%s) is not allowed from %s, as a new entry for them would start contactable; "+
			"the user deletes them in their own terminal", ErrNotOperator, personID, reason, who)
	}
	return nil
}

// Stored is the contact state of a person before a write.
type Stored struct {
	Found      bool
	Suppressed bool
	Consent    string
}

// KeptNote says what p asked to change of a do-not-contact state that Apply
// leaves as it is (a withdrawn consent or its time, a suppressed mark), "" for
// nothing. Only `people consent` and `people unsuppress` change those.
func KeptNote(st Stored, p Patch) string {
	var what []string
	if st.Found && strings.EqualFold(st.Consent, peoplecontact.ConsentWithdrawn) {
		if p.ConsentAt != nil || (p.Consent != nil && *p.Consent != peoplecontact.ConsentUnknown && *p.Consent != peoplecontact.ConsentWithdrawn) {
			what = append(what, "consent withdrawn")
		}
	}
	if st.Found && st.Suppressed && p.Suppressed != nil && !*p.Suppressed {
		what = append(what, "suppressed")
	}
	if len(what) == 0 {
		return ""
	}
	return "kept do-not-contact (" + strings.Join(what, ", ") + "); use people consent or people unsuppress to change it"
}

// GuardNotOperator refuses, for a write by who that is not the user's, a
// patch that would set consent to granted, move it away from withdrawn,
// clear suppressed, or set consent_at other than with a withdrawal. Marking
// a person suppressed or withdrawn (with its time) is allowed.
func GuardNotOperator(stored Stored, p Patch, who string) error {
	refuse := func(what string) error {
		return fmt.Errorf("%w: %s is not allowed from %s; the user changes it in their own terminal", ErrNotOperator, what, who)
	}
	if p.Suppressed != nil && !*p.Suppressed && stored.Found && stored.Suppressed {
		return refuse("clearing suppressed")
	}
	// consent_at goes only with a withdrawal: an agent may not date (or
	// backdate) a consent it may not record.
	if p.ConsentAt != nil && (p.Consent == nil || *p.Consent != peoplecontact.ConsentWithdrawn) {
		return refuse("setting consent_at without withdrawing consent")
	}
	if p.Consent != nil {
		switch {
		case *p.Consent == peoplecontact.ConsentGranted:
			return refuse("setting consent to granted")
		case stored.Found && strings.EqualFold(stored.Consent, peoplecontact.ConsentWithdrawn) && *p.Consent != peoplecontact.ConsentWithdrawn:
			return refuse("changing a withdrawn consent")
		}
	}
	return nil
}

// Querier is a *sql.Tx, *sql.DB or dbconn.ConnTx.
type Querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

// Load reads the contact fields of person id of profileID (and its website
// and kind); ok is false when there is no such person. A stored list or map
// that is not valid JSON reads as empty, and a consent_at that is not a time
// as unset.
func Load(ctx context.Context, q Querier, profileID, id string) (storage.Person, bool, error) {
	var p storage.Person
	var emails, phones, custom, consentAt string
	var suppressed int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(website,''), COALESCE(kind,''), COALESCE(emails,''), COALESCE(phones,''),
		COALESCE(address,''), COALESCE(city,''), COALESCE(country,''), COALESCE(company,''), COALESCE(external_id,''),
		COALESCE(custom_fields,''), COALESCE(source,''), COALESCE(consent,''), COALESCE(CAST(consent_at AS TEXT),''),
		COALESCE(suppressed,0) FROM people WHERE id = ? AND profile_id = ?`, id, profileID).Scan(
		&p.Website, &p.Kind, &emails, &phones, &p.Address, &p.City, &p.Country, &p.Company, &p.ExternalID,
		&custom, &p.Source, &p.Consent, &consentAt, &suppressed)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, fmt.Errorf("reading the contact fields of %s: %w", id, err)
	}
	_ = json.Unmarshal([]byte(emails), &p.Emails)
	_ = json.Unmarshal([]byte(phones), &p.Phones)
	_ = json.Unmarshal([]byte(custom), &p.CustomFields)
	if t, ok := StoredTime(consentAt); ok {
		p.ConsentAt = &t
	}
	p.Suppressed = suppressed != 0
	return p, true, nil
}

// StoredTime reads a time as SQLite holds it (storage.ParseStoredTime); ok
// is false for anything else.
func StoredTime(s string) (time.Time, bool) {
	return storage.ParseStoredTime(s)
}

// StoredState is the Stored of person id (Found false when there is none).
func StoredState(ctx context.Context, q Querier, profileID, id string) (Stored, error) {
	if id == "" {
		return Stored{}, nil
	}
	s := Stored{Found: true}
	err := q.QueryRowContext(ctx, `SELECT COALESCE(suppressed, 0) != 0, COALESCE(consent, '') FROM people WHERE id = ? AND profile_id = ?`,
		id, profileID).Scan(&s.Suppressed, &s.Consent)
	if errors.Is(err, sql.ErrNoRows) {
		return Stored{}, nil
	}
	if err != nil {
		return Stored{}, fmt.Errorf("reading the consent of %s: %w", id, err)
	}
	return s, nil
}

// Apply merges p onto person id of profileID and writes the result.
func Apply(ctx context.Context, q Querier, profileID, id string, p Patch) error {
	if p.Empty() {
		return nil
	}
	cur, ok, err := Load(ctx, q, profileID, id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("person %s not found", id)
	}
	var sets []string
	var args []any
	set := func(col string, v any) { sets, args = append(sets, col+" = ?"), append(args, v) }
	if p.Emails != nil {
		set("emails", jsonOrNil(MergeEmails(cur.Emails, p.Emails)))
	}
	if p.Phones != nil {
		set("phones", jsonOrNil(MergePhones(cur.Phones, p.Phones)))
	}
	if p.CustomFields != nil {
		set("custom_fields", jsonOrNil(MergeCustom(cur.CustomFields, p.CustomFields)))
	}
	for col, v := range map[string]*string{"website": p.Website, "address": p.Address, "city": p.City, "country": p.Country,
		"company": p.Company, "external_id": p.ExternalID, "source": p.Source} {
		if v != nil {
			set(col, nullIfEmpty(*v))
		}
	}
	if p.Kind != nil {
		set("kind", *p.Kind)
	}
	// A withdrawn consent and its time stay as they are: only `people
	// consent` changes them.
	if !strings.EqualFold(cur.Consent, peoplecontact.ConsentWithdrawn) {
		if p.Consent != nil && *p.Consent != peoplecontact.ConsentUnknown && *p.Consent != cur.Consent {
			set("consent", *p.Consent)
			if p.ConsentAt == nil {
				set("consent_at", time.Now().UTC())
			}
		}
		if p.ConsentAt != nil {
			set("consent_at", p.ConsentAt.UTC())
		}
	}
	if p.Suppressed != nil && *p.Suppressed {
		set("suppressed", 1)
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")
	if _, err := q.ExecContext(ctx, `UPDATE people SET `+strings.Join(sets, ", ")+` WHERE id = ? AND profile_id = ?`,
		append(args, id, profileID)...); err != nil {
		return fmt.Errorf("writing the contact fields of %s: %w", id, err)
	}
	return nil
}

// MergeEmails is the stored emails followed by the new ones, normalized and
// without repeats; one that does not normalize is dropped.
func MergeEmails(stored, add []string) []string {
	return mergeList(stored, add, peoplecontact.NormalizeEmail, peoplecontact.NormalizeEmail)
}

// MergePhones is the stored phones followed by the new ones (trimmed, as
// given), without two that normalize alike.
func MergePhones(stored, add []string) []string {
	return mergeList(stored, add, peoplecontact.NormalizePhone, strings.TrimSpace)
}

func mergeList(stored, add []string, key, keep func(string) string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range append(append([]string{}, stored...), add...) {
		k := key(s)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, keep(s))
	}
	return out
}

// MergeCustom is stored with the keys of add written over it.
func MergeCustom(stored, add map[string]string) map[string]string {
	out := make(map[string]string, len(stored)+len(add))
	for k, v := range stored {
		out[k] = v
	}
	for k, v := range add {
		out[k] = v
	}
	return out
}

func jsonOrNil[T any](v T) any {
	b, _ := json.Marshal(v)
	if s := string(b); s == "[]" || s == "{}" || s == "null" {
		return nil
	}
	return string(b)
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
