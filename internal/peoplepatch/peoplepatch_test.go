package peoplepatch

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/storage"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db.DB
}

func TestDecodeAcceptsStringOrList(t *testing.T) {
	p, err := Decode(map[string]any{"emails": "A@X.com", "phones": []any{"+1 555 0100", ""},
		"custom_fields": map[string]any{"tier": "gold", "seats": float64(3)}, "consent": "Withdrawn",
		"consent_at": "2026-01-02", "suppressed": true, "kind": "Company", "city": " Berlin ", "external_id": float64(1234567)}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Emails, []string{"A@X.com"}) || !reflect.DeepEqual(p.Phones, []string{"+1 555 0100"}) {
		t.Fatalf("lists: %+v %+v", p.Emails, p.Phones)
	}
	if p.CustomFields["seats"] != "3" || *p.Consent != "withdrawn" || *p.Kind != "company" || *p.City != "Berlin" || *p.ExternalID != "1234567" || !*p.Suppressed {
		t.Fatalf("patch: %+v", p)
	}
	for _, bad := range []map[string]any{{"consent": "maybe"}, {"kind": "robot"}, {"emails": float64(1)},
		{"suppressed": "yes"}, {"custom_fields": "x"}, {"consent_at": "soon"}} {
		if _, err := Decode(bad, false); err == nil {
			t.Errorf("Decode(%v) accepted", bad)
		}
	}
	if p, _ := Decode(map[string]any{"city": "", "emails": []any{}, "consent": ""}, true); !p.Empty() {
		t.Errorf("skipEmpty kept empties: %+v", p)
	}
}

func TestGuardNotOperator(t *testing.T) {
	yes, no := true, false
	granted, withdrawn, unknown := "granted", "withdrawn", "unknown"
	sup := Stored{Found: true, Suppressed: true}
	wd := Stored{Found: true, Consent: "withdrawn"}
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	refused := []struct {
		s Stored
		p Patch
	}{
		{sup, Patch{Suppressed: &no}},
		{Stored{}, Patch{Consent: &granted}},
		{Stored{Found: true, Consent: "unknown"}, Patch{Consent: &granted}},
		{wd, Patch{Consent: &unknown}},
		// Backdating: consent_at alone, or with a consent other than withdrawn.
		{Stored{Found: true, Consent: "granted"}, Patch{ConsentAt: &at}},
		{Stored{}, Patch{ConsentAt: &at, Consent: &unknown}},
	}
	for _, c := range refused {
		if err := GuardNotOperator(c.s, c.p, "an agent"); !errors.Is(err, ErrNotOperator) {
			t.Errorf("%+v %+v: %v", c.s, c.p, err)
		}
	}
	allowed := []struct {
		s Stored
		p Patch
	}{
		{Stored{}, Patch{Suppressed: &yes}},
		{sup, Patch{Suppressed: &yes}},
		{Stored{Found: true}, Patch{Suppressed: &no}},
		{Stored{Found: true, Consent: "granted"}, Patch{Consent: &withdrawn}},
		{wd, Patch{Consent: &withdrawn}},
		{Stored{Found: true, Consent: "granted"}, Patch{Consent: &unknown}},
		{Stored{Found: true, Consent: "granted"}, Patch{Consent: &withdrawn, ConsentAt: &at}},
	}
	for _, c := range allowed {
		if err := GuardNotOperator(c.s, c.p, "an agent"); err != nil {
			t.Errorf("%+v %+v: %v", c.s, c.p, err)
		}
	}
}

func TestApplyMerges(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, emails, phones, custom_fields, city, company, consent, suppressed)
		VALUES ('p1', 'prof', 'GENERIC', 'a@x.com', '["a@x.com"]', '["+49 30 1234"]', '{"tier":"gold","seats":"2"}', 'Berlin', 'Acme', 'withdrawn', 1)`); err != nil {
		t.Fatal(err)
	}
	p, err := Decode(map[string]any{"emails": []any{"B@x.com", "a@X.com"}, "phones": "+4930-1234",
		"custom_fields": map[string]any{"seats": "5", "plan": "pro"}, "city": "Hamburg", "consent": "unknown", "suppressed": false}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, db, "prof", "p1", p); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(ctx, db, "prof", "p1")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !reflect.DeepEqual(got.Emails, []string{"a@x.com", "b@x.com"}) || !reflect.DeepEqual(got.Phones, []string{"+49 30 1234"}) {
		t.Fatalf("lists: %v %v", got.Emails, got.Phones)
	}
	if !reflect.DeepEqual(got.CustomFields, map[string]string{"tier": "gold", "seats": "5", "plan": "pro"}) {
		t.Fatalf("custom: %v", got.CustomFields)
	}
	if got.City != "Hamburg" || got.Company != "Acme" {
		t.Fatalf("scalars: %q %q", got.City, got.Company)
	}
	// Unknown consent and suppressed=false never undo a mark.
	if got.Consent != "withdrawn" || !got.Suppressed {
		t.Fatalf("lifted: consent %q suppressed %v", got.Consent, got.Suppressed)
	}
}

// A consent change stamps consent_at, which reads back as a time here and in
// storage's reader.
func TestApplyStampsConsentAt(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO people (id, profile_id, platform, platform_username) VALUES ('p1', 'prof', 'GENERIC', 'a@x.com')`); err != nil {
		t.Fatal(err)
	}
	c := "granted"
	if err := Apply(ctx, db, "prof", "p1", Patch{Consent: &c}); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(ctx, db, "prof", "p1")
	if err != nil || got.Consent != "granted" || got.ConsentAt == nil {
		t.Fatalf("load: %+v %v", got, err)
	}
	var sc storage.PersonContactScan
	if err := db.QueryRow(`SELECT ` + storage.PersonContactColumns + ` FROM people WHERE id = 'p1'`).Scan(sc.Dest()...); err != nil {
		t.Fatalf("storage's reader: %v", err)
	}
}

