package chat

import (
	"fmt"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/a2ui/surfaces"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// A card follows the process that performs its send, not the clock: a send
// whose process still marks it alive stays "sending" however old its note is,
// and one whose process went quiet (a restarted bridge service, a killed CLI)
// says the outcome is unknown at the next sync, long before an hour.
func TestASendingCardFollowsTheProcessThatSends(t *testing.T) {
	r := newSysRig(t)
	startChat(t, r)
	msgs, err := surfaces.ResolvedNotice("send-7c1e", sendingNote, "info")
	r.show(t, chatevents.UIRef{Kind: surfaces.RefSend, ID: "7c1e", Digest: "d1", State: refSending}, msgs, err)
	r.cli.outputs["hil list"] = `[]`
	note := func() string { return fmt.Sprint(r.surfaceNow(t, "send-7c1e").Components["note"]["text"]) }
	shown := func(alive time.Time) {
		r.cli.outputs["hil show"] = `{"id":"7c1e","state":"approved","aliveAt":"` + alive.UTC().Format(time.RFC3339) + `"}`
	}

	old := sendingUnknownAfter
	sendingUnknownAfter = 0 // the note is "older than an hour"
	t.Cleanup(func() { sendingUnknownAfter = old })
	shown(time.Now())
	if res := syncHIL(t, r); len(res.Resolved) != 0 || note() != sendingNote {
		t.Fatalf("a long send that is still alive: %+v %q", res, note())
	}

	sendingUnknownAfter = old // a young note
	shown(time.Now().Add(-sendingQuietAfter - time.Second))
	if res := syncHIL(t, r); fmt.Sprint(res.Resolved) != "[send-7c1e]" || note() != unknownOutcomeNote || hasButton(r.surfaceNow(t, "send-7c1e")) {
		t.Fatalf("a send nobody performs any more: %+v %q", res, note())
	}
	if r.cli.called("hil", "approve") != 0 {
		t.Fatal("something was sent")
	}
}
