package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplereview"
	"github.com/monoes/mono-agent/internal/secrets"
)

// upsert_person on a stored person writes only the fields the call names: a
// field it leaves out (or sends as null) keeps its value, and an approved
// person stays approved unless the drafted text changes.
func TestUpsertPersonKeepsFieldsNotNamed(t *testing.T) {
	db := newMonoagentTestDB(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	ctx := context.Background()
	up := func(args string) {
		t.Helper()
		if _, err := mt.ExecuteContext(ctx, "upsert_person", args); err != nil {
			t.Fatalf("upsert_person %s: %v", args, err)
		}
	}
	type row struct{ id, name, category, job, intro string }
	read := func() (r row) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT id, COALESCE(full_name,''), COALESCE(category,''), COALESCE(job_title,''), COALESCE(introduction,'')
			FROM people WHERE platform = 'LINKEDIN' AND platform_username = 'ada' AND profile_id = 'default'`).
			Scan(&r.id, &r.name, &r.category, &r.job, &r.intro); err != nil {
			t.Fatal(err)
		}
		return r
	}

	up(`{"platform":"linkedin","platform_username":"ada","full_name":"Ada L","category":"pending_approval","introduction":"Hi Ada"}`)
	if _, err := peoplereview.Approve(ctx, db.DB, "default", read().id, ""); err != nil {
		t.Fatal(err)
	}

	up(`{"platform":"linkedin","platform_username":"ada","job_title":"Engineer"}`)
	want := row{read().id, "Ada L", peoplereview.Approved, "Engineer", "Hi Ada"}
	if got := read(); got != want {
		t.Fatalf("after a job_title update: %+v, want %+v", got, want)
	}

	up(`{"platform":"linkedin","platform_username":"ada","full_name":null,"category":null,"job_title":null,"introduction":null}`)
	if got := read(); got != want {
		t.Fatalf("after nulls: %+v, want %+v", got, want)
	}

	// A field named empty is cleared, and only that one.
	up(`{"platform":"linkedin","platform_username":"ada","job_title":""}`)
	want.job = ""
	if got := read(); got != want {
		t.Fatalf("after clearing job_title: %+v, want %+v", got, want)
	}

	// Clearing the approved text changes it: back to the queue.
	up(`{"platform":"linkedin","platform_username":"ada","introduction":""}`)
	want.intro, want.category = "", peoplereview.Pending
	if got := read(); got != want {
		t.Fatalf("after clearing the introduction: %+v, want %+v", got, want)
	}
}

// update_secret replaces the whole field set, so one that leaves a field out
// is refused unless the call says to drop it.
func TestUpdateSecretKeepsFieldsNotNamed(t *testing.T) {
	db := newMonoagentTestDB(t)
	redirectBackupDir(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	ctx := context.Background()
	out, err := mt.ExecuteContext(ctx, "add_secret", `{"kind":"secret","name":"cloud","fields":{"key_id":"k-old","key":"s-old"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var added struct {
		ID string `json:"id"`
	}
	mustJSON(t, out, &added)
	fields := func() map[string]string {
		t.Helper()
		f, _, err := secrets.DecryptFields(ctx, db.DB, "default", added.ID)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	_, err = mt.ExecuteContext(ctx, "update_secret", `{"id":"`+added.ID+`","fields":{"key":"s-new"}}`)
	if err == nil || !strings.Contains(err.Error(), "replace_fields") || strings.Contains(err.Error(), "key_id") {
		t.Fatalf("a partial field set: %v, want a refusal that names no field", err)
	}
	if f := fields(); f["key_id"] != "k-old" || f["key"] != "s-old" {
		t.Fatalf("a refused update changed the entry: %d fields", len(f))
	}
	if _, err := mt.ExecuteContext(ctx, "update_secret", `{"id":"`+added.ID+`","fields":{"key_id":"k-new","key":"s-new"}}`); err != nil {
		t.Fatalf("the whole set: %v", err)
	}
	if _, err := mt.ExecuteContext(ctx, "update_secret", `{"id":"`+added.ID+`","fields":{"key":"only"},"replace_fields":true}`); err != nil {
		t.Fatalf("replace_fields: %v", err)
	}
	if f := fields(); len(f) != 1 || f["key"] != "only" {
		t.Fatalf("after replace_fields: %d fields", len(f))
	}
}
