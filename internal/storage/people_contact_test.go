package storage

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Migration 179 adds the contact columns to people. It is additive: a person
// stored before it keeps its row, with no contact fields, consent 'unknown'
// and not suppressed, and a second run changes nothing.
func TestMigration179KeepsStoredPeopleWithUnknownConsent(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "monoagent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	applyMigrationsBelow(t, db, 179)
	if _, err := db.DB.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, full_name, website)
		VALUES ('old', 'default', 'LINKEDIN', 'old-user', 'Old', 'https://old.example')`); err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if err := db.ApplyMigrations(); err != nil {
			t.Fatalf("apply migrations, run %d: %v", run, err)
		}
		p, err := db.GetPerson("old")
		if err != nil || p == nil {
			t.Fatalf("run %d: %v %v", run, p, err)
		}
		if p.FullName != "Old" || p.Website != "https://old.example" || p.Consent != "unknown" || p.Suppressed ||
			p.Emails != nil || p.CustomFields != nil || p.ConsentAt != nil || p.ExternalID != "" {
			t.Fatalf("run %d: %+v", run, p)
		}
	}
	var idx int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_people_profile_external_id'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("external_id index: %d %v", idx, err)
	}
}

func TestPersonContactFieldsRoundTrip(t *testing.T) {
	db := newUpsertPersonTestDB(t)
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	in := &Person{
		PlatformUsername: "acme-dental", Platform: "GENERIC", ProfileID: "default", FullName: "Acme Dental",
		Emails:  []string{" Info@Acme.example ", "mailto:dr@acme.example", "info@acme.example", "not-an-email"},
		Phones:  []string{" +49 30 123456 ", ""},
		Address: "Main St 1", City: "Berlin", Country: "DE", Company: "Acme GmbH", ExternalID: "listing-42",
		CustomFields: map[string]string{"segment": "dentist"}, Source: "crawl",
		Consent: "Granted", ConsentAt: &at, Suppressed: true,
	}
	if err := db.UpsertPerson(in); err != nil {
		t.Fatal(err)
	}
	check := func(label string, p *Person) {
		t.Helper()
		if p == nil {
			t.Fatalf("%s: not found", label)
		}
		if !reflect.DeepEqual(p.Emails, []string{"info@acme.example", "dr@acme.example"}) ||
			!reflect.DeepEqual(p.Phones, []string{"+49 30 123456"}) ||
			p.Address != "Main St 1" || p.City != "Berlin" || p.Country != "DE" || p.Company != "Acme GmbH" ||
			p.ExternalID != "listing-42" || p.CustomFields["segment"] != "dentist" || p.Source != "crawl" ||
			p.Consent != "granted" || p.ConsentAt == nil || !p.ConsentAt.Equal(at) || !p.Suppressed {
			t.Fatalf("%s: %+v (consent_at %v)", label, p, p.ConsentAt)
		}
	}
	p, err := db.GetPerson(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("GetPerson", p)
	p, err = db.GetPersonByUsername("acme-dental", "GENERIC", "default")
	if err != nil {
		t.Fatal(err)
	}
	check("GetPersonByUsername", p)

	// A re-save with no contact fields keeps them all; the batch path too.
	if err := db.UpsertPerson(&Person{PlatformUsername: "acme-dental", Platform: "GENERIC", ProfileID: "default"}); err != nil {
		t.Fatal(err)
	}
	if err := db.BatchUpsertPeople([]*Person{{PlatformUsername: "acme-dental", Platform: "GENERIC", ProfileID: "default", Consent: "unknown"}}); err != nil {
		t.Fatal(err)
	}
	p, _ = db.GetPerson(in.ID)
	check("after empty re-saves", p)
}

// A re-crawl must never undo a do-not-contact: an upsert cannot reset a
// withdrawn consent to unknown, nor clear suppression.
func TestUpsertNeverLiftsWithdrawnConsentOrSuppression(t *testing.T) {
	db := newUpsertPersonTestDB(t)
	if err := db.BatchUpsertPeople([]*Person{{PlatformUsername: "x", Platform: "GENERIC", ProfileID: "default",
		Consent: "withdrawn", Suppressed: true, Emails: []string{"x@example.com"}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertPerson(&Person{PlatformUsername: "x", Platform: "GENERIC", ProfileID: "default", Consent: "", Suppressed: false}); err != nil {
		t.Fatal(err)
	}
	p, err := db.GetPersonByUsername("x", "GENERIC", "default")
	if err != nil || p == nil || p.Consent != "withdrawn" || !p.Suppressed || len(p.Emails) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	// Nor change a withdrawn consent or its time: only `people consent` does.
	withdrawnAt := p.ConsentAt
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := db.UpsertPerson(&Person{PlatformUsername: "x", Platform: "GENERIC", ProfileID: "default", Consent: "granted", ConsentAt: &at}); err != nil {
		t.Fatal(err)
	}
	if p, _ = db.GetPersonByUsername("x", "GENERIC", "default"); p.Consent != "withdrawn" || !p.Suppressed || !reflect.DeepEqual(p.ConsentAt, withdrawnAt) {
		t.Fatalf("%+v", p)
	}
	// An explicit new consent is written over another one.
	if err := db.UpsertPerson(&Person{PlatformUsername: "y", Platform: "GENERIC", ProfileID: "default", Consent: "unknown"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertPerson(&Person{PlatformUsername: "y", Platform: "GENERIC", ProfileID: "default", Consent: "granted", ConsentAt: &at}); err != nil {
		t.Fatal(err)
	}
	if p, _ = db.GetPersonByUsername("y", "GENERIC", "default"); p.Consent != "granted" || p.ConsentAt == nil || !p.ConsentAt.Equal(at) {
		t.Fatalf("%+v", p)
	}
}
