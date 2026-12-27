package peopledupes

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// Rows of one profile that share an email, a phone or an external id are one
// group, a chain included; another profile's row never joins.
func TestFindGroupsByContactFields(t *testing.T) {
	db := testDB(t)
	ins := func(id, profile, platform, user, emails, phones, ext string) {
		exec(t, db, `INSERT INTO people (id, profile_id, platform, platform_username, emails, phones, external_id)
			VALUES (?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''))`, id, profile, platform, user, emails, phones, ext)
	}
	ins("g1", "prof", "GENERIC", "info@acme.example", `["info@acme.example"]`, "", "")
	ins("g2", "prof", "GENERIC", "+49301234", `["sales@acme.example"]`, `["+49 30 1234"]`, "")
	ins("g3", "prof", "GENERIC", "dir-9", `["Info@Acme.example"]`, `["+49-30-1234"]`, "dir-9") // email of g1, phone of g2
	ins("g4", "prof", "GENERIC", "x-1", "", "", "dir-7")
	ins("g5", "prof", "GENERIC", "x-2", "", "", "dir-7")
	ins("g6", "prof", "GENERIC", "lonely", `["lonely@x.example"]`, "", "")
	ins("o1", "other", "GENERIC", "info@acme.example", `["info@acme.example"]`, "", "")
	groups, err := Find(context.Background(), db, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %+v", groups)
	}
	sizes := map[string]int{}
	for _, g := range groups {
		sizes[g.Reason] += len(g.Members)
		if g.Conflict != "" {
			t.Errorf("conflict on generic contacts: %+v", g)
		}
	}
	if sizes[ReasonEmail]+sizes[ReasonPhone] != 3 || sizes[ReasonExternalID] != 2 {
		t.Fatalf("sizes = %v (%+v)", sizes, groups)
	}
}

