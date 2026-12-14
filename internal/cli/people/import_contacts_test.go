package people

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// contactOf reads the contact fields of the person matched by where.
type contactFields struct {
	id, platform, username, company, city, source, consent, consentAt string
	emails, phones                                                    []string
	custom                                                            map[string]string
	suppressed                                                        bool
}

func contactOf(t *testing.T, db *storage.Database, where string, args ...any) contactFields {
	t.Helper()
	var c contactFields
	var emails, phones, custom string
	var suppressed int
	err := db.DB.QueryRow(`SELECT id, platform, platform_username, COALESCE(company,''), COALESCE(city,''), COALESCE(source,''),
		COALESCE(consent,''), COALESCE(consent_at,''), COALESCE(emails,''), COALESCE(phones,''), COALESCE(custom_fields,''), COALESCE(suppressed,0)
		FROM people WHERE `+where, args...).Scan(&c.id, &c.platform, &c.username, &c.company, &c.city, &c.source,
		&c.consent, &c.consentAt, &emails, &phones, &custom, &suppressed)
	if err != nil {
		t.Fatalf("reading person %s %v: %v", where, args, err)
	}
	c.emails, c.phones, c.custom, c.suppressed = jsonList(emails), jsonList(phones), customMap(custom), suppressed != 0
	return c
}

func countPeople(t *testing.T, db *storage.Database) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM people WHERE profile_id='default'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func reportOf(t *testing.T, out string) importReport {
	t.Helper()
	var r importReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("report %q: %v", out, err)
	}
	return r
}

// A CSV of business contacts imports without --platform: generic contacts,
// several emails split on ";" and "|", custom.<key> columns as custom fields.
func TestPeopleImportCSVBusinessContacts(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	f := writeFile(t, "c.csv", "full_name,kind,company,emails,phones,city,external_id,source,custom.tier,custom.seats\n"+
		"Praxis Weber,company,Weber GmbH,INFO@weber.example; dr@weber.example|fwd@weber.example,+49 30 1234567,Berlin,alm-1,crawl,gold,3\n"+
		"Café Rot,company,,hello@rot.example,,Hamburg,,inbox,,\n")
	out, err := runPeople(t, cfg, "import", "--file", f)
	if err != nil {
		t.Fatal(err)
	}
	if r := reportOf(t, out); r.Created != 2 || r.Merged != 0 || r.Skipped != 0 {
		t.Fatalf("report = %+v", r)
	}
	w := contactOf(t, db, "external_id = ?", "alm-1")
	if !strings.EqualFold(w.platform, "generic") || w.username == "" {
		t.Errorf("platform/username = %q/%q, want a generic key", w.platform, w.username)
	}
	if !reflect.DeepEqual(w.emails, []string{"info@weber.example", "dr@weber.example", "fwd@weber.example"}) {
		t.Errorf("emails = %q", w.emails)
	}
	if len(w.phones) != 1 || w.company != "Weber GmbH" || w.city != "Berlin" || w.source != "crawl" {
		t.Errorf("contact = %+v", w)
	}
	if !reflect.DeepEqual(w.custom, map[string]string{"tier": "gold", "seats": "3"}) {
		t.Errorf("custom = %v", w.custom)
	}
	r := contactOf(t, db, "full_name = ?", "Café Rot")
	if !reflect.DeepEqual(r.emails, []string{"hello@rot.example"}) || r.custom != nil {
		t.Errorf("second row = %+v", r)
	}
}

// JSON accepts emails as an array or one string, the singular email key,
// a custom_fields object and consent; consent granted without consent_at is
// dated now.
func TestPeopleImportJSONContacts(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	asOperator(t) // the import records consent, which is the user's
	f := writeJSON(t, `[
	 {"full_name":"Ann","email":"ann@a.example","emails":["ann2@a.example"],"phone":"+1 555 0100","custom_fields":{"plan":"pro","seats":5},"consent":"granted","external_id":"a1"},
	 {"full_name":"Bo","emails":"bo@b.example;bo2@b.example","consent":"withdrawn","consent_at":"2026-01-02","suppressed":true}
	]`)
	if _, err := runPeople(t, cfg, "import", "--file", f); err != nil {
		t.Fatal(err)
	}
	a := contactOf(t, db, "full_name = 'Ann'")
	if !reflect.DeepEqual(a.emails, []string{"ann2@a.example", "ann@a.example"}) || len(a.phones) != 1 {
		t.Errorf("Ann emails/phones = %q %q", a.emails, a.phones)
	}
	if !reflect.DeepEqual(a.custom, map[string]string{"plan": "pro", "seats": "5"}) {
		t.Errorf("Ann custom = %v", a.custom)
	}
	if a.consent != "granted" || a.consentAt == "" {
		t.Errorf("Ann consent = %q at %q, want granted with a time", a.consent, a.consentAt)
	}
	b := contactOf(t, db, "full_name = 'Bo'")
	if len(b.emails) != 2 || b.consent != "withdrawn" || !strings.HasPrefix(b.consentAt, "2026-01-02") || !b.suppressed {
		t.Errorf("Bo = %+v", b)
	}
}

