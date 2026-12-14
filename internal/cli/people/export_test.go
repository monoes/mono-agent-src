package people

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/storage"
)

// readCSV returns the header and the records of a CSV file, records sorted.
func readCSV(t *testing.T, path string) ([]string, [][]string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil || len(recs) == 0 {
		t.Fatalf("reading %s: %v", path, err)
	}
	body := recs[1:]
	sort.Slice(body, func(i, j int) bool { return strings.Join(body[i], ",") < strings.Join(body[j], ",") })
	return recs[0], body
}

// An export written as CSV imports into another database and exports there
// to the same file: every column, the custom ones included, survives.
func TestPeopleExportCSVRoundTrip(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	asOperator(t) // the import records consent, which is the user's
	consentAt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := db.UpsertPerson(&storage.Person{
		ID: "ig-1", ProfileID: "default", Platform: "INSTAGRAM", PlatformUsername: "weber.ig", FullName: "Praxis Weber",
		Kind: "company", Emails: []string{"info@weber.example"}, Phones: []string{"+49 30 1234567"},
		Company: "Weber GmbH", City: "Berlin", Country: "DE", ExternalID: "alm-7", Source: "crawl",
		Consent: "granted", ConsentAt: &consentAt, CustomFields: map[string]string{"segment": "dentist"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE people SET location = 'Berlin, Germany', job_title = 'Practice' WHERE id = 'ig-1'`); err != nil {
		t.Fatal(err)
	}
	in := writeJSON(t, `[
	 {"full_name":"Café Rot","kind":"company","emails":["a@rot.example","b@rot.example"],"address":"Hauptstr. 1, 20095","custom_fields":{"tier":"gold, \"top\""},"consent":"granted","website":"https://rot.example"},
	 {"full_name":"Ann","phones":"+1 555 0100","external_id":"x-9","source":"inbox"}
	]`)
	if _, err := runPeople(t, cfg, "import", "--file", in); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(t.TempDir(), "first.csv")
	if _, err := runPeople(t, cfg, "export", "--file", first); err != nil {
		t.Fatal(err)
	}

	cfg2, _ := newReviewCLITestDB(t)
	out, err := runPeople(t, cfg2, "import", "--file", first)
	if err != nil {
		t.Fatal(err)
	}
	if r := reportOf(t, out); r.Created != 3 || r.Merged != 2 || r.Skipped != 0 { // p1, p2 are in both databases
		t.Fatalf("re-import report = %+v", r)
	}
	second := filepath.Join(t.TempDir(), "second.csv")
	if _, err := runPeople(t, cfg2, "export", "--file", second); err != nil {
		t.Fatal(err)
	}
	h1, r1 := readCSV(t, first)
	h2, r2 := readCSV(t, second)
	if !reflect.DeepEqual(h1, h2) || !reflect.DeepEqual(r1, r2) {
		t.Fatalf("round trip changed the export\nfirst  %q\n%q\nsecond %q\n%q", h1, r1, h2, r2)
	}
	if want := append(append([]string{}, exportColumns...), "custom.segment", "custom.tier"); !reflect.DeepEqual(h1, want) {
		t.Errorf("header = %q", h1)
	}
	joined := fmt.Sprint(r1)
	for _, s := range []string{"a@rot.example;b@rot.example", "2026-03-04T05:06:07Z", "Berlin, Germany", "INSTAGRAM", "weber.ig", "GENERIC", "company"} {
		if !strings.Contains(joined, s) {
			t.Errorf("export lacks %q: %q", s, r1)
		}
	}
}

// Suppressed and consent-withdrawn contacts are left out of an export unless
// --include-suppressed; JSON export and --filter work on the same rows.
func TestPeopleExportLeavesOutSuppressed(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, city) VALUES ('ok', 'default', 'GENERIC', 'ok@x.example', '["ok@x.example"]', 'Bonn')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, suppressed) VALUES ('sup', 'default', 'GENERIC', 'sup@x.example', '["sup@x.example"]', 1)`,
		`INSERT INTO people (id, profile_id, platform, platform_username, emails, consent) VALUES ('wd', 'default', 'GENERIC', 'wd@x.example', '["wd@x.example"]', 'withdrawn')`,
	} {
		if _, err := db.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(args ...string) []string {
		t.Helper()
		out, err := runPeople(t, cfg, append([]string{"export", "--format", "json"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		var people []exportedPerson
		if err := json.Unmarshal([]byte(out), &people); err != nil {
			t.Fatalf("%q: %v", out, err)
		}
		var got []string
		for _, p := range people {
			got = append(got, p.ID)
		}
		sort.Strings(got)
		return got
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"ok", "p1", "p2"}) {
		t.Errorf("default export = %q", got)
	}
	if got := ids("--include-suppressed"); !reflect.DeepEqual(got, []string{"ok", "p1", "p2", "sup", "wd"}) {
		t.Errorf("--include-suppressed export = %q", got)
	}
	if got := ids("--filter", "city=bonn"); !reflect.DeepEqual(got, []string{"ok"}) {
		t.Errorf("--filter city=bonn export = %q", got)
	}
	if _, err := runPeople(t, cfg, "export", "--filter", "nope=1"); exitCode(err) != 3 {
		t.Errorf("bad --filter: err = %v, want exit 3", err)
	}
	csvOut, err := runPeople(t, cfg, "export", "--include-suppressed")
	if err != nil || !strings.Contains(csvOut, "sup@x.example,") || !strings.Contains(csvOut, ",true,GENERIC,sup@x.example") {
		t.Errorf("CSV export = %q, %v", csvOut, err)
	}
}

// An agent's import may mark a person suppressed but may not lift a
// suppression or a withdrawn consent; the user's does not either (it keeps
// them and imports the rest), only people unsuppress and people consent do.
func TestPeopleImportAgentCannotLiftSuppression(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := db.DB.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, emails, suppressed, consent)
		VALUES ('s1', 'default', 'GENERIC', 's@x.example', '["s@x.example"]', 1, 'withdrawn')`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	for _, row := range []string{`{"emails":"s@x.example","suppressed":false}`, `{"emails":"s@x.example","consent":"granted"}`} {
		_, err := runPeople(t, cfg, "import", "--file", writeJSON(t, "["+row+"]"), "--match-on", "email")
		if exitCode(err) != 3 || !strings.Contains(err.Error(), "only the user") {
			t.Errorf("%s: err = %v, want the refusal", row, err)
		}
	}
	if _, err := runPeople(t, cfg, "import", "--file", writeJSON(t, `[{"emails":"s@x.example","consent":"unknown","city":"Ulm"}]`), "--match-on", "email"); err != nil {
		t.Fatalf("an agent's harmless update was refused: %v", err)
	}
	if c := contactOf(t, db, "id = 's1'"); !c.suppressed || c.consent != "withdrawn" || c.city != "Ulm" {
		t.Errorf("after the agent's imports: %+v", c)
	}
	asOperator(t)
	if _, err := runPeople(t, cfg, "import", "--file", writeJSON(t, `[{"emails":"s@x.example","suppressed":false,"consent":"granted"}]`), "--match-on", "email"); err != nil {
		t.Fatal(err)
	}
	if c := contactOf(t, db, "id = 's1'"); !c.suppressed || c.consent != "withdrawn" {
		t.Errorf("after the user's import: %+v", c)
	}
}

// An agent's import records no consent and dates none: granted is refused
// for a new person too, and consent_at only goes with a withdrawal. The
// time the import stamps on a withdrawal given without one is not a date
// the agent chose.
func TestPeopleImportAgentCannotGrantOrDateConsent(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	before := countPeople(t, db)
	t.Setenv("CLAUDECODE", "1")
	for _, row := range []string{
		`{"emails":"new@x.example","consent":"granted"}`,
		`{"emails":"new@x.example","consent_at":"2020-01-01"}`,
		`{"emails":"new@x.example","consent":"unknown","consent_at":"2020-01-01"}`,
	} {
		_, err := runPeople(t, cfg, "import", "--file", writeJSON(t, "["+row+"]"))
		if exitCode(err) != 3 || !strings.Contains(err.Error(), "only the user") {
			t.Errorf("%s: err = %v, want the refusal", row, err)
		}
	}
	if n := countPeople(t, db); n != before {
		t.Fatalf("%d people after refused imports", n)
	}
	rows := `[{"full_name":"W","emails":"w@x.example","consent":"withdrawn","consent_at":"2026-01-02"},
	 {"full_name":"V","emails":"v@x.example","consent":"withdrawn"}]`
	if _, err := runPeople(t, cfg, "import", "--file", writeJSON(t, rows)); err != nil {
		t.Fatalf("an agent's withdrawal was refused: %v", err)
	}
	if c := contactOf(t, db, "full_name = 'W'"); c.consent != "withdrawn" || !strings.HasPrefix(c.consentAt, "2026-01-02") {
		t.Errorf("W = %+v", c)
	}
	if c := contactOf(t, db, "full_name = 'V'"); c.consent != "withdrawn" || c.consentAt == "" {
		t.Errorf("V = %+v", c)
	}
}

// Two thousand rows matched by email against two thousand stored people run
// in one transaction in well under the time a user would wait.
func TestPeopleImportTwoThousandRows(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		e := fmt.Sprintf("old%d@x.example", i)
		if _, err := tx.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, emails) VALUES (?, 'default', 'GENERIC', ?, ?)`,
			fmt.Sprintf("old-%d", i), e, `["`+e+`"]`); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("full_name,emails,city,custom.n\n")
	for i := 0; i < 2000; i++ {
		e := fmt.Sprintf("new%d@x.example", i)
		if i%2 == 0 {
			e = fmt.Sprintf("old%d@x.example", i)
		}
		fmt.Fprintf(&b, "Name %d,%s,City,%d\n", i, e, i)
	}
	f := writeFile(t, "big.csv", b.String())
	start := time.Now()
	out, err := runPeople(t, cfg, "import", "--file", f, "--match-on", "email")
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if r := reportOf(t, out); r.Created != 1000 || r.Merged != 1000 {
		t.Errorf("report = %+v", r)
	}
	t.Logf("2000 rows in %v", took)
	if took > 10*time.Second {
		t.Errorf("2000 rows took %v", took)
	}
}

// A consent_at that holds text which is not a time exports as empty instead
// of failing the export.
func TestPeopleExportToleratesNonTimeConsentAt(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if err := db.UpsertPerson(&storage.Person{ID: "odd", ProfileID: "default", Platform: "GENERIC",
		PlatformUsername: "odd@x.example", FullName: "Odd"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE people SET consent_at = 'not a time' WHERE id = 'odd'`); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "odd.json")
	if _, err := runPeople(t, cfg, "export", "--file", out, "--format", "json"); err != nil {
		t.Fatalf("export: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "odd@x.example") || strings.Contains(string(b), "not a time") {
		t.Fatalf("export = %s %v", b, err)
	}
}
