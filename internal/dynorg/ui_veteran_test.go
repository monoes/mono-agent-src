package dynorg

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// A worker kept from turn t1 and re-engaged in t2 is the same author: it can
// change and delete the card it made in t1, live and on replay, because the
// host journals the turn it first ran in (authorTurn). A worker of t2 that
// only shares the id cannot (TestAReusedWorkerIDDoesNotOwnAnEarlierTurnsCard).
func TestAReEngagedWorkerUpdatesItsOwnEarlierCard(t *testing.T) {
	in := func(turn string, p chatevents.UISurfacePayload) chatevents.Event {
		evs := asEvents([]chatevents.UISurfacePayload{p})
		evs[0].TurnID = turn
		return evs[0]
	}
	seed := []chatevents.Event{in("t1", chatevents.UISurfacePayload{SurfaceID: "s1", Provenance: "agent", AgentID: "w1", AuthorTurn: "t1", Message: []byte(forged("s1"))})}
	c, em := uiConductor(t, seed)
	c.cfg.TurnID = "t2"
	vet := &worker{id: "w1", veteran: true, since: "t1"}
	if _, err := c.uiRender(context.Background(), vet, uiArgs(uiData)); err != nil {
		t.Fatalf("the re-engaged worker could not update its card: %v", err)
	}
	evs := uiEvents(em)
	if len(evs) != 1 || evs[0].AuthorTurn != "t1" || evs[0].AgentID != "w1" {
		t.Fatalf("journaled %+v", evs)
	}
	// On replay the update, journaled in t2, applies to the t1 card.
	r := RebuildRegistry(append(append([]chatevents.Event{}, seed...), in("t2", evs[0])))
	if s := r.Registry.Surface("s1"); s == nil || r.Revisions["s1"] == "" || r.Revisions["s1"][:3] != "t2:" {
		t.Fatalf("replay: %+v %q", s, r.Revisions["s1"])
	}
	// A card the veteran makes now is its own from t1 on, in a later turn too.
	c3, _ := uiConductor(t, append(append([]chatevents.Event{}, seed...), in("t2", evs[0])))
	c3.cfg.TurnID = "t3"
	del := `{"version":"1.0","deleteSurface":{"surfaceId":"s1"}}`
	if _, err := c3.uiRender(context.Background(), &worker{id: "w1", veteran: true, since: "t1"}, uiArgs(del)); err != nil {
		t.Fatalf("a third turn's re-engaged worker: %v", err)
	}
	// What is kept of the worker says the turn it first ran in.
	var kept []Veteran
	c.cfg.Remember = func(v Veteran) { kept = append(kept, v) }
	vet.session = "sess"
	c.remember(vet)
	fresh := &worker{id: "w2", session: "s2"}
	c.remember(fresh)
	if len(kept) != 2 || kept[0].SinceTurn != "t1" || kept[1].SinceTurn != "t2" {
		t.Fatalf("kept %+v", kept)
	}
}
