package storage

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
)

// PersonContactColumns are the contact columns of people (migration 179), in
// the order PersonContactScan.Dest returns them, for a SELECT list.
const PersonContactColumns = "emails, phones, address, city, country, company, external_id, " +
	"custom_fields, source, consent, consent_at, suppressed"

// personContactInsertCols and personContactInsertVals are the contact columns
// and placeholders of an INSERT; personContactArgs gives the values. consent
// is NOT NULL, so an unset consent is inserted as 'unknown'.
const (
	personContactInsertCols = "emails, phones, address, city, country, company, external_id, custom_fields, source, consent, consent_at, suppressed"
	personContactInsertVals = "?,?,?,?,?,?,?,?,?,COALESCE(NULLIF(?,''),'unknown'),?,?"
)

// personContactUpsertSet is the ON CONFLICT update of the contact columns.
// Like the other fields, an empty value never overwrites a stored one: a
// re-crawl cannot reset a withdrawn consent to unknown, and an upsert can
// mark a person suppressed but never clears it. A withdrawn consent and its
// time are never changed by an upsert: only `people consent` changes them.
const personContactUpsertSet = `
			emails          = COALESCE(excluded.emails,        people.emails),
			phones          = COALESCE(excluded.phones,        people.phones),
			address         = COALESCE(excluded.address,       people.address),
			city            = COALESCE(excluded.city,          people.city),
			country         = COALESCE(excluded.country,       people.country),
			company         = COALESCE(excluded.company,       people.company),
			external_id     = COALESCE(excluded.external_id,   people.external_id),
			custom_fields   = COALESCE(excluded.custom_fields, people.custom_fields),
			source          = COALESCE(excluded.source,        people.source),
			consent         = CASE WHEN excluded.consent = 'unknown' OR LOWER(people.consent) = 'withdrawn' THEN people.consent ELSE excluded.consent END,
			consent_at      = CASE WHEN LOWER(people.consent) = 'withdrawn' THEN people.consent_at ELSE COALESCE(excluded.consent_at, people.consent_at) END,
			suppressed      = COALESCE(NULLIF(excluded.suppressed, 0), people.suppressed),`

// personContactArgs are the values for personContactInsertVals. Emails are
// stored normalized (peoplecontact.NormalizeEmail) and deduplicated, phones
// trimmed as given; an empty list or map is NULL, so it keeps what is stored.
func personContactArgs(p *Person) []any {
	var consentAt any
	if p.ConsentAt != nil {
		consentAt = p.ConsentAt.UTC()
	}
	return []any{
		jsonList(p.Emails, peoplecontact.NormalizeEmail), jsonList(p.Phones, strings.TrimSpace),
		nullStr(p.Address), nullStr(p.City), nullStr(p.Country), nullStr(p.Company),
		nullStr(p.ExternalID), jsonMap(p.CustomFields), nullStr(p.Source),
		strings.ToLower(strings.TrimSpace(p.Consent)), consentAt, boolToInt(p.Suppressed),
	}
}

func jsonList(in []string, norm func(string) string) sql.NullString {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s = norm(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return sql.NullString{}
	}
	b, _ := json.Marshal(out)
	return sql.NullString{String: string(b), Valid: true}
}

func jsonMap(m map[string]string) sql.NullString {
	if len(m) == 0 {
		return sql.NullString{}
	}
	b, _ := json.Marshal(m)
	return sql.NullString{String: string(b), Valid: true}
}

// PersonContactScan receives the PersonContactColumns of a people row.
type PersonContactScan struct {
	emails, phones, address, city, country, company sql.NullString
	externalID, customFields, source, consent       sql.NullString
	consentAt                                       NullStoredTime
	suppressed                                      sql.NullInt64
}

// Dest is the Scan destinations for PersonContactColumns.
func (s *PersonContactScan) Dest() []any {
	return []any{&s.emails, &s.phones, &s.address, &s.city, &s.country, &s.company,
		&s.externalID, &s.customFields, &s.source, &s.consent, &s.consentAt, &s.suppressed}
}

// Apply copies the scanned contact fields into p. A stored list or map that
// is not valid JSON reads as empty.
func (s *PersonContactScan) Apply(p *Person) {
	p.Emails, p.Phones = nil, nil
	_ = json.Unmarshal([]byte(s.emails.String), &p.Emails)
	_ = json.Unmarshal([]byte(s.phones.String), &p.Phones)
	p.Address, p.City, p.Country, p.Company = s.address.String, s.city.String, s.country.String, s.company.String
	p.ExternalID, p.Source, p.Consent = s.externalID.String, s.source.String, s.consent.String
	p.CustomFields = nil
	_ = json.Unmarshal([]byte(s.customFields.String), &p.CustomFields)
	p.ConsentAt = s.consentAt.Ptr()
	p.Suppressed = s.suppressed.Valid && s.suppressed.Int64 != 0
}