// Two social profiles that only share an email are not merged unseen; a
// generic contact sharing it merges into the profile, which wins.
func TestContactGroupOfTwoProfilesIsAConflict(t *testing.T) {
	db := testDB(t)
	exec(t, db, `INSERT INTO people (id, profile_id, platform, platform_username, emails) VALUES
		('li', 'prof', 'LINKEDIN', 'ada', '["ada@x.example"]'),
		('ig', 'prof', 'INSTAGRAM', 'ada_l', '["ada@x.example"]')`)
	groups, err := Find(context.Background(), db, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Conflict == "" {
		t.Fatalf("groups = %+v", groups)
	}

	db2 := testDB(t)
	exec(t, db2, `INSERT INTO people (id, profile_id, platform, platform_username, emails, full_name, city) VALUES
		('gen', 'prof', 'GENERIC', 'ada@x.example', '["ada@x.example"]', 'Ada', 'Paris'),
		('li', 'prof', 'LINKEDIN', 'ada', '["Ada@X.example"]', NULL, NULL)`)
	groups, err = Find(context.Background(), db2, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Winner != "li" || groups[0].Conflict != "" {
		t.Fatalf("groups = %+v", groups)
	}
}

// A merge keeps the union of emails, phones and custom fields, and never
// loses a do-not-contact mark or a withdrawn consent.
func TestMergeKeepsContactFieldsAndSuppression(t *testing.T) {
	db := testDB(t)
	exec(t, db, `INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones, custom_fields, consent, consent_at, suppressed) VALUES
		('w', 'prof', 'LINKEDIN', 'ada', 'Ada Lovelace', '["ada@x.example"]', '["+1 555 0100"]', '{"tier":"gold"}', 'granted', '2026-01-01 00:00:00', 0),
		('l1', 'prof', 'GENERIC', 'ada@x.example', NULL, '["ada@x.example","ada@work.example"]', NULL, '{"tier":"silver","seats":"3"}', 'withdrawn', '2026-02-02 00:00:00', 0),
		('l2', 'prof', 'GENERIC', '+15550100', NULL, NULL, '["+1-555-0100","+1 555 0199"]', NULL, 'unknown', NULL, 1)`)
	ctx := context.Background()
	groups, err := Find(ctx, db, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Winner != "w" || len(groups[0].Members) != 3 {
		t.Fatalf("groups = %+v", groups)
	}
	res, err := Apply(ctx, db, "prof", groups, undoFile(t))
	if err != nil || res[0].Err != "" || res[0].Merged != 2 {
		t.Fatalf("apply: %+v %v", res, err)
	}
	var emails, phones, custom, consent, consentAt string
	var suppressed int
	if err := db.QueryRow(`SELECT emails, phones, custom_fields, consent, CAST(consent_at AS TEXT), suppressed FROM people WHERE id = 'w'`).
		Scan(&emails, &phones, &custom, &consent, &consentAt, &suppressed); err != nil {
		t.Fatal(err)
	}
	if emails != `["ada@x.example","ada@work.example"]` || phones != `["+1 555 0100","+1 555 0199"]` {
		t.Errorf("lists: %s %s", emails, phones)
	}
	if custom != `{"seats":"3","tier":"gold"}` {
		t.Errorf("custom: %s", custom)
	}
	if consent != "withdrawn" || consentAt == "" || consentAt[:10] != "2026-02-02" || suppressed != 1 {
		t.Errorf("consent %q at %q suppressed %d", consent, consentAt, suppressed)
	}
	// The merge writes consent_at as every other writer does, a time.
	var at sql.NullTime
	if err := db.QueryRow(`SELECT consent_at FROM people WHERE id = 'w'`).Scan(&at); err != nil ||
		!at.Valid || !at.Time.Equal(time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("consent_at = %v %v", at, err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM people WHERE profile_id = 'prof'`); n != 1 {
		t.Errorf("%d rows left", n)
	}
}

// Colleagues who share a switchboard phone but have different full names or
// different personal emails are flagged as a conflict, and external_id is
// scoped by source so IDs from different systems do not collide.
func TestContactConflictsOnDifferentNamesEmailsAndSourceScopedExternalID(t *testing.T) {
	db := testDB(t)
	exec(t, db, `INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones) VALUES
		('a', 'prof', 'GENERIC', 'ann', 'Ann Ito', '["ann@acme.example"]', '["+1 555 0100"]'),
		('b', 'prof', 'GENERIC', 'bob', 'Bob Ray', '["bob@acme.example"]', '["+1-555-0100"]')`)
	groups, err := Find(context.Background(), db, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Conflict == "" {
		t.Fatalf("colleagues sharing a switchboard phone must conflict: %+v", groups)
	}
	if groups[0].Members[0].FullName == "" || groups[0].Members[1].FullName == "" {
		t.Fatalf("Member.FullName must be populated: %+v", groups[0].Members)
	}

	// Even without full names, two contacts with disjoint emails sharing only a phone conflict.
	db2 := testDB(t)
	exec(t, db2, `INSERT INTO people (id, profile_id, platform, platform_username, emails, phones) VALUES
		('a', 'prof', 'GENERIC', 'a', '["ann@acme.example"]', '["+1 555 0100"]'),
		('b', 'prof', 'GENERIC', 'b', '["bob@acme.example"]', '["+1-555-0100"]')`)
	groups, err = Find(context.Background(), db2, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Conflict == "" {
		t.Fatalf("disjoint emails sharing only a phone must conflict: %+v", groups)
	}

	// Same external_id from two different sources must not group together;
	// same external_id from the same source still groups.
	db3 := testDB(t)
	exec(t, db3, `INSERT INTO people (id, profile_id, platform, platform_username, external_id, source) VALUES
		('h1', 'prof', 'GENERIC', 'u1', '1001', 'hubspot'),
		('s1', 'prof', 'GENERIC', 'u2', '1001', 'salesforce'),
		('h2', 'prof', 'GENERIC', 'u3', '1001', 'HubSpot')`)
	groups, err = Find(context.Background(), db3, "prof")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("expected only the two hubspot rows to group, got %+v", groups)
	}
	for _, m := range groups[0].Members {
		if m.ID == "s1" {
			t.Fatalf("salesforce row s1 collided with hubspot external_id: %+v", groups[0])
		}
	}
}
