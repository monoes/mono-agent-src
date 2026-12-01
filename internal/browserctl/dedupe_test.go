package browserctl

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/testdb"
)

// The same held submit shares one pending card; anything that differs, or a
// card already decided, asks again.
func TestIdenticalHeldSubmitsShareOneCard(t *testing.T) {
	db, ctx := testdb.Open(t).DB, context.Background()
	base := func() SubmitRequest {
		return SubmitRequest{Profile: "p1", URL: "https://example.com/new", Via: "guard", TabID: 3, Instance: "i", Digest: "d1",
			Form: FormSummary{Action: "https://example.com/post", Method: "post", Selector: "#f", Fields: []FormField{{Name: "q", Value: "hi"}}}}
	}
	create := func(change func(*SubmitRequest)) string {
		t.Helper()
		req := base()
		change(&req)
		it, err := CreateSubmitItem(ctx, db, req)
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	first := create(func(*SubmitRequest) {})
	for name, same := range map[string]func(*SubmitRequest){
		"again":            func(r *SubmitRequest) { r.Seq = 2 },
		"another query":    func(r *SubmitRequest) { r.URL += "?draft=2" },
		"clicked this way": func(r *SubmitRequest) { r.Via = "click" },
	} {
		if got := create(same); got != first {
			t.Errorf("%s: a second card %s", name, got)
		}
	}
	seen := map[string]bool{first: true}
	for name, differs := range map[string]func(*SubmitRequest){
		"data":        func(r *SubmitRequest) { r.Digest = "d2" },
		"action":      func(r *SubmitRequest) { r.Form.Action += "/now" },
		"form":        func(r *SubmitRequest) { r.Form.Selector = "#g" },
		"control":     func(r *SubmitRequest) { r.Form.Submitter = "#send" },
		"tab":         func(r *SubmitRequest) { r.TabID = 4 },
		"page":        func(r *SubmitRequest) { r.URL = "https://example.com/other" },
		"profile":     func(r *SubmitRequest) { r.Profile = "p2" },
		"upload":      func(r *SubmitRequest) { r.Via = ViaUpload },
		"values held": func(r *SubmitRequest) { r.Form.Fields = []FormField{{Name: "q", Value: "yo"}} },
		"state":       func(r *SubmitRequest) { r.Form.State = "doc:2" },
		"unbound":     func(r *SubmitRequest) { r.Digest = "" },
		"unbound with other fields": func(r *SubmitRequest) {
			r.Digest, r.Form.Fields = "", []FormField{{Name: "q", Value: "bye"}}
		},
	} {
		got := create(differs)
		if seen[got] {
			t.Errorf("%s: shared a card", name)
		}
		seen[got] = true
	}
	if _, err := DecideSubmitItem(ctx, db, "p1", first, true); err != nil {
		t.Fatal(err)
	}
	if got := create(func(*SubmitRequest) {}); got == first {
		t.Error("an approved card was shared with a new attempt")
	}
}
