package peoplenodes

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/peoplepatch"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

func contactTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`ALTER TABLE people ADD COLUMN kind TEXT NOT NULL DEFAULT 'person'`); err != nil {
		t.Fatal(err)
	}
	SetGlobalPeopleDB(db)
	return db
}

func saveItems(ctx context.Context, config map[string]interface{}, items ...map[string]interface{}) error {
	in := workflow.NodeInput{}
	for _, it := range items {
		in.Items = append(in.Items, workflow.NewItem(it))
	}
	_, err := (&PeopleSaveNode{}).Execute(ctx, in, config)
	return err
}

// An item with no social profile is saved as a GENERIC contact with its
// contact fields; match_on updates the stored person whose email matches.
func TestPeopleSaveContactFieldsAndMatchOn(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	db := contactTestDB(t)
	ctx := vault.ContextWithProfileID(context.Background(), "default")
	if err := saveItems(ctx, map[string]interface{}{}, map[string]interface{}{
		"emails": []interface{}{"Info@Acme.example"}, "phones": "+49 30 1234", "company": "Acme", "city": "Berlin",
		"custom_fields": map[string]interface{}{"tier": "gold"}, "external_id": "", "kind": "company", "source": "crawl",
	}); err != nil {
		t.Fatal(err)
	}
	var platform, user, emails, company, custom, kind string
	if err := db.QueryRow(`SELECT platform, platform_username, emails, company, custom_fields, kind FROM people`).
		Scan(&platform, &user, &emails, &company, &custom, &kind); err != nil {
		t.Fatal(err)
	}
	if platform != "GENERIC" || user != "info@acme.example" || emails != `["info@acme.example"]` || company != "Acme" || custom != `{"tier":"gold"}` || kind != "company" {
		t.Fatalf("saved %s %s %s %s %s %s", platform, user, emails, company, custom, kind)
	}

	// A LinkedIn person who has the email; match_on puts the item on them.
	if _, err := db.Exec(`INSERT INTO people (id, platform, platform_username, profile_id, emails) VALUES ('li', 'LINKEDIN', 'ada', 'default', '["ada@x.example"]')`); err != nil {
		t.Fatal(err)
	}
	if err := saveItems(ctx, map[string]interface{}{"match_on": "email"}, map[string]interface{}{
		"emails": "ADA@x.example", "city": "Paris", "custom_fields": map[string]interface{}{"seats": 3.0},
	}); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM people`).Scan(&n)
	var city string
	db.QueryRow(`SELECT city, custom_fields FROM people WHERE id = 'li'`).Scan(&city, &custom)
	if n != 2 || city != "Paris" || custom != `{"seats":"3"}` {
		t.Fatalf("match_on: %d people, li city %q custom %s", n, city, custom)
	}
	// A listing with only a website is keyed by its host.
	if err := saveItems(ctx, map[string]interface{}{}, map[string]interface{}{"website": "https://Shop.Example/about", "full_name": "Shop"}); err != nil {
		t.Fatal(err)
	}
	var site string
	if err := db.QueryRow(`SELECT website FROM people WHERE platform = 'GENERIC' AND platform_username = 'shop.example'`).Scan(&site); err != nil {
		t.Fatalf("website-only contact: %v", err)
	}
	if err := saveItems(ctx, map[string]interface{}{"match_on": "fax"}); err == nil {
		t.Fatal("match_on fax accepted")
	}
}

// A run an AI started or changed may mark a person suppressed, never lift it
// or grant consent; the user's own run never lifts it by accident either.
func TestPeopleSaveAIRunCannotUnsuppress(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	db := contactTestDB(t)
	base := vault.ContextWithProfileID(context.Background(), "default")
	ai := workflow.WithAIAuthored(base)
	if err := saveItems(ai, map[string]interface{}{}, map[string]interface{}{"emails": "x@y.example", "suppressed": true}); err != nil {
		t.Fatalf("an AI run marking suppressed: %v", err)
	}
	for _, item := range []map[string]interface{}{
		{"emails": "x@y.example", "suppressed": false},
		{"emails": "new@y.example", "consent": "granted"},
		{"emails": "x@y.example", "consent_at": "2020-01-01"}, // backdating
	} {
		if err := saveItems(ai, map[string]interface{}{}, item); !errors.Is(err, peoplepatch.ErrNotOperator) {
			t.Errorf("AI run %v: %v, want a refusal", item, err)
		}
	}
	if err := saveItems(base, map[string]interface{}{}, map[string]interface{}{"emails": "x@y.example", "suppressed": false}); err != nil {
		t.Fatal(err)
	}
	var s int
	db.QueryRow(`SELECT suppressed FROM people WHERE platform_username = 'x@y.example'`).Scan(&s)
	if s != 1 {
		t.Fatal("suppression was lifted")
	}
	// The user's run records consent.
	if err := saveItems(base, map[string]interface{}{}, map[string]interface{}{"emails": "ok@y.example", "consent": "granted"}); err != nil {
		t.Fatal(err)
	}
	var c string
	db.QueryRow(`SELECT consent FROM people WHERE platform_username = 'ok@y.example'`).Scan(&c)
	if c != "granted" {
		t.Fatalf("consent %q", c)
	}
}

// The user's own run does not change a withdrawn consent either: only
// `people consent` does. The rest of the item is still saved.
func TestPeopleSaveUserRunKeepsWithdrawnConsent(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	db := contactTestDB(t)
	base := vault.ContextWithProfileID(context.Background(), "default")
	if err := saveItems(base, map[string]interface{}{}, map[string]interface{}{"emails": "w@y.example", "consent": "withdrawn", "consent_at": "2024-05-01"}); err != nil {
		t.Fatal(err)
	}
	out, err := (&PeopleSaveNode{}).Execute(base, workflow.NodeInput{Items: []workflow.Item{workflow.NewItem(map[string]interface{}{
		"emails": "w@y.example", "consent": "granted", "consent_at": "2020-01-01", "city": "Bonn"})}}, map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	if note, _ := out[0].Items[0].JSON["people_save_note"].(string); !strings.Contains(note, "consent withdrawn") {
		t.Fatalf("output note %q, want it to say the withdrawn consent was kept", note)
	}
	// An item that asks for no such change carries no note.
	out, err = (&PeopleSaveNode{}).Execute(base, workflow.NodeInput{Items: []workflow.Item{workflow.NewItem(map[string]interface{}{
		"emails": "w@y.example", "city": "Bonn"})}}, map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := out[0].Items[0].JSON["people_save_note"]; has {
		t.Fatalf("note on an item that changed no do-not-contact state")
	}
	var c, at, city string
	if err := db.QueryRow(`SELECT consent, consent_at, COALESCE(city,'') FROM people WHERE platform_username = 'w@y.example'`).Scan(&c, &at, &city); err != nil {
		t.Fatal(err)
	}
	if c != "withdrawn" || !strings.HasPrefix(at, "2024-05-01") || city != "Bonn" {
		t.Fatalf("consent %q at %q city %q, want the withdrawal of 2024-05-01 kept and the city written", c, at, city)
	}
}

// A contact field of a type the node does not take (an address object from an
// API, suppressed as the text "false") is left out of that item: the rest of
// the item is saved and nothing is lifted.
func TestPeopleSaveSkipsAMistypedContactField(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	db := contactTestDB(t)
	base := vault.ContextWithProfileID(context.Background(), "default")
	if err := saveItems(base, map[string]interface{}{}, map[string]interface{}{
		"emails": "api@y.example", "city": "Berlin", "address": map[string]interface{}{"street": "Main St 1"}, "suppressed": true,
	}); err != nil {
		t.Fatalf("an item with an object address: %v", err)
	}
	var city string
	var address sql.NullString
	if err := db.QueryRow(`SELECT city, address FROM people WHERE platform_username = 'api@y.example'`).Scan(&city, &address); err != nil {
		t.Fatal(err)
	}
	if city != "Berlin" || address.Valid {
		t.Fatalf("city %q address %v", city, address)
	}
	for _, ctx := range []context.Context{base, workflow.WithAIAuthored(base)} {
		if err := saveItems(ctx, map[string]interface{}{}, map[string]interface{}{
			"emails": "api@y.example", "suppressed": "false", "consent": 1.0, "country": "DE",
		}); err != nil {
			t.Fatalf("an item with suppressed \"false\": %v", err)
		}
	}
	var s int
	var country string
	db.QueryRow(`SELECT suppressed, country FROM people WHERE platform_username = 'api@y.example'`).Scan(&s, &country)
	if s != 1 || country != "DE" {
		t.Fatalf("suppressed %d country %q", s, country)
	}
}

// A scraped item's source, external_id and kind (a followers list, a
// message's id) fill in what a stored person lacks and never overwrite what
// they have; a new person takes them all.
func TestPeopleSaveKeepsStoredSourceExternalIDAndKind(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	db := contactTestDB(t)
	ctx := vault.ContextWithProfileID(context.Background(), "default")
	item := func(source, ext, kind string) map[string]interface{} {
		return map[string]interface{}{"profile_url": "https://www.linkedin.com/in/ann/", "full_name": "Ann", "platform": "linkedin",
			"source": source, "external_id": ext, "kind": kind}
	}
	read := func() (source, ext, kind string) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(source,''), COALESCE(external_id,''), kind FROM people WHERE platform_username = 'ann'`).
			Scan(&source, &ext, &kind); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := saveItems(ctx, map[string]interface{}{}, item("crawl", "lst-1", "company")); err != nil {
		t.Fatal(err)
	}
	if s, e, k := read(); s != "crawl" || e != "lst-1" || k != "company" {
		t.Fatalf("new person: %q %q %q", s, e, k)
	}
	if err := saveItems(ctx, map[string]interface{}{}, item("followers", "msg-9", "person")); err != nil {
		t.Fatal(err)
	}
	if s, e, k := read(); s != "crawl" || e != "lst-1" || k != "company" {
		t.Fatalf("a scraped item overwrote the person: %q %q %q", s, e, k)
	}
	if _, err := db.Exec(`UPDATE people SET source = NULL, external_id = NULL WHERE platform_username = 'ann'`); err != nil {
		t.Fatal(err)
	}
	if err := saveItems(ctx, map[string]interface{}{}, item("followers", "msg-9", "person")); err != nil {
		t.Fatal(err)
	}
	if s, e, k := read(); s != "followers" || e != "msg-9" || k != "company" {
		t.Fatalf("empty fields were not filled in: %q %q %q", s, e, k)
	}
}
