package peoplecontact_test

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/testdb"
)

func TestNormalizeEmail(t *testing.T) {
	for in, want := range map[string]string{
		" Info@Acme.Example ":  "info@acme.example",
		"MAILTO:dr@acme.de":    "dr@acme.de",
		"mailto: a@b":          "a@b",
		"":                     "",
		"no-at":                "",
		"@acme.de":             "",
		"info@":                "",
		"a@b@c":                "",
		"Name <a@b.example>":   "name <a@b.example>",
		"\tsales@shop.example": "sales@shop.example",
	} {
		if got := peoplecontact.NormalizeEmail(in); got != want {
			t.Errorf("NormalizeEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"+49 (30) 123-456": "+4930123456",
		" 030 / 12 34 56":  "030123456",
		"1234":             "",
		"+1 2 3 4":         "",
		"12345":            "12345",
		"tel 12a345":       "12345",
		"":                 "",
	} {
		if got := peoplecontact.NormalizePhone(in); got != want {
			t.Errorf("NormalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseConsent(t *testing.T) {
	for in, want := range map[string]string{"": "unknown", "GRANTED": "granted", " withdrawn ": "withdrawn", "Unknown": "unknown"} {
		if got, err := peoplecontact.ParseConsent(in); err != nil || got != want {
			t.Errorf("ParseConsent(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := peoplecontact.ParseConsent("yes"); err == nil {
		t.Error("ParseConsent(yes) must fail")
	}
}

func TestGenericUsername(t *testing.T) {
	for _, c := range []struct {
		ext            string
		emails, phones []string
		website, want  string
	}{
		{"listing-1", []string{"a@b.c"}, nil, "x.example", "listing-1"},
		{"", []string{"bad", " A@B.C "}, []string{"+49 30 1234"}, "", "a@b.c"},
		{"", nil, []string{"12", "+49 30 1234"}, "x.example", "+49301234"},
		{"", nil, nil, "WWW.Shop.Example/path", "www.shop.example"},
		{"", nil, nil, "https://Shop.Example:8080/", "shop.example"},
		{"", nil, nil, "", ""},
	} {
		if got := peoplecontact.GenericUsername(c.ext, c.emails, c.phones, c.website); got != c.want {
			t.Errorf("GenericUsername(%+v) = %q, want %q", c, got, c.want)
		}
	}
}

func TestFindMatchAndSuppression(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t)
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, phones, external_id, website, created_at)
			VALUES ('a', 'default', 'GENERIC', 'a', '["info@acme.example","dr@acme.example"]', '["+49 (30) 123-456"]', 'ext-1', 'https://Acme.example/', '2026-01-01')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, created_at)
			VALUES ('b', 'default', 'GENERIC', 'b', '["info@acme.example"]', '2026-02-01')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, phones, external_id, consent, created_at)
			VALUES ('o', 'other', 'GENERIC', 'o', '["only@other.example"]', '["5551234"]', 'ext-2', 'withdrawn', '2026-01-01')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, phones, created_at)
			VALUES ('bad', 'default', 'GENERIC', 'bad', 'not json', '{oops', '2025-01-01')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, consent)
			VALUES ('w', 'default', 'GENERIC', 'w', '["gone@acme.example"]', 'withdrawn')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, suppressed)
			VALUES ('s', 'default', 'LINKEDIN', 's', '["Stop@Acme.example"]', 1)`,
	} {
		if _, err := db.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, c := range []struct{ on, value, want string }{
		{"email", " MAILTO:Info@ACME.example", "a"}, // the oldest of a and b
		{"email", "dr@acme.example", "a"},
		{"email", "only@other.example", ""}, // another profile's
		{"email", "nobody@acme.example", ""},
		{"email", "not-an-email", ""},
		{"phone", "+4930123456", "a"},
		{"phone", "+49 30 12-34-56", "a"},
		{"phone", "5551234", ""},
		{"external_id", "ext-1", "a"},
		{"external_id", "ext-2", ""},
		{"website", "acme.EXAMPLE", ""}, // no scheme: not the same text
		{"website", "https://acme.example", "a"},
	} {
		got, err := peoplecontact.FindMatch(ctx, db.DB, "default", c.on, c.value)
		if err != nil || got != c.want {
			t.Errorf("FindMatch(%s, %q) = %q, %v; want %q", c.on, c.value, got, err, c.want)
		}
	}
	if _, err := peoplecontact.FindMatch(ctx, db.DB, "default", "name", "x"); err == nil {
		t.Error("FindMatch on an unknown key must fail")
	}

	for id, want := range map[string]bool{"a": false, "w": true, "s": true, "o": true, "missing": false} {
		got, reason, err := peoplecontact.Suppressed(ctx, db.DB, id)
		if err != nil || got != want || (got && reason == "") {
			t.Errorf("Suppressed(%s) = %v %q %v, want %v", id, got, reason, err, want)
		}
	}
	for _, c := range []struct {
		profile, email string
		want           bool
	}{
		{"default", "gone@acme.example", true},
		{"default", " stop@acme.EXAMPLE", true},
		{"default", "info@acme.example", false},
		{"other", "stop@acme.example", false},
		{"other", "only@other.example", true},
		{"default", "", false},
	} {
		got, reason, err := peoplecontact.SuppressedAddress(ctx, db.DB, c.profile, c.email)
		if err != nil || got != c.want || (got && reason == "") {
			t.Errorf("SuppressedAddress(%s, %q) = %v %q %v, want %v", c.profile, c.email, got, reason, err, c.want)
		}
	}
}
