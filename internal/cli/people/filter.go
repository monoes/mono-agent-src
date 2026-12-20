package people

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
)

// customKey is what a custom.<key> filter may name: letters, digits, '_',
// '-' and '.'. The key is read as one JSON object key, never a nested path.
var customKey = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// fieldClause turns one --filter key=value into an SQL condition on people
// and its bound arguments:
//
//	email, phone                    any entry of emails/phones, compared normalized
//	external_id                     exact
//	city, country, company, source  equal, ignoring case
//	consent                         unknown | granted | withdrawn
//	suppressed                      true | false
//	custom.<key>                    custom_fields' <key> equals value
func fieldClause(kv string) (string, []any, error) {
	key, value, ok := strings.Cut(kv, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" {
		return "", nil, fmt.Errorf("--filter %q: want key=value", kv)
	}
	switch key {
	case "email", "phone", "external_id":
		clause, arg, err := peoplecontact.MatchClause(key, value)
		if err != nil {
			return "", nil, err
		}
		if arg == "" {
			return "", nil, fmt.Errorf("--filter %s: %q is not a valid %s", key, value, key)
		}
		return clause, []any{arg}, nil
	case "city", "country", "company", "source":
		return key + " = ? COLLATE NOCASE", []any{strings.TrimSpace(value)}, nil
	case "consent":
		c, err := peoplecontact.ParseConsent(value)
		if err != nil {
			return "", nil, fmt.Errorf("--filter %w", err)
		}
		return "consent = ?", []any{c}, nil
	case "suppressed":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true":
			return "COALESCE(suppressed, 0) != 0", nil, nil
		case "false":
			return "COALESCE(suppressed, 0) = 0", nil, nil
		}
		return "", nil, fmt.Errorf("--filter suppressed=%q: want true or false", value)
	}
	if name, ok := strings.CutPrefix(key, "custom."); ok {
		if !customKey.MatchString(name) {
			return "", nil, fmt.Errorf("--filter %s: a custom field key is letters, digits, '_', '-' and '.' only", key)
		}
		return "json_extract(CASE WHEN json_valid(custom_fields) THEN custom_fields END, ?) = ?",
			[]any{`$."` + name + `"`, value}, nil
	}
	return "", nil, fmt.Errorf("--filter %q: unknown key (email, phone, city, country, company, source, "+
		"consent, external_id, suppressed, custom.<key>)", key)
}
