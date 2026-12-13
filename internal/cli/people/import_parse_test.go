package people

import (
	"reflect"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplecontact"
)

func TestImportFormat(t *testing.T) {
	for _, c := range []struct{ flag, path, want string }{
		{"", "a.csv", "csv"}, {"", "a.CSV", "csv"}, {"", "a.json", "json"}, {"", "a", "json"},
		{"csv", "a.json", "csv"}, {"JSON", "a.csv", "json"},
	} {
		if got, err := importFormat(c.flag, c.path); err != nil || got != c.want {
			t.Errorf("importFormat(%q, %q) = %q, %v; want %q", c.flag, c.path, got, err, c.want)
		}
	}
	if _, err := importFormat("xml", "a"); err == nil {
		t.Error("--format xml accepted")
	}
}

// An empty CSV cell is left out of the row; custom.<key> columns go into
// custom_fields; the header is matched without case.
func TestParseCSVRows(t *testing.T) {
	rows, err := parseCSVRows([]byte("\xef\xbb\xbfFull_Name,emails,Custom.Tier,custom.seats\nAcme,a@x.com;b@x.com,gold,\n,,,3\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]interface{}{
		{"full_name": "Acme", "emails": "a@x.com;b@x.com", "custom_fields": map[string]interface{}{"Tier": "gold"}},
		{"custom_fields": map[string]interface{}{"seats": "3"}},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %#v\nwant %#v", rows, want)
	}
}

func TestStringListAndMerge(t *testing.T) {
	got, err := stringList([]interface{}{"a@x.com", "b@x.com | c@x.com"}, "emails", 1)
	if err != nil || !reflect.DeepEqual(got, []string{"a@x.com", "b@x.com", "c@x.com"}) {
		t.Errorf("stringList = %q, %v", got, err)
	}
	if _, err := stringList([]interface{}{1.0}, "emails", 2); err == nil {
		t.Error("a number in emails accepted")
	}
	same := func(s string) string { return s }
	if m := mergeList([]string{"a", "b"}, []string{"b", "c", "a", "d"}, same); !reflect.DeepEqual(m, []string{"a", "b", "c", "d"}) {
		t.Errorf("mergeList = %q", m)
	}
	phones := mergeList([]string{"+49 30 1234567"}, []string{"+49301234567", "030 99999"}, peoplecontact.NormalizePhone)
	if !reflect.DeepEqual(phones, []string{"+49 30 1234567", "030 99999"}) {
		t.Errorf("phones merged = %q", phones)
	}
}

func TestBoolField(t *testing.T) {
	for v, want := range map[interface{}]bool{true: true, false: false, 1.0: true, 0.0: false, "yes": true, "No": false, "1": true, "false": false} {
		got, ok, err := boolField(map[string]interface{}{"k": v}, "k", 1)
		if err != nil || !ok || got != want {
			t.Errorf("boolField(%v) = %v, %v, %v; want %v", v, got, ok, err, want)
		}
	}
	if _, _, err := boolField(map[string]interface{}{"k": "maybe"}, "k", 4); err == nil {
		t.Error("maybe accepted as a boolean")
	}
	if _, ok, _ := boolField(map[string]interface{}{}, "k", 1); ok {
		t.Error("a missing key reported as named")
	}
}
