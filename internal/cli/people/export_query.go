package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/storage"
)

// queryExport reads the people `people export` writes: those where selects
// (peopleFilter.where), oldest first, without the suppressed and the
// consent-withdrawn ones unless includeSuppressed.
func queryExport(ctx context.Context, db *sql.DB, where string, params []interface{}, includeSuppressed bool) ([]exportedPerson, error) {
	if !includeSuppressed {
		where += " AND COALESCE(suppressed, 0) = 0 AND LOWER(COALESCE(consent, '')) <> 'withdrawn'"
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, COALESCE(full_name,''), COALESCE(kind,'person'), COALESCE(company,''), COALESCE(job_title,''),
		        COALESCE(emails,''), COALESCE(phones,''), COALESCE(website,''), COALESCE(address,''),
		        COALESCE(city,''), COALESCE(country,''), COALESCE(location,''), COALESCE(external_id,''),
		        COALESCE(source,''), COALESCE(consent,''), consent_at, COALESCE(suppressed,0),
		        platform, platform_username, COALESCE(custom_fields,'')
		 FROM people`+where+` ORDER BY created_at, id`, params...)
	if err != nil {
		return nil, fmt.Errorf("querying people: %w", err)
	}
	defer rows.Close()

	people := []exportedPerson{}
	for rows.Next() {
		var p exportedPerson
		var emails, phones, custom string
		var suppressed int
		var consentAt storage.NullStoredTime
		if err := rows.Scan(&p.ID, &p.FullName, &p.Kind, &p.Company, &p.JobTitle, &emails, &phones,
			&p.Website, &p.Address, &p.City, &p.Country, &p.Location, &p.ExternalID, &p.Source,
			&p.Consent, &consentAt, &suppressed, &p.Platform, &p.PlatformUsername, &custom); err != nil {
			return nil, fmt.Errorf("reading people: %w", err)
		}
		p.Suppressed = suppressed != 0
		if consentAt.Valid {
			p.ConsentAt = consentAt.Time.UTC().Format(time.RFC3339)
		}
		p.Emails, p.Phones = jsonList(emails), jsonList(phones)
		p.CustomFields = customMap(custom)
		people = append(people, p)
	}
	return people, rows.Err()
}

// customMap is a stored custom_fields object with its values as text; a value
// that is neither text, a number nor true/false is left out.
func customMap(s string) map[string]string {
	var obj map[string]interface{}
	if s == "" || json.Unmarshal([]byte(s), &obj) != nil || len(obj) == 0 {
		return nil
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if t, ok := scalarText(v); ok && v != nil {
			out[k] = t
		}
	}
	return out
}

// jsonList is a stored JSON array of text, never nil.
func jsonList(s string) []string {
	out := []string{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	if out == nil {
		out = []string{}
	}
	return out
}