// Re-importing a contact merges emails and custom fields and keeps what the
// row leaves out.
func TestPeopleImportMergesListsOnUpdate(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	first := writeJSON(t, `[{"external_id":"x1","full_name":"Xen","company":"Old","emails":["a@x.example"],"custom_fields":{"a":"1","b":"2"}}]`)
	second := writeJSON(t, `[{"external_id":"x1","emails":["b@x.example","a@x.example"],"custom_fields":{"b":"3","c":"4","a":null}}]`)
	for _, f := range []string{first, second} {
		if _, err := runPeople(t, cfg, "import", "--file", f); err != nil {
			t.Fatal(err)
		}
	}
	c := contactOf(t, db, "external_id = 'x1'")
	if !reflect.DeepEqual(c.emails, []string{"a@x.example", "b@x.example"}) {
		t.Errorf("emails = %q", c.emails)
	}
	if !reflect.DeepEqual(c.custom, map[string]string{"b": "3", "c": "4"}) {
		t.Errorf("custom = %v", c.custom)
	}
	if c.company != "Old" {
		t.Errorf("company = %q, want the stored one kept", c.company)
	}
	if n := countPeople(t, db); n != 3 { // p1, p2 and x1
		t.Errorf("%d people, want 3", n)
	}
}

// --match-on email merges a row into the person that already holds one of
// its emails, a social-platform person included.
func TestPeopleImportMatchOnEmailMergesIntoSocialPerson(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := db.DB.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, custom_fields)
		VALUES ('ig1', 'default', 'INSTAGRAM', 'ann.ig', 'Ann', '["ann@a.example"]', '{"a":"1"}')`); err != nil {
		t.Fatal(err)
	}
	before := countPeople(t, db)
	f := writeJSON(t, `[{"emails":["ANN@a.example","ann.work@a.example"],"company":"Acme","custom_fields":{"b":"2"}}]`)
	out, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email")
	if err != nil {
		t.Fatal(err)
	}
	if r := reportOf(t, out); r.Merged != 1 || r.Created != 0 {
		t.Errorf("report = %+v, want one merged", r)
	}
	if n := countPeople(t, db); n != before {
		t.Errorf("%d people after the import, want %d", n, before)
	}
	c := contactOf(t, db, "id = 'ig1'")
	if c.platform != "INSTAGRAM" || c.username != "ann.ig" || c.company != "Acme" {
		t.Errorf("person = %+v", c)
	}
	if !reflect.DeepEqual(c.emails, []string{"ann@a.example", "ann.work@a.example"}) || !reflect.DeepEqual(c.custom, map[string]string{"a": "1", "b": "2"}) {
		t.Errorf("emails = %q custom = %v", c.emails, c.custom)
	}
}

// --dry-run saves nothing and reports what the import would do.
func TestPeopleImportDryRun(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := db.DB.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, emails)
		VALUES ('e1', 'default', 'generic', 'old@x.example', '["old@x.example"]')`); err != nil {
		t.Fatal(err)
	}
	before := countPeople(t, db)
	f := writeJSON(t, `[{"emails":"new@x.example"},{"emails":"old@x.example","city":"Bonn"},{"full_name":"Nobody"},{"platform":"x","full_name":"No handle"}]`)
	out, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	r := reportOf(t, out)
	if !r.DryRun || r.Created != 1 || r.Merged != 1 || r.Skipped != 2 || len(r.SkippedRows) != 2 || r.SkippedRows[0].Row != 3 || r.SkippedRows[1].Row != 4 {
		t.Errorf("report = %+v", r)
	}
	if n := countPeople(t, db); n != before {
		t.Errorf("%d people after a dry run, want %d", n, before)
	}
	if c := contactOf(t, db, "id = 'e1'"); c.city != "" {
		t.Errorf("city = %q after a dry run", c.city)
	}

	cfg.JSONOutput = false
	text, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email", "--dry-run")
	if err != nil || !strings.Contains(text, "1 would be created, 1 merged, 2 skipped") || !strings.Contains(text, "row 3 skipped") {
		t.Errorf("text report = %q, %v", text, err)
	}
	text, err = runPeople(t, cfg, "import", "--file", f, "--match-on", "email")
	if err != nil || !strings.Contains(text, "1 created, 1 merged, 2 skipped") {
		t.Errorf("text report = %q, %v", text, err)
	}
	if c := contactOf(t, db, "id = 'e1'"); c.city != "Bonn" {
		t.Errorf("city = %q after the import", c.city)
	}
}

