package donotcontact_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/donotcontact"
	"github.com/monoes/mono-agent/internal/testdb"
)

// Seed adds the people the tests of the send paths share: s is marked
// do-not-contact, w withdrew consent, u has unknown consent, g granted it.
func seed(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones, profile_url, suppressed)
			VALUES ('s', 'default', 'LINKEDIN', 'stop-me', 'Sam Stop', '["sam@stop.example"]', '["+49 30 1111111"]', 'https://www.linkedin.com/in/stop-me/', 1)`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, consent, consent_at)
			VALUES ('w', 'default', 'GENERIC', 'wanda@gone.example', 'Wanda Gone', '["wanda@gone.example"]', 'withdrawn', '2026-11-30T09:00:00Z')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, contact_details, consent)
			VALUES ('d', 'default', 'EMAIL', 'dee', 'reach me at Dee@Details.example', 'withdrawn')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones)
			VALUES ('u', 'default', 'INSTAGRAM', 'una', 'Una Known', '["una@ok.example"]', '["+49 30 2222222"]')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, consent)
			VALUES ('g', 'default', 'GENERIC', 'gus', '["gus@ok.example"]', 'granted')`,
		`INSERT INTO person_messages (id, person_id, source, external_id, profile_id) VALUES ('m1', 'w', 'outlook', 'graph-w', 'default')`,
		`INSERT INTO person_messages (id, person_id, source, external_id, profile_id) VALUES ('m2', 'u', 'outlook', 'graph-u', 'default')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestLookups(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t).DB
	seed(t, db)
	check := func(what string, b *donotcontact.Block, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		got := ""
		if b != nil {
			got = b.Error()
		}
		if got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	b, err := donotcontact.Person(ctx, db, "s")
	check("Person(s)", b, err, "Sam Stop is marked do-not-contact")
	b, err = donotcontact.Person(ctx, db, "w")
	check("Person(w)", b, err, "Wanda Gone withdrew consent on 2026-11-30")
	b, err = donotcontact.Person(ctx, db, "u")
	check("Person(u)", b, err, "")
	b, err = donotcontact.Person(ctx, db, "g")
	check("Person(g)", b, err, "")
	b, err = donotcontact.Person(ctx, db, "nobody")
	check("Person(nobody)", b, err, "")

	b, err = donotcontact.Address(ctx, db, "default", "Sam <SAM@stop.example>")
	check("Address(sam)", b, err, "Sam Stop is marked do-not-contact")
	b, err = donotcontact.Address(ctx, db, "default", "dee@details.example")
	check("Address(dee)", b, err, "dee withdrew consent")
	b, err = donotcontact.Address(ctx, db, "default", "e@details.example")
	check("Address(part of dee's)", b, err, "")
	b, err = donotcontact.Address(ctx, db, "default", "una@ok.example")
	check("Address(una)", b, err, "")
	b, err = donotcontact.Address(ctx, db, "other", "sam@stop.example")
	check("Address(another profile)", b, err, "")

	b, err = donotcontact.Phone(ctx, db, "default", "+49 (30) 111-1111")
	check("Phone(s)", b, err, "Sam Stop is marked do-not-contact")
	b, err = donotcontact.Phone(ctx, db, "default", "+49302222222")
	check("Phone(u)", b, err, "")

	b, err = donotcontact.Handle(ctx, db, "default", "linkedin", "https://www.linkedin.com/in/stop-me")
	check("Handle(url)", b, err, "Sam Stop is marked do-not-contact")
	b, err = donotcontact.Handle(ctx, db, "default", "linkedin", "@Stop-Me")
	check("Handle(@user)", b, err, "Sam Stop is marked do-not-contact")
	b, err = donotcontact.Handle(ctx, db, "default", "instagram", "stop-me")
	check("Handle(other platform)", b, err, "")
	b, err = donotcontact.Handle(ctx, db, "default", "instagram", "una")
	check("Handle(una)", b, err, "")

	b, err = donotcontact.Message(ctx, db, "default", "graph-w")
	check("Message(w)", b, err, "Wanda Gone withdrew consent on 2026-11-30")
	b, err = donotcontact.Message(ctx, db, "default", "graph-u")
	check("Message(u)", b, err, "")
	b, err = donotcontact.Message(ctx, db, "other", "graph-w")
	check("Message(another profile)", b, err, "")
}

func TestRefusalNamesEveryoneOnce(t *testing.T) {
	err := donotcontact.Refusal([]*donotcontact.Block{{Name: "A"}, {Name: "B", Withdrawn: true, ConsentAt: "2026-01-02"}, {Name: "A"}})
	if err == nil || err.Error() != "not sent: A is marked do-not-contact; B withdrew consent on 2026-01-02" {
		t.Fatalf("Refusal = %v", err)
	}
	if donotcontact.Refusal(nil) != nil {
		t.Fatal("no blocks must be no refusal")
	}
}

// A database from before the contact fields cannot mark anyone.
func TestOldSchemaBlocksNothing(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE people (id TEXT, profile_id TEXT, platform TEXT, platform_username TEXT, full_name TEXT)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, f := range map[string]func() (*donotcontact.Block, error){
		"person":  func() (*donotcontact.Block, error) { return donotcontact.Person(ctx, db, "x") },
		"address": func() (*donotcontact.Block, error) { return donotcontact.Address(ctx, db, "default", "a@b.example") },
		"handle":  func() (*donotcontact.Block, error) { return donotcontact.Handle(ctx, db, "default", "x", "y") },
		"message": func() (*donotcontact.Block, error) { return donotcontact.Message(ctx, db, "default", "m") },
	} {
		if b, err := f(); b != nil || err != nil {
			t.Errorf("%s on an old schema = %v, %v", name, b, err)
		}
	}
	if !strings.Contains(donotcontact.LastSegment("https://x.example/in/ada/?q=1"), "ada") {
		t.Error("LastSegment")
	}
}
