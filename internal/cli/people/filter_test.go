package people

import (
	"testing"
)

func TestPeopleListFilterContactFields(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	for _, q := range []string{
		`UPDATE people SET emails = '["info@acme.example"]', phones = '["+49 (30) 123-456"]', city = 'Berlin',
			country = 'DE', company = 'Acme', source = 'crawl', consent = 'granted', external_id = 'ext-1',
			custom_fields = '{"segment":"dentist","a.b":"dot"}', created_at = '2026-09-01' WHERE id = 'p1'`,
		`UPDATE people SET emails = 'not json', custom_fields = 'not json', suppressed = 1, city = 'Hamburg',
			created_at = '2026-09-02' WHERE id = 'p2'`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, city)
			VALUES ('x1', 'other', 'GENERIC', 'x1', '["info@acme.example"]', 'Berlin')`,
	} {
		if _, err := db.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	type row struct {
		ID string `json:"id"`
	}
	ids := func(cmd string, filters ...string) []string {
		t.Helper()
		args := []string{cmd}
		for _, f := range filters {
			args = append(args, "--filter", f)
		}
		out, err := runPeople(t, cfg, args...)
		var got []string
		for _, r := range decodeJSON[[]row](t, out, err) {
			got = append(got, r.ID)
		}
		return got
	}
	for _, c := range []struct {
		filters []string
		want    string
	}{
		{[]string{"email=Info@ACME.example"}, "p1"},
		{[]string{"phone=+4930123456"}, "p1"},
		{[]string{"city=berlin"}, "p1"},
		{[]string{"country=DE", "company=acme", "source=crawl"}, "p1"},
		{[]string{"consent=GRANTED"}, "p1"},
		{[]string{"consent=unknown"}, "p2"},
		{[]string{"external_id=ext-1"}, "p1"},
		{[]string{"suppressed=true"}, "p2"},
		{[]string{"suppressed=false"}, "p1"},
		{[]string{"custom.segment=dentist"}, "p1"},
		{[]string{"custom.a.b=dot"}, "p1"}, // one key with a dot, not a nested path
		{[]string{"custom.segment=vet"}, ""},
		{[]string{"city=Berlin", "suppressed=true"}, ""},
	} {
		got := ids("list", c.filters...)
		if (c.want == "" && len(got) != 0) || (c.want != "" && (len(got) != 1 || got[0] != c.want)) {
			t.Errorf("list %v = %v, want %q", c.filters, got, c.want)
		}
	}

	out, err := runPeople(t, cfg, "count", "--filter", "city=Berlin")
	if n := decodeJSON[map[string]int](t, out, err)["count"]; n != 1 {
		t.Errorf("count --filter city=Berlin = %d, want 1", n)
	}

	for _, bad := range []string{"custom.seg'ment=x", `custom.a"b=x`, "custom.=x", "name=Sam", "city", "suppressed=maybe",
		"consent=yes", "email=not-an-email"} {
		for _, cmd := range []string{"list", "count"} {
			if _, err := runPeople(t, cfg, cmd, "--filter", bad); exitCode(err) != 3 {
				t.Errorf("%s --filter %q: exit %d, want 3", cmd, bad, exitCode(err))
			}
		}
	}
}

func TestPeopleGetShowsContactFields(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := db.DB.Exec(`UPDATE people SET emails = '["a@b.example"]', city = 'Berlin', consent = 'withdrawn',
		suppressed = 1, custom_fields = '{"k":"v"}' WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	out, err := runPeople(t, cfg, "get", "p1")
	p := decodeJSON[map[string]any](t, out, err)
	if emails, _ := p["emails"].([]any); len(emails) != 1 || emails[0] != "a@b.example" ||
		p["city"] != "Berlin" || p["consent"] != "withdrawn" || p["suppressed"] != true ||
		p["custom_fields"].(map[string]any)["k"] != "v" {
		t.Fatalf("get = %v", p)
	}
}
