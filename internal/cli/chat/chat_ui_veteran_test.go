package chat

import (
	"encoding/json"
	"testing"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// A worker kept from an earlier turn and re-engaged in the running one owns
// the card it made then: when it changed the card in the running turn, a press
// answers its open question there. A worker of the running turn that only
// shares the id cannot change the card, so its question gets the next turn.
func TestAPressAnswersAReEngagedWorkerThatChangedItsCard(t *testing.T) {
	for _, c := range []struct {
		name, authorTurn, delivered string
	}{
		{"re-engaged", "tb", "answer"},
		{"same id only", "", "next_turn"},
	} {
		r := newSysRig(t)
		r.surface(t, "agent", "w1", "submit_form") // made in turn tb
		openQuestion(t, r, "w1", "q1")              // the running turn, "live"
		p := chatevents.UISurfacePayload{SurfaceID: "s1", Provenance: "agent", AgentID: "w1", AuthorTurn: c.authorTurn,
			Message: json.RawMessage(`{"version":"1.0","updateDataModel":{"surfaceId":"s1","path":"/n","value":1}}`)}
		if _, err := r.store.AppendEvent("default", r.conv.ID, "live", chatevents.EventUISurface, p); err != nil {
			t.Fatal(err)
		}
		res, err := r.uiRig.press(t, uiPress("submit_form"))
		if err != nil || res.Outcome != "accepted" || res.Delivered != c.delivered {
			t.Fatalf("%s: %+v %v", c.name, res, err)
		}
		_, answered, _ := r.store.TakeAnswer("default", "live", "w1", "q1")
		if answered != (c.delivered == "answer") {
			t.Fatalf("%s: answered %v", c.name, answered)
		}
	}
}
