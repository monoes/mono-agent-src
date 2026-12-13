package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// POST /people is the person_upsert of an agent: only with mutations on and a
// write token; it takes the contact fields, merges by match_on, and refuses to
// lift a do-not-contact mark or record consent.
func TestPersonUpsertRoute(t *testing.T) {
	if f := newDataFx(t, false); true {
		if rw := doReq(t, f.s, "POST", "/profiles/default/people", f.write, []byte(`{"emails":"a@b.example"}`)); rw.Code != http.StatusNotFound && rw.Code != http.StatusMethodNotAllowed {
			t.Fatalf("mutations off: %d", rw.Code)
		}
	}
	f := newDataFx(t, true)
	post := func(tok, b string) (int, map[string]any) {
		t.Helper()
		rw := doReq(t, f.s, "POST", "/profiles/default/people", tok, []byte(b))
		return rw.Code, body(rw)
	}
	if code, _ := post(f.read, `{"emails":"a@b.example"}`); code != http.StatusForbidden {
		t.Fatalf("read token: %d", code)
	}
	code, out := post(f.write, `{"emails":["Info@Acme.example"],"phones":"+49 30 1234","company":"Acme","custom_fields":{"tier":"gold"},"external_id":"dir-1","consent":"withdrawn"}`)
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	id, _ := out["person_id"].(string)
	code, out = post(f.write, `{"match_on":"email","emails":"info@acme.example","city":"Berlin","custom_fields":{"seats":"3"}}`)
	if code != 200 || out["person_id"] != id {
		t.Fatalf("match_on: %d %v, want %s", code, out, id)
	}
	rw := doReq(t, f.s, "GET", "/profiles/default/people/"+id, f.read, nil)
	got := body(rw)
	if got["city_untrusted"] != "Berlin" || got["company_untrusted"] != "Acme" || got["consent_untrusted"] != "withdrawn" || got["external_id_untrusted"] != "dir-1" {
		t.Fatalf("read back: %v", got)
	}
	if cf, _ := got["custom_fields_untrusted"].(map[string]any); cf["tier"] != "gold" || cf["seats"] != "3" {
		t.Fatalf("custom_fields: %v", got["custom_fields_untrusted"])
	}
	for _, b := range []string{
		`{"match_on":"email","emails":"info@acme.example","consent":"unknown"}`,
		`{"emails":"new@x.example","consent":"granted"}`,
		`{"platform":"linkedin","platform_username":"alice","category":"approved","introduction":"Hi"}`,
	} {
		if code, out := post(f.write, b); code != http.StatusForbidden {
			t.Errorf("%s: %d %v, want 403", b, code, out)
		}
	}
	if code, _ := post(f.write, `{"emails":"s@x.example","suppressed":true}`); code != 200 {
		t.Fatal("marking suppressed is an agent's to do")
	}
	if code, out := post(f.write, `{"emails":"s@x.example","suppressed":false}`); code != http.StatusForbidden {
		t.Errorf("unsuppress: %d %v", code, out)
	}
	for _, b := range []string{`{"nope":1}`, `{"emails":"a@b.example","kind":"robot"}`, `{}`, `[1]`,
		`{"city":"a‮b","emails":"a@b.example"}`, `{"match_on":"email"}`, `{"emails":"a@b.example","city":"` + strings.Repeat("x", 5000) + `"}`} {
		if code, out := post(f.write, b); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v, want 400", b, code, out)
		}
	}
}
