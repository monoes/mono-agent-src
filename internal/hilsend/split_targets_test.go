package hilsend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// A browser node's "targets" are split like its selectedListItems: one card
// per target, naming it, and approving a card runs the node for that target
// alone (#1930).
func TestBrowserTargetsBecomeOneCardPerTarget(t *testing.T) {
	ada, bob := "https://www.instagram.com/ada/", "https://www.instagram.com/bob/"
	cases := []struct {
		name    string
		targets interface{}
		want    []string // card recipients, in order
		// sent[i] is what card i's replay targets, and secret[i] the
		// values no other card's replay may hold.
		sent []interface{}
	}{
		{"strings", []interface{}{ada, bob, "cyd"}, []string{"ada", "bob", "cyd"}, []interface{}{ada, bob, "cyd"}},
		{"records", []interface{}{
			map[string]interface{}{"personId": "p-ada", "name": "Ada L", "profileUrl": ada},
			map[string]interface{}{"username": "bob"},
			map[string]interface{}{"url": "https://www.instagram.com/cyd/"},
		}, []string{"Ada L", "bob", "cyd"}, nil},
		{"a list of strings", []string{ada, bob, "cyd"}, []string{"ada", "bob", "cyd"}, []interface{}{ada, bob, "cyd"}},
		{"a comma and newline separated string", ada + ", " + bob + "\ncyd", []string{"ada", "bob", "cyd"}, []interface{}{ada, bob, "cyd"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			asAgent(t)
			db := testDB(t)
			cfg := map[string]interface{}{"messageText": "Hi", "targets": c.targets}
			out, handled, err := Guard(ctxFor(db), "instagram.send_dms", workflow.NodeInput{}, cfg)
			if err != nil || !handled || len(out[0].Items) != len(c.want) {
				t.Fatalf("handled=%v err=%v out=%+v", handled, err, out)
			}
			st := Store{db, "p1"}
			for i, item := range out[0].Items {
				if item.JSON["recipient"] != c.want[i] {
					t.Errorf("card %d names %v, want %s", i, item.JSON["recipient"], c.want[i])
				}
			}
			for i, item := range out[0].Items {
				f := &fakeRunner{}
				if _, err := Resolve(context.Background(), st, item.JSON["hil_id"].(string), true, Edit{}, false, f.run); err != nil {
					t.Fatal(err)
				}
				if len(f.calls) != 1 {
					t.Fatalf("card %d: %d runs", i, len(f.calls))
				}
				got := f.calls[0].Config
				l, ok := got["targets"].([]interface{})
				if !ok || len(l) != 1 {
					t.Fatalf("card %d replays targets %#v", i, got["targets"])
				}
				if c.sent != nil && l[0] != c.sent[i] {
					t.Errorf("card %d replays %v, want %v", i, l[0], c.sent[i])
				}
				if _, ok := got["selectedListItems"]; ok {
					t.Errorf("card %d replays a selectedListItems too: %v", i, got["selectedListItems"])
				}
				raw, _ := json.Marshal(got)
				for j, other := range c.want {
					if j != i && strings.Contains(string(raw), other) {
						t.Errorf("card %d's replay reaches %s too: %s", i, other, raw)
					}
				}
			}
		})
	}
}

// A string that holds JSON or an unresolved template names no targets: it is
// not cut at its commas into cards for "[\"ada\"" and "\"bob\"]".
func TestBrowserTargetsStringOfJSONIsNoList(t *testing.T) {
	for _, s := range []string{`["ada", "bob"]`, `{{ json $json.users }}`} {
		if key, refs := browserTargets(map[string]interface{}{"targets": s}); key != "targets" || refs != nil {
			t.Errorf("%q: %s %v", s, key, refs)
		}
	}
}

// With both lists, BrowserNode acts on "targets": the cards are its, and a
// card replays its own target only.
func TestBrowserTargetsWinOverSelectedListItems(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	cfg := map[string]interface{}{"messageText": "Hi",
		"targets":           []interface{}{"https://www.instagram.com/ada/"},
		"selectedListItems": []interface{}{"https://www.instagram.com/zed/", "https://www.instagram.com/yan/"}}
	out, handled, err := Guard(ctxFor(db), "instagram.send_dms", workflow.NodeInput{}, cfg)
	if err != nil || !handled || len(out[0].Items) != 1 || out[0].Items[0].JSON["recipient"] != "ada" {
		t.Fatalf("handled=%v err=%v out=%+v", handled, err, out)
	}
	f := &fakeRunner{}
	if _, err := Resolve(context.Background(), Store{db, "p1"}, out[0].Items[0].JSON["hil_id"].(string), true, Edit{}, false, f.run); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(f.calls[0].Config)
	if strings.Contains(string(raw), "zed") || strings.Contains(string(raw), "yan") {
		t.Fatalf("replay = %s", raw)
	}
}

