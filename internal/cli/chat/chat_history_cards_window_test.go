package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/a2ui"
	"github.com/monoes/mono-agent/internal/a2ui/surfaces"
	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// Past the size cap, a read that names the turns the caller has returns only
// newer ones: older cards never come in on a later read, out of order. A card
// that still waits for the person is returned however old it is, past the cap
// and past the turns listed (#1792).
func TestOldCardsComeInOnlyWhenTheyStillWait(t *testing.T) {
	r := newAccessRig(t, true)
	c := r.conv(t, ai.AccessFull)
	recordStarted(t, r, c.ID, "t1")
	// The oldest card waits for the person: an approval with its buttons.
	msgs, err := surfaces.HIL(hilItem())
	if err != nil {
		t.Fatal(err)
	}
	var ps []chatevents.UISurfacePayload
	for _, m := range msgs {
		pm, err := a2ui.ParseMessage(m, a2ui.DefaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, chatevents.UISurfacePayload{SurfaceID: pm.SurfaceID, Provenance: "system", Ref: &chatevents.UIRef{Kind: surfaces.RefHIL, ID: "482", Digest: "d1"}, Message: m})
	}
	evs, err := r.store.RecordUISurfaces("default", c.ID, ps)
	if err != nil {
		t.Fatal(err)
	}
	waiting := evs[0].TurnID
	// Then notices with no button, each 3000 bytes.
	for i := 0; i < 12; i++ {
		note := chatevents.UISurfacePayload{SurfaceID: fmt.Sprintf("hil-n%d", i), Provenance: "system",
			Message: json.RawMessage(fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"hil-n%d","dataModel":{"pad":%q}}}`, i, strings.Repeat("x", 3000)))}
		if _, err := r.store.RecordUISurfaces("default", c.ID, []chatevents.UISurfacePayload{note}); err != nil {
			t.Fatal(err)
		}
	}
	old := maxCardEventBytes
	maxCardEventBytes = 10000
	t.Cleanup(func() { maxCardEventBytes = old })
	read := func(args ...string) []cardTurnRecord {
		t.Helper()
		out, err := r.history(t, nil, append([]string{"turns", c.ID, "--cards", "--events"}, args...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var page chatCardTurnPage
		if err := json.Unmarshal([]byte(out), &page); err != nil {
			t.Fatalf("%v: %.300s", err, out)
		}
		return page.Items
	}
	ids := func(items []cardTurnRecord) []string {
		var out []string
		for _, it := range items {
			out = append(out, it.ID)
		}
		return out
	}
	// Five turns listed: the waiting card is past both the list and the cap.
	first := read("--limit", "5")
	got := ids(first)
	if len(got) < 2 || got[len(got)-1] != waiting {
		t.Fatalf("the first read does not end with the waiting card: %v (waiting %s)", got, waiting)
	}
	if len(got) > 5 {
		t.Fatalf("past the cap: %d turns", len(got))
	}
	// A later read naming what the caller has brings nothing older in.
	if later := read("--limit", "5", "--skip", strings.Join(got, ",")); len(later) != 0 {
		t.Fatalf("a later read brought in older cards: %v", ids(later))
	}
}
