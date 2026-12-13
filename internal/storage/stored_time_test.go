package storage

import (
	"testing"
	"time"
)

func TestNullStoredTimeScan(t *testing.T) {
	want := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	berlin := time.FixedZone("CET", 3600)
	for _, c := range []struct {
		in    any
		valid bool
	}{
		{want, true},
		{want.In(berlin), true},
		{"2026-11-30 09:00:00 +0000 UTC", true},
		{"2026-11-30 10:00:00 +0100 CET m=+0.000000001", true},
		{"2026-11-30T09:00:00Z", true},
		{"2026-11-30T10:00:00+01:00", true},
		{"2026-11-30 09:00:00", true},
		{[]byte("2026-11-30 09:00:00"), true},
		{want.Unix(), true},
		{"PERSONCOL-CANARY-consent_at", false},
		{"", false},
		{nil, false},
	} {
		var n NullStoredTime
		if err := n.Scan(c.in); err != nil {
			t.Fatalf("Scan(%v): %v", c.in, err)
		}
		if n.Valid != c.valid || (c.valid && !n.Time.Equal(want)) {
			t.Errorf("Scan(%v) = %v %v, want valid=%v %v", c.in, n.Time, n.Valid, c.valid, want)
		}
	}
	if d, ok := ParseStoredTime("2026-11-30"); !ok || !d.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a bare date: %v %v", d, ok)
	}
}

// A consent_at holding text that is not a time (another writer, an old
// build, a hand edit) reads as unset; reading the person does not fail.
func TestPersonReadsWithNonTimeConsentAt(t *testing.T) {
	db := newUpsertPersonTestDB(t)
	in := &Person{PlatformUsername: "odd", Platform: "GENERIC", ProfileID: "default", FullName: "Odd", Consent: "withdrawn"}
	if err := db.UpsertPerson(in); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE people SET consent_at = 'PERSONCOL-CANARY-consent_at' WHERE id = ?`, in.ID); err != nil {
		t.Fatal(err)
	}
	p, err := db.GetPerson(in.ID)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	if p == nil || p.ConsentAt != nil || p.Consent != "withdrawn" {
		t.Fatalf("person = %+v", p)
	}
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	if _, err := db.DB.Exec(`UPDATE people SET consent_at = ? WHERE id = ?`, at, in.ID); err != nil {
		t.Fatal(err)
	}
	if p, err = db.GetPerson(in.ID); err != nil || p.ConsentAt == nil || !p.ConsentAt.Equal(at) {
		t.Fatalf("a time.Time written back: %+v %v", p, err)
	}
}