// An empty "targets" still decides: the input items the cards are made of
// are replayed under it, or the empty list would win and send nothing the
// card names.
func TestBrowserInputItemsReplayUnderTargets(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	cfg := map[string]interface{}{"messageText": "Hi", "targets": []interface{}{}}
	in := workflow.NodeInput{Items: []workflow.Item{workflow.NewItem(map[string]interface{}{"username": "ada"})}}
	out, handled, err := Guard(ctxFor(db), "instagram.send_dms", in, cfg)
	if err != nil || !handled || len(out[0].Items) != 1 || out[0].Items[0].JSON["recipient"] != "ada" {
		t.Fatalf("handled=%v err=%v out=%+v", handled, err, out)
	}
	f := &fakeRunner{}
	if _, err := Resolve(context.Background(), Store{db, "p1"}, out[0].Items[0].JSON["hil_id"].(string), true, Edit{}, false, f.run); err != nil {
		t.Fatal(err)
	}
	l, _ := f.calls[0].Config["targets"].([]interface{})
	if len(l) != 1 || l[0].(map[string]interface{})["username"] != "ada" {
		t.Fatalf("replay targets = %#v", f.calls[0].Config["targets"])
	}
}

// selectedListItems alone splits as before: its card's config holds that
// key only.
func TestSelectedListItemsCardsAreUnchanged(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	cfg := map[string]interface{}{"messageText": "Hi", "selectedListItems": []interface{}{"https://www.instagram.com/ada/", "https://www.instagram.com/bob/"}}
	out, _, err := Guard(ctxFor(db), "instagram.send_dms", workflow.NodeInput{}, cfg)
	if err != nil || len(out[0].Items) != 2 {
		t.Fatalf("err=%v out=%+v", err, out)
	}
	f := &fakeRunner{}
	if _, err := Resolve(context.Background(), Store{db, "p1"}, out[0].Items[1].JSON["hil_id"].(string), true, Edit{}, false, f.run); err != nil {
		t.Fatal(err)
	}
	got := f.calls[0].Config
	if _, ok := got["targets"]; ok {
		t.Fatalf("a targets key appeared: %v", got)
	}
	if l, _ := got["selectedListItems"].([]interface{}); len(l) != 1 || l[0] != "https://www.instagram.com/bob/" {
		t.Fatalf("replay = %v", got)
	}
}

// A target listed twice keeps one card.
func TestARepeatedBrowserTargetKeepsOneCard(t *testing.T) {
	asAgent(t)
	db := commsDB(t)
	ada := "https://www.instagram.com/ada/"
	out, _, err := Guard(ctxFor(db), "instagram.send_dms", workflow.NodeInput{}, map[string]interface{}{"messageText": "Hi",
		"targets": []interface{}{ada, "https://www.instagram.com/bob/", ada}})
	if err != nil || len(out[0].Items) != 3 {
		t.Fatalf("%v %+v", err, out)
	}
	if id := func(i int) interface{} { return out[0].Items[i].JSON["hil_id"] }; id(0) != id(2) || id(0) == id(1) {
		t.Fatalf("ids = %v %v %v", id(0), id(1), id(2))
	}
	if got := pendingCards(t, Store{db, "p1"}); len(got) != 2 {
		t.Fatalf("%d cards, want one per recipient", len(got))
	}
}

// A suppressed target in "targets" gets no card, and the others' cards
// replay their own target only.
func TestASuppressedBrowserTargetGetsNoCard(t *testing.T) {
	asAgent(t)
	db, ctx := suppressDB(t)
	out, handled, err := Guard(ctx, "linkedin.send_dms", workflow.NodeInput{}, map[string]interface{}{
		"targets": []interface{}{"https://www.linkedin.com/in/stop-me/", "https://www.linkedin.com/in/una/"}, "message": "hi"})
	if !handled || err != nil || len(out) != 1 || len(out[0].Items) != 2 {
		t.Fatalf("Guard = %v %v %v", out, handled, err)
	}
	skip, card := out[0].Items[0].JSON, out[0].Items[1].JSON
	if skip["skipped"] != true || !strings.Contains(skip["message"].(string), "Sam Stop is marked do-not-contact") || card["pending"] != true || card["recipient"] != "una" {
		t.Fatalf("items = %v / %v", skip, card)
	}
	var cards int
	if err := db.QueryRow(`SELECT COUNT(*) FROM hil_pending`).Scan(&cards); err != nil || cards != 1 {
		t.Fatalf("cards = %d (%v), want una's only", cards, err)
	}
	f := &fakeRunner{}
	if _, err := Resolve(context.Background(), Store{db, "default"}, card["hil_id"].(string), true, Edit{}, false, f.run); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(f.calls[0].Config)
	if strings.Contains(string(raw), "stop-me") {
		t.Fatalf("una's card replays to stop-me too: %s", raw)
	}
}
