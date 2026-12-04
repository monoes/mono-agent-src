package doomsday

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// The host serves every profile but its gate governs p1's runs only: even while p1's run is stopping (every p1 dispatch refused),
// a turn of p2 starts, spawns and mints plainly, and the launcher hooks leave it alone. Revert proof: with the old "wired for
// profile" refusal, Place and Adopt fail for p2; without Governs in coderhost, p2's turn start is refused by p1's barrier.
func TestAnotherProfilesTurnIsNeverBlockedByTheHostsRun(t *testing.T) {
	r := newHostRig(t)
	r.start(t)
	if _, err := r.w.RunDir.WriteMarker(1, "", "test"); err != nil {
		t.Fatal(err)
	}
	assertNothingDispatches(t, r) // p1 is stopping

	starts := r.l.starts
	if _, err := r.h.L.Start("p2", "conv2", "t2", "hi", nil, ""); err != nil || r.l.starts != starts+1 {
		t.Fatalf("p2's turn did not start while p1's run stops: %v", err)
	}
	if _, err := r.host.Spawn(coderhost.Caller{ProfileID: "p2", ConversationID: "nobody"}, coderhost.SpawnRequest{}); refused(err) {
		t.Fatalf("p2's spawn was refused by p1's barrier: %v", err)
	}
	if _, err := r.host.IssueSessionToken("p2", "conv2", "t2"); refused(err) {
		t.Fatalf("p2's token mint was refused by p1's barrier: %v", err)
	}

	g := r.gate
	cmd := exec.Command("true")
	if rel, err := g.PlaceRelease(cmd, "p2", "conv2"); err != nil || rel == nil || cmd.SysProcAttr != nil {
		t.Fatalf("Place for p2: err=%v release=%v attr=%+v", err, rel != nil, cmd.SysProcAttr)
	}
	if need, err := g.PlaceRequired("p2", "conv2"); need || err != nil {
		t.Fatalf("PlaceRequired for p2: need=%v err=%v", need, err)
	}
	if held, err := g.Adopt("p2", "conv2", 1, "s"); held || err != nil {
		t.Fatalf("Adopt for p2: held=%v err=%v", held, err)
	}
	if id, gen := g.RunStamp("p2", "conv2"); id != "" || gen != 0 {
		t.Fatalf("p2's turn was stamped with p1's run: %q/%d", id, gen)
	}
	if err := g.BeforeRelease(context.Background(), "p2", "conv2", "t2", false); err != nil {
		t.Fatalf("p2's unbound turn was refused by p1's run: %v", err)
	}
}

type openRunsStub struct {
	hostStore
	runs []store.Run
}

func (s *openRunsStub) OpenRuns(context.Context, string) ([]store.Run, error) { return s.runs, nil }

// Another profile's open runs are named in a warning, once per set of runs: no runs, no warning; the same runs, no repeat.
func TestTheWarningNamesAnotherProfilesOpenRunsOnce(t *testing.T) {
	st := &openRunsStub{}
	g := &HostGate{Store: st, Profile: "p1"}
	if note := g.foreignRunsNote("p2"); note != "" {
		t.Fatalf("a warning with no run open: %q", note)
	}
	st.runs = []store.Run{{Profile: "p2", Generation: 3, CharterID: "dd-a", State: store.StateRunning}, {Profile: "p2", Generation: 4, CharterID: "dd-b", State: store.StateRunning}}
	note := g.foreignRunsNote("p2")
	for _, want := range []string{"p2", "generation 3 (dd-a", "generation 4 (dd-b", "--profile p2 doomsday stop"} {
		if !strings.Contains(note, want) {
			t.Fatalf("the warning %q does not name %q", note, want)
		}
	}
	if again := g.foreignRunsNote("p2"); again != "" {
		t.Fatalf("the same runs were warned about twice: %q", again)
	}
	if g.Governs("p2") || !g.Governs("p1") || !g.Governs("") {
		t.Fatal("Governs: p1 and an unnamed profile are governed, p2 is not")
	}
}
