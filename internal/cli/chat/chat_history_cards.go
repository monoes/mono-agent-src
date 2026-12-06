package chat

import (
	"encoding/json"
	"slices"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/dynorg"
)

// maxCardEventBytes bounds the event payloads one `chat history turns --cards
// --events` returns: the newest card turns first, older ones left out.
var maxCardEventBytes = 4 << 20

// cardTurnRecord is one card turn with its surface and press events.
type cardTurnRecord struct {
	ai.TurnRecord
	Events []chatevents.Record `json:"events"`
}

type chatCardTurnPage struct {
	Items      []cardTurnRecord `json:"items"`
	NextCursor string           `json:"next_cursor"`
}

// cardTurnsWithEvents joins the card turns (newest first), those in skip left
// out, with their events, read in one query.
//
// The size cap counts the turns the caller already has too: the window is the
// newest card turns up to the cap, whoever has them, so a later read returns
// only turns newer than the caller's and never brings older ones in out of
// order. A card that still waits for the person is always given whole: every
// card turn holding an event of it is returned however old, past the cap and
// past the turns listed.
func cardTurnsWithEvents(store *ai.AIStore, profileID, conversationID string, turns []ai.Turn, skip []string) (chatCardTurnPage, error) {
	page := chatCardTurnPage{Items: []cardTurnRecord{}}
	have := map[string]bool{}
	for _, id := range skip {
		have[id] = true
	}
	all, err := store.UIEvents(profileID, conversationID)
	if err != nil {
		return page, err
	}
	byTurn := map[string][]chatevents.Record{}
	written := map[string]int{} // by the order the events were journaled in
	for i, ev := range all {
		byTurn[ev.TurnID] = append(byTurn[ev.TurnID], ev.Record())
		written[ev.TurnID] = i
	}
	waiting := waitingCardTurns(all)
	turns = slices.Clone(turns)
	listed := map[string]bool{}
	for _, t := range turns {
		listed[t.ID] = true
	}
	for id := range waiting {
		if listed[id] {
			continue
		}
		if t, err := store.GetTurn(id, profileID); err == nil && t.ConversationID == conversationID && t.IsCard() {
			turns = append(turns, t)
		}
	}
	// Turn times are whole seconds: the journal says which of one second came last.
	slices.SortStableFunc(turns, func(a, b ai.Turn) int { return written[b.ID] - written[a.ID] })
	size, counted, over := 0, 0, false
	for _, t := range turns {
		for _, r := range byTurn[t.ID] {
			size += len(r.Payload)
		}
		over = over || (size > maxCardEventBytes && counted > 0)
		counted++
		if have[t.ID] || (over && !waiting[t.ID]) {
			continue
		}
		page.Items = append(page.Items, cardTurnRecord{TurnRecord: t.Record(), Events: append([]chatevents.Record{}, byTurn[t.ID]...)})
	}
	return page, nil
}

// waitingCardTurns are the card turns holding an event of a card that still
// has a button: one that waits for the person.
func waitingCardTurns(all []chatevents.Event) map[string]bool {
	replay := dynorg.RebuildRegistry(all)
	out := map[string]bool{}
	for _, ev := range all {
		if ev.Type != chatevents.EventUISurface || out[ev.TurnID] || !(ai.Turn{ID: ev.TurnID}).IsCard() {
			continue
		}
		var p chatevents.UISurfacePayload
		if json.Unmarshal(ev.Payload, &p) == nil && hasButton(replay.Registry.Surface(p.SurfaceID)) {
			out[ev.TurnID] = true
		}
	}
	return out
}