// GuardDelete refuses a person marked do-not-contact or whose consent is
// withdrawn, and lets anyone else (and a missing person) through.
func TestGuardDelete(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, consent, suppressed) VALUES
		('s', 'prof', 'X', 's', 'unknown', 1), ('w', 'prof', 'X', 'w', 'withdrawn', 0), ('n', 'prof', 'X', 'n', 'granted', 0)`); err != nil {
		t.Fatal(err)
	}
	for id, refused := range map[string]bool{"s": true, "w": true, "n": false, "gone": false} {
		if err := GuardDelete(ctx, db, id, "a test"); errors.Is(err, ErrNotOperator) != refused || (!refused && err != nil) {
			t.Errorf("GuardDelete(%s) = %v, refused want %v", id, err, refused)
		}
	}
}

// A withdrawn consent is never changed by a write, the user's included: only
// `people consent` changes it. Another consent still changes.
func TestApplyKeepsWithdrawnConsent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, consent, consent_at, suppressed) VALUES
		('w', 'prof', 'X', 'w', 'Withdrawn', '2024-05-01 00:00:00', 1), ('u', 'prof', 'X', 'u', 'unknown', NULL, 0)`); err != nil {
		t.Fatal(err)
	}
	granted, no := "granted", false
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, p := range []Patch{{Consent: &granted}, {ConsentAt: &at}, {Consent: &granted, ConsentAt: &at}, {Suppressed: &no}} {
		if err := Apply(ctx, db, "prof", "w", p); err != nil {
			t.Fatal(err)
		}
		var consent, consentAt string
		var suppressed int
		if err := db.QueryRow(`SELECT consent, COALESCE(consent_at, ''), suppressed FROM people WHERE id = 'w'`).Scan(&consent, &consentAt, &suppressed); err != nil {
			t.Fatal(err)
		}
		if consent != "Withdrawn" || consentAt != "2024-05-01 00:00:00" || suppressed != 1 {
			t.Fatalf("after %+v: consent %q at %q suppressed %d", p, consent, consentAt, suppressed)
		}
	}
	if err := Apply(ctx, db, "prof", "u", Patch{Consent: &granted, ConsentAt: &at}); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(ctx, db, "prof", "u")
	if err != nil || got.Consent != "granted" || got.ConsentAt == nil || !got.ConsentAt.Equal(at) {
		t.Fatalf("unknown person: %+v %v", got, err)
	}
}

func TestMergeListKeepsStoredThenNewWithoutRepeats(t *testing.T) {
	if got := MergeEmails([]string{"a@x.com", "B@x.com"}, []string{"b@X.com", "c@x.com", "bad", "a@x.com"}); !reflect.DeepEqual(got, []string{"a@x.com", "b@x.com", "c@x.com"}) {
		t.Errorf("emails = %q", got)
	}
	if got := MergePhones([]string{"+49 30 1234567"}, []string{"+49301234567", " 030 99999 "}); !reflect.DeepEqual(got, []string{"+49 30 1234567", "030 99999"}) {
		t.Errorf("phones = %q", got)
	}
}

func TestKeptNote(t *testing.T) {
	str := func(s string) *string { return &s }
	no := false
	at := time.Now()
	w := Stored{Found: true, Consent: "withdrawn"}
	for name, c := range map[string]struct {
		st   Stored
		p    Patch
		want string
	}{
		"grant over withdrawn":   {w, Patch{Consent: str("granted")}, "consent withdrawn"},
		"date over withdrawn":    {w, Patch{ConsentAt: &at}, "consent withdrawn"},
		"unknown over withdrawn": {w, Patch{Consent: str("unknown")}, ""},
		"withdraw again":         {w, Patch{Consent: str("withdrawn")}, ""},
		"unsuppress":             {Stored{Found: true, Suppressed: true}, Patch{Suppressed: &no}, "suppressed"},
		"unsuppress, new person": {Stored{}, Patch{Suppressed: &no}, ""},
		"grant over unknown":     {Stored{Found: true, Consent: "unknown"}, Patch{Consent: str("granted")}, ""},
		"both":                   {Stored{Found: true, Suppressed: true, Consent: "withdrawn"}, Patch{Consent: str("granted"), Suppressed: &no}, "consent withdrawn, suppressed"},
	} {
		got := KeptNote(c.st, c.p)
		if (c.want == "") != (got == "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("%s: note %q, want %q", name, got, c.want)
		}
	}
}
