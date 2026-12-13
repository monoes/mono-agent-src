package chat

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplepatch"
	"github.com/monoes/mono-agent/internal/peoplereview"
)

// upsert_person takes the contact fields of #1929, merges lists and custom
// fields, finds a person by match_on, and makes a contact with no platform
// a GENERIC one.
func TestUpsertPersonContactFields(t *testing.T) {
	db := newMonoagentTestDB(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	ctx := context.Background()
	up := func(args string) string {
		t.Helper()
		out, err := mt.ExecuteContext(ctx, "upsert_person", args)
		if err != nil {
			t.Fatalf("upsert_person %s: %v", args, err)
		}
		var r struct {
			PersonID string `json:"person_id"`
		}
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r.PersonID
	}
	id := up(`{"emails":"Info@Acme.example","phones":["+49 30 1234"],"company":"Acme","city":"Berlin","country":"DE",
		"address":"Main St 1","external_id":"dir-42","website":"acme.example","custom_fields":{"tier":"gold"},
		"source":"crawl","consent":"unknown","kind":"company","full_name":"Acme GmbH"}`)
	doc, err := GetPerson(db.DB, "default", id)
	if err != nil {
		t.Fatal(err)
	}
	if doc["platform"] != "GENERIC" || doc["platform_username"] != "dir-42" {
		t.Fatalf("identity: %v %v", doc["platform"], doc["platform_username"])
	}
	for k, want := range map[string]any{"company": "Acme", "city": "Berlin", "country": "DE", "address": "Main St 1",
		"external_id": "dir-42", "website": "acme.example", "source": "crawl", "kind": "company", "consent": "unknown"} {
		if doc[k] != want {
			t.Errorf("%s = %v, want %v", k, doc[k], want)
		}
	}
	if !reflect.DeepEqual(doc["emails"], []string{"info@acme.example"}) {
		t.Errorf("emails = %v", doc["emails"])
	}

	// match_on finds the same row by its phone and merges.
	if got := up(`{"match_on":"phone","phones":"+4930-1234","emails":["sales@acme.example"],"custom_fields":{"seats":"5"},"city":"Hamburg"}`); got != id {
		t.Fatalf("match_on phone made %s, want %s", got, id)
	}
	doc, _ = GetPerson(db.DB, "default", id)
	if !reflect.DeepEqual(doc["emails"], []string{"info@acme.example", "sales@acme.example"}) || doc["city"] != "Hamburg" || doc["company"] != "Acme" {
		t.Fatalf("after merge: %v %v %v", doc["emails"], doc["city"], doc["company"])
	}
	if !reflect.DeepEqual(doc["custom_fields"], map[string]string{"tier": "gold", "seats": "5"}) {
		t.Fatalf("custom_fields = %v", doc["custom_fields"])
	}
	// A match_on with no match creates a new person.
	if got := up(`{"match_on":"email","emails":"new@other.example"}`); got == id {
		t.Fatal("an unmatched email updated the old person")
	}

	people, err := ListPeople(db.DB, "default", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	var row PersonSummary
	for _, p := range people {
		if p.ID == id {
			row = p
		}
	}
	if row.Company != "Acme" || row.Kind != "company" || len(row.Emails) != 2 {
		t.Fatalf("list row = %+v", row)
	}

	for _, bad := range []string{`{}`, `{"platform":"linkedin"}`, `{"match_on":"email"}`, `{"match_on":"fax","emails":"a@b.example"}`, `{"emails":"a@b.example","kind":"robot"}`} {
		if _, err := mt.ExecuteContext(ctx, "upsert_person", bad); err == nil {
			t.Errorf("upsert_person %s was accepted", bad)
		}
	}
}

// The chat and the MCP server never make a person contactable again: they
// may mark one suppressed or withdrawn, but not lift it or grant consent.
// A person reached through match_on is guarded as well, approval included.
func TestUpsertPersonCannotUnsuppress(t *testing.T) {
	db := newMonoagentTestDB(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	ctx := context.Background()
	if _, err := mt.ExecuteContext(ctx, "upsert_person", `{"emails":"x@y.example","suppressed":true,"consent":"withdrawn"}`); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		`{"emails":"x@y.example","suppressed":false}`,
		`{"match_on":"email","emails":"X@Y.example","consent":"unknown"}`,
		`{"emails":"other@y.example","consent":"granted"}`,
	} {
		_, err := mt.ExecuteContext(ctx, "upsert_person", args)
		if !errors.Is(err, peoplepatch.ErrNotOperator) {
			t.Errorf("%s: %v, want a refusal", args, err)
		}
	}
	var suppressed int
	var consent string
	if err := db.DB.QueryRow(`SELECT suppressed, consent FROM people WHERE platform_username = 'x@y.example'`).Scan(&suppressed, &consent); err != nil {
		t.Fatal(err)
	}
	if suppressed != 1 || consent != "withdrawn" {
		t.Fatalf("suppressed %d consent %q", suppressed, consent)
	}
	if n := 0; db.DB.QueryRow(`SELECT COUNT(*) FROM people WHERE platform_username = 'other@y.example'`).Scan(&n) == nil && n != 0 {
		t.Fatal("a refused write created a person")
	}

	// Approval through match_on is refused too.
	if _, err := mt.ExecuteContext(ctx, "upsert_person", `{"platform":"linkedin","platform_username":"ada","emails":"ada@x.example"}`); err != nil {
		t.Fatal(err)
	}
	_, err := mt.ExecuteContext(ctx, "upsert_person", `{"match_on":"email","emails":"ada@x.example","category":"approved","introduction":"Hi"}`)
	if err == nil || !strings.Contains(err.Error(), peoplereview.ErrNotOperator.Error()) {
		t.Fatalf("approval through match_on: %v", err)
	}
}
