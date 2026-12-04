package doomsday

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// openForeignRun opens a running run of profile with a store keyed apart from the gate's ("k"), as another profile's runs are:
// its rows do not verify under the gate's key, so only a keyless count sees them. It returns that store.
func openForeignRun(t *testing.T, r *hostRig, profile string) *store.SQLStore {
	t.Helper()
	c, err := LoadCharter(strings.NewReader(goodCharter))
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(r.db.DB, store.NewHMACKeyer([]byte("k-"+profile)))
	sc := toStore(c, profile, 1)
	if _, err := st.Enter(context.Background(), sc, sc.Hash(), "op"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.gate.Store.OpenRuns(context.Background(), profile); err == nil {
		t.Fatalf("setup: %s's run verified under the gate's key", profile)
	}
	return st
}

// assertForeignRefused: every dispatch and launcher hook of profile is refused with coderhost.ErrDispatchRefused, nothing is
// started, placed or stamped, and the refusal names the command that stops that profile's run.
func assertForeignRefused(t *testing.T, r *hostRig, profile, wantInMsg string) {
	t.Helper()
	ctx := context.Background()
	starts := r.l.starts
	if _, err := r.h.L.Start(profile, "conv2", "t2", "hi", nil, ""); !refused(err) || r.l.starts != starts {
		t.Fatalf("%s's turn start: %v (starts %d -> %d)", profile, err, starts, r.l.starts)
	} else if !strings.Contains(err.Error(), wantInMsg) {
		t.Fatalf("the refusal %q does not name %q", err, wantInMsg)
	}
	if _, err := r.host.Spawn(coderhost.Caller{ProfileID: profile, ConversationID: "nobody"}, coderhost.SpawnRequest{}); !refused(err) {
		t.Fatalf("%s's spawn: %v", profile, err)
	}
	if _, err := r.host.IssueSessionToken(profile, "conv2", "t2"); !refused(err) {
		t.Fatalf("%s's token mint: %v", profile, err)
	}
	g := r.gate
	cmd := exec.Command("true")
	if rel, err := g.PlaceRelease(cmd, profile, "conv2"); !refused(err) || rel != nil || cmd.SysProcAttr != nil {
		t.Fatalf("Place for %s: err=%v release=%v attr=%+v", profile, err, rel != nil, cmd.SysProcAttr)
	}
	if need, err := g.PlaceRequired(profile, "conv2"); need || !refused(err) {
		t.Fatalf("PlaceRequired for %s: need=%v err=%v", profile, need, err)
	}
	if held, err := g.Adopt(profile, "conv2", 1, "s"); held || !refused(err) {
		t.Fatalf("Adopt for %s: held=%v err=%v", profile, held, err)
	}
	if err := g.BeforeRelease(ctx, profile, "conv2", "t2", false); !refused(err) {
		t.Fatalf("BeforeRelease for %s: %v", profile, err)
	}
	if id, gen := g.RunStamp(profile, "conv2"); id != "" || gen != 0 {
		t.Fatalf("%s's turn was stamped: %q/%d", profile, id, gen)
	}
}

// A profile the host does not govern but that has an open-ended run of its own is refused everywhere: this host holds none of
// its containment (its unit, stamp, tickets and stop marker). Its run rows verify under its own key only, so the gate counts
// them without the key. Revert proof: with the foreign path always passing (the earlier hotfix), every check here is red.
func TestAnotherProfileWithAnOpenRunIsRefusedEverywhere(t *testing.T) {
	r := newHostRig(t)
	openForeignRun(t, r, "p2")
	assertForeignRefused(t, r, "p2", "monoagentcli --profile p2 doomsday stop")

	r.gate.DBFlag = `--db-path "/x/dd.db" `
	if _, err := r.gate.Governs("p2"); err == nil || !strings.Contains(err.Error(), `monoagentcli --db-path "/x/dd.db" --profile p2 doomsday stop`) ||
		!strings.Contains(err.Error(), `monoagentcli --db-path "/x/dd.db" coder host stop`) {
		t.Fatalf("a non-default database is not named: %v", err)
	}

	// p1, the host's own profile, is unchanged: with no run of its own it dispatches plainly.
	if err := r.startTurn(); err != nil {
		t.Fatalf("p1's turn was refused by p2's run: %v", err)
	}
}

// The host serves every profile but its gate governs p1's runs only: even while p1's run is stopping (every p1 dispatch refused),
// a turn of p2, which has no open run (none at all, then only a quiescent one), starts, spawns and mints plainly, and the launcher
// hooks leave it alone. Revert proof: with the old "wired for profile" refusal, Place and Adopt fail for p2; without Governs in
// coderhost, p2's turn start is refused by p1's barrier.
func TestAnotherProfilesTurnIsNeverBlockedByTheHostsRun(t *testing.T) {
	r := newHostRig(t)
	r.start(t)
	if _, err := r.w.RunDir.WriteMarker(1, "", "test"); err != nil {
		t.Fatal(err)
	}
	assertNothingDispatches(t, r) // p1 is stopping

	check := func(when string) {
		t.Helper()
		starts := r.l.starts
		if _, err := r.h.L.Start("p2", "conv2", "t2", "hi", nil, ""); err != nil || r.l.starts != starts+1 {
			t.Fatalf("%s: p2's turn did not start while p1's run stops: %v", when, err)
		}
		if _, err := r.host.Spawn(coderhost.Caller{ProfileID: "p2", ConversationID: "nobody"}, coderhost.SpawnRequest{}); refused(err) {
			t.Fatalf("%s: p2's spawn was refused by p1's barrier: %v", when, err)
		}
		if _, err := r.host.IssueSessionToken("p2", "conv2", "t2"); refused(err) {
			t.Fatalf("%s: p2's token mint was refused by p1's barrier: %v", when, err)
		}
		g := r.gate
		cmd := exec.Command("true")
		if rel, err := g.PlaceRelease(cmd, "p2", "conv2"); err != nil || rel == nil || cmd.SysProcAttr != nil {
			t.Fatalf("%s: Place for p2: err=%v release=%v attr=%+v", when, err, rel != nil, cmd.SysProcAttr)
		}
		if need, err := g.PlaceRequired("p2", "conv2"); need || err != nil {
			t.Fatalf("%s: PlaceRequired for p2: need=%v err=%v", when, need, err)
		}
		if held, err := g.Adopt("p2", "conv2", 1, "s"); held || err != nil {
			t.Fatalf("%s: Adopt for p2: held=%v err=%v", when, held, err)
		}
		if id, gen := g.RunStamp("p2", "conv2"); id != "" || gen != 0 {
			t.Fatalf("%s: p2's turn was stamped with p1's run: %q/%d", when, id, gen)
		}
		if err := g.BeforeRelease(context.Background(), "p2", "conv2", "t2", false); err != nil {
			t.Fatalf("%s: p2's unbound turn was refused by p1's run: %v", when, err)
		}
	}
	check("no p2 run")

	st := openForeignRun(t, r, "p2")
	ctx := context.Background()
	for _, to := range []store.RunState{store.StateStopRequested, store.StateAuthorityRevoked, store.StateCleanupPending, store.StateQuiescent} {
		if _, err := st.Advance(ctx, "p2", 1, to, "op", "test"); err != nil {
			t.Fatal(err)
		}
	}
	check("p2's run quiescent")
}

// A profile whose runs cannot be counted is refused: the gate cannot tell it has no run. So is any other profile on a gate
// with no counter.
func TestAnotherProfileWhoseRunsCannotBeCountedIsRefused(t *testing.T) {
	r := newHostRig(t)
	r.gate.ForeignOpenRuns = func(context.Context, string) (int, error) { return 0, errors.New("disk I/O error") }
	assertForeignRefused(t, r, "p2", "disk I/O error")
	r.gate.ForeignOpenRuns = nil
	assertForeignRefused(t, r, "p2", "cannot be counted")
}

// A host whose --profile did not resolve to an id still holds the name (hostConfigWithProfileID failed): the turns of the
// profile, named by its id, are another profile's to the gate, so one with an open run is still refused.
func TestAMisconfiguredHostStillRefusesAProfileWithAnOpenRun(t *testing.T) {
	r := newHostRig(t)
	r.start(t) // p1 has a running run
	r.gate.Profile = "work"
	assertForeignRefused(t, r, "p1", "--profile p1 doomsday stop")
}

// Governs: the gate's own profile and a dispatch that names none are governed; another is not, and is refused only with a run.
func TestGovernsIsTheOwnProfileOnly(t *testing.T) {
	g := &HostGate{Profile: "p1", ForeignOpenRuns: func(context.Context, string) (int, error) { return 0, nil }}
	for _, p := range []string{"p1", ""} {
		if gov, err := g.Governs(p); !gov || err != nil {
			t.Fatalf("Governs(%q) = %v, %v", p, gov, err)
		}
	}
	if gov, err := g.Governs("p2"); gov || err != nil {
		t.Fatalf("Governs(p2) with no run = %v, %v", gov, err)
	}
	g.ForeignOpenRuns = func(context.Context, string) (int, error) { return 2, nil }
	if gov, err := g.Governs("p2"); gov || !refused(err) {
		t.Fatalf("Governs(p2) with runs = %v, %v", gov, err)
	}
}
