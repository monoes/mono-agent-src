package people

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/peoplecontact"
)

// contactRow is the contact fields of one import row, read and checked. A
// field the row leaves out is not named (keeps the stored value).
type contactRow struct {
	// emails are normalized, phones trimmed as given; both deduplicated.
	emails, phones []string
	// custom holds the custom fields the row names; a nil value removes the key.
	custom map[string]*string
	// text holds the named single-valued text columns, by column name.
	text map[string]string
	// consent is the parsed consent when consentSet; consentAt is the row's
	// consent_at, or now for a granted or withdrawn consent without one.
	consent    string
	consentSet bool
	consentAt  *time.Time
	// suppressed is the row's suppressed value when suppressedSet.
	suppressed, suppressedSet bool
}

// contactTextColumns are the single-valued text columns of a contact that an
// import writes as given (a key the row names overwrites, empty included).
var contactTextColumns = []string{"address", "city", "country", "company", "external_id", "source", "location", "kind"}

// readContactRow reads the contact fields of raw, row being its number.
func readContactRow(raw map[string]interface{}, row int, now time.Time) (contactRow, error) {
	c := contactRow{text: map[string]string{}}
	var err error
	if c.emails, err = contactValues(raw, row, "emails", "email"); err != nil {
		return c, err
	}
	if c.phones, err = contactValues(raw, row, "phones", "phone"); err != nil {
		return c, err
	}
	for _, col := range contactTextColumns {
		v, named := raw[col]
		if !named {
			continue
		}
		s, ok := scalarText(v)
		if !ok {
			return c, fmt.Errorf("row %d: %s is not text", row, col)
		}
		c.text[col] = strings.TrimSpace(s)
	}
	if k, ok := c.text["kind"]; ok {
		switch strings.ToLower(k) {
		case "", "person":
			c.text["kind"] = "person"
		case "company":
			c.text["kind"] = "company"
		default:
			return c, fmt.Errorf("row %d: kind %q is neither person nor company", row, k)
		}
	}
	if c.custom, err = customFields(raw["custom_fields"], row); err != nil {
		return c, err
	}
	if c.suppressed, c.suppressedSet, err = boolField(raw, "suppressed", row); err != nil {
		return c, err
	}
	if err := c.readConsent(raw, row, now); err != nil {
		return c, err
	}
	return c, nil
}

// contactValues reads the emails (or phones) of a row from its plural and
// singular keys. Emails are normalized; phones are kept trimmed as given.
// A value that is not an email address, or a phone number with fewer than
// five digits, is dropped, as storage does.
func contactValues(raw map[string]interface{}, row int, plural, singular string) ([]string, error) {
	var vals []string
	for _, key := range []string{plural, singular} {
		v, err := stringList(raw[key], key, row)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v...)
	}
	if plural == "emails" {
		for i, v := range vals {
			vals[i] = peoplecontact.NormalizeEmail(v)
		}
		return mergeList(nil, vals, func(s string) string { return s }), nil
	}
	return mergeList(nil, vals, peoplecontact.NormalizePhone), nil
}

// readConsent reads consent and consent_at. A consent that is granted or
// withdrawn without a consent_at is dated now.
func (c *contactRow) readConsent(raw map[string]interface{}, row int, now time.Time) error {
	if v, named := raw["consent"]; named {
		s, _ := scalarText(v)
		consent, err := peoplecontact.ParseConsent(s)
		if err != nil {
			return fmt.Errorf("row %d: %v", row, err)
		}
		c.consent, c.consentSet = consent, true
	}
	if v, named := raw["consent_at"]; named {
		s, _ := scalarText(v)
		if s = strings.TrimSpace(s); s != "" {
			at, err := parseConsentAt(s)
			if err != nil {
				return fmt.Errorf("row %d: consent_at %q is not a date (use RFC 3339 or YYYY-MM-DD)", row, s)
			}
			c.consentAt = &at
		}
	}
	if c.consentAt == nil && c.consentSet && c.consent != peoplecontact.ConsentUnknown {
		at := now.UTC()
		c.consentAt = &at
	}
	return nil
}

// consentAtLayouts are the forms consent_at is read in: RFC 3339, the form
// SQLite stores a time in, and a bare date.
var consentAtLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02",
}

// parseConsentAt reads a consent_at value as a time in UTC.
func parseConsentAt(s string) (time.Time, error) {
	var err error
	for _, layout := range consentAtLayouts {
		var t time.Time
		if t, err = time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, err
}

// customFields reads a row's custom_fields object. Values are kept as text;
// null removes the key on update.
func customFields(v interface{}, row int) (map[string]*string, error) {
	if v == nil {
		return nil, nil
	}
	obj, ok := v.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("row %d: custom_fields is not an object", row)
	}
	out := make(map[string]*string, len(obj))
	for k, val := range obj {
		k = strings.TrimSpace(k)
		if k == "" {
			return nil, fmt.Errorf("row %d: custom_fields has an empty key", row)
		}
		if val == nil {
			out[k] = nil
			continue
		}
		s, ok := scalarText(val)
		if !ok {
			return nil, fmt.Errorf("row %d: custom field %q is not text, a number or true/false", row, k)
		}
		out[k] = &s
	}
	return out, nil
}

// scalarText is a JSON string, number or boolean as text.
func scalarText(v interface{}) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	}
	return "", false
}
