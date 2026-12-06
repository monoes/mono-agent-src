package chat

import (
	"testing"
)

// A press is one card turn with the card change it made: an approved send
// adds one more, its in-progress note, which has to show while the send runs.
// So a send press writes two card turns, not three, and a reject one.
func TestAPressWritesItsCardChangeInItsOwnTurn(t *testing.T) {
	for _, c := range []struct {
		verb, button, output string
		turns                int
		note                 string
	}{
		{"approve", "btn-approve", `{"id":"7c1e","state":"sent"}`, 2, "Approved by you"},
		{"reject", "btn-reject", `{"id":"7c1e","state":"rejected"}`, 1, "Rejected by you"},
	} {
		r := newSysRig(t)
		sendCard(t, r)
		r.cli.outputs["hil list"] = sendListed
		r.cli.outputs["hil "+c.verb] = c.output
		count := func() int {
			turns, _, err := r.store.ListCardTurns(r.conv.ID, "default", "", 200)
			if err != nil {
				t.Fatal(err)
			}
			return len(turns)
		}
		before := count()
		ctx := map[string]any{"id": "7c1e"}
		if c.verb == "approve" {
			ctx["text"] = "Hi Ada"
		}
		res, err := r.press(t, "hil."+c.verb, "send-7c1e", c.button, ctx)
		if err != nil || res.Outcome != "accepted" {
			t.Fatalf("%s: %+v %v", c.verb, res, err)
		}
		if got := count() - before; got != c.turns {
			t.Errorf("%s wrote %d card turns, want %d", c.verb, got, c.turns)
		}
		if got := r.surfaceNow(t, "send-7c1e").Components["note"]["text"]; got != c.note {
			t.Errorf("%s: card %v", c.verb, got)
		}
	}
}