// The user's own import does not lift a do-not-contact mark nor change a
// withdrawn consent: the rest of the row is written and the report names the
// row. Only `people consent` and `people unsuppress` change them.
func TestPeopleImportKeepsDoNotContact(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	asOperator(t)
	if _, err := db.DB.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, emails, consent, consent_at, suppressed) VALUES
		('w1', 'default', 'GENERIC', 'w@x.example', '["w@x.example"]', 'withdrawn', '2024-05-01 00:00:00', 0),
		('s1', 'default', 'GENERIC', 's@x.example', '["s@x.example"]', 'unknown', NULL, 1)`); err != nil {
		t.Fatal(err)
	}
	f := writeJSON(t, `[{"emails":"w@x.example","consent":"granted","city":"Bonn"},
	 {"emails":"s@x.example","suppressed":false,"city":"Köln"},
	 {"emails":"w@x.example","consent":"withdrawn"}]`)
	check := func(r importReport) {
		t.Helper()
		if r.Merged != 3 || r.Skipped != 0 || len(r.KeptRows) != 2 || r.KeptRows[0].Row != 1 || r.KeptRows[1].Row != 2 {
			t.Errorf("report = %+v", r)
		}
	}
	out, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	check(reportOf(t, out))
	out, err = runPeople(t, cfg, "import", "--file", f, "--match-on", "email")
	if err != nil {
		t.Fatal(err)
	}
	check(reportOf(t, out))
	w := contactOf(t, db, "id = 'w1'")
	if w.consent != "withdrawn" || w.consentAt != "2024-05-01 00:00:00" || w.city != "Bonn" {
		t.Errorf("w1 = %+v", w)
	}
	if s := contactOf(t, db, "id = 's1'"); !s.suppressed || s.city != "Köln" {
		t.Errorf("s1 = %+v", s)
	}
	cfg.JSONOutput = false
	text, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email", "--dry-run")
	if err != nil || !strings.Contains(text, "row 1: kept do-not-contact") || !strings.Contains(text, "row 2: kept do-not-contact") ||
		!strings.Contains(text, "people unsuppress") || strings.Contains(text, "row 3:") {
		t.Errorf("text report = %q, %v", text, err)
	}
}

// An invalid consent fails the import, naming the row; nothing is saved.
func TestPeopleImportRejectsInvalidConsent(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	before := countPeople(t, db)
	f := writeJSON(t, `[{"emails":"a@x.example"},{"emails":"b@x.example","consent":"maybe"}]`)
	_, err := runPeople(t, cfg, "import", "--file", f)
	if err == nil || exitCode(err) != 3 || !strings.Contains(err.Error(), "row 2") {
		t.Fatalf("err = %v, want exit 3 naming row 2", err)
	}
	if n := countPeople(t, db); n != before {
		t.Errorf("%d people stored from a refused import", n-before)
	}
}

func TestPeopleImportRejectsBadMatchOnAndFormat(t *testing.T) {
	cfg, _ := newReviewCLITestDB(t)
	f := writeJSON(t, `[]`)
	for _, args := range [][]string{{"--match-on", "name"}, {"--format", "xml"}} {
		if _, err := runPeople(t, cfg, append([]string{"import", "--file", f}, args...)...); exitCode(err) != 3 {
			t.Errorf("%v: err = %v, want exit 3", args, err)
		}
	}
}

// Two rows of one file holding the same email are one person under
// --match-on email, whatever else keys them.
func TestPeopleImportMatchOnWithinOneFile(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	f := writeJSON(t, `[{"external_id":"a","emails":"same@x.example"},{"external_id":"b","emails":["other@x.example","SAME@x.example"]}]`)
	out, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email")
	if err != nil {
		t.Fatal(err)
	}
	if r := reportOf(t, out); r.Created != 1 || r.Merged != 1 {
		t.Errorf("report = %+v", r)
	}
	c := contactOf(t, db, "external_id = 'b'")
	if !reflect.DeepEqual(c.emails, []string{"same@x.example", "other@x.example"}) {
		t.Errorf("emails = %q", c.emails)
	}
}
