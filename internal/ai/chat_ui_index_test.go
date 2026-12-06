package ai

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// A chat's cards are read from its card events alone (the 10 s card sync, the
// chat view's card read): the read goes through the partial index of those
// events, in journal order, with no sort and no pass over the conversation's
// other events (#1792).
func TestCardEventsAreReadThroughTheirOwnIndex(t *testing.T) {
	s, db := newChatEventStore(t)
	rows, err := db.Query("EXPLAIN QUERY PLAN "+UIEventsQuery, "p1", "c1")
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	rows.Close()
	got := strings.Join(plan, " | ")
	if !strings.Contains(got, "idx_ai_chat_events_ui") || strings.Contains(got, "TEMP B-TREE") || strings.Contains(got, "SCAN") {
		t.Fatalf("plan: %s", got)
	}

	// The index holds the card events, in the order they were written.
	c, err := s.CreateConversation("p1", "agent", "general", "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateTurn(c.ID, "p1", "t1", "i", "go"); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []struct {
		typ chatevents.EventType
		p   any
	}{
		{chatevents.EventUISurface, chatevents.UISurfacePayload{SurfaceID: "a", Provenance: "agent", Message: []byte(`{}`)}},
		{chatevents.EventAssistantDelta, chatevents.AssistantDeltaPayload{PartID: "p1", Text: "hi"}},
		{chatevents.EventUISurface, chatevents.UISurfacePayload{SurfaceID: "b", Provenance: "agent", Message: []byte(`{}`)}},
	} {
		if _, err := s.AppendEvent("p1", c.ID, "t1", ev.typ, ev.p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RecordUIAction("p1", c.ID, chatevents.UIActionPayload{SurfaceID: "a"}); err != nil {
		t.Fatal(err)
	}
	evs, err := s.UIEvents("p1", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, ev := range evs {
		types = append(types, string(ev.Type))
	}
	if strings.Join(types, ",") != "ui.surface,ui.surface,ui.action" {
		t.Fatalf("events %v", types)
	}
}
