package coderhost

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// hostStreak gives conv n host-made turns in a row, the newest at the end, after a turn of the person's.
func hostStreak(t *testing.T, st *Store, conv string, n int, from time.Time) {
	t.Helper()
	addTurn(t, st, conv, conv+"-person", "completed", "hi", from)
	for i := 1; i <= n; i++ {
		addTurn(t, st, conv, fmt.Sprintf("%s%s-%d", MasterTurnPrefix, conv, i), "completed", "x", from.Add(time.Duration(i)*time.Second))
	}
}

// sendRuns has the master send to the child through the real path and says whether the host started the turn.
func sendRuns(t *testing.T, h *Host, st *Store, master, child, msg string) bool {
	t.Helper()
	if _, err := st.SendToChild(Caller{ProfileID: "p", ConversationID: master}, child, msg); err != nil {
		t.Fatal(err)
	}
	if err := h.Tick(); err != nil {
		t.Fatal(err)
	}
	for _, s := range h.L.(*fakeLauncher).started {
		if strings.HasSuffix(s, ":"+msg) {
			return true
		}
	}
	return false
}

// boundedRig is a live run with a budget whose session k1 holds a cap of its own.
func boundedRig(t *testing.T) *bossRig {
	t.Helper()
	r := newBossRig(t, 1, 10)
	if err := r.st.SetBudget("p", "k1", 2); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestASessionBelowALiveRunsBossIsNotStoppedAtTheCheckinLimit(t *testing.T) {
	r := boundedRig(t)
	settings, _ := r.st.GetSettings("p", "k1")
	hostStreak(t, r.st, "k1", settings.CheckinLimit, t0)
	if why := r.h.answerStillAllowed(state(t, r.st, "k1")); why != "" {
		t.Fatalf("an answer note below a live run was held at the attended limit: %q", why)
	}
	if !sendRuns(t, r.h, r.st, "m", "k1", "carry on") {
		t.Fatal("the boss's message to a session below it did not run at the attended chat's limit")
	}
}

func TestASessionBelowARunThatIsNotLiveGetsNoHostMadeTurns(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(t *testing.T, r *bossRig)
	}{
		{"stopped", func(t *testing.T, r *bossRig) {
			r.exec(t, `UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'p'`)
		}},
		{"finished", func(t *testing.T, r *bossRig) {
			for _, st := range []string{"stop-requested", "authority-revoked", "cleanup-pending", "quiescent"} {
				r.exec(t, `UPDATE doomsday_runs SET state = ? WHERE profile = 'p'`, st)
			}
		}},
		{"boss session ended", func(t *testing.T, r *bossRig) {
			r.exec(t, `UPDATE task_sessions SET state = 'done' WHERE id = ?`, r.boss.ID)
		}},
		{"budget spent", func(t *testing.T, r *bossRig) {
			if _, err := tasks.NewStore(r.st.db).AddSessionSpend(context.Background(), "p", r.boss.ID, 1, "the boss's turns", runOperator); err != nil {
				t.Fatal(err)
			}
		}},
		{"boss paused", func(t *testing.T, r *bossRig) { r.pause(t) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBossRig(t, 1, 1)
			tc.stop(t, r)
			// not even one host-made turn: the streak is 0
			addTurn(t, r.st, "k1", "k1-person", "completed", "hi", time.Now().Add(time.Hour))
			x := state(t, r.st, "k1")
			if why := r.h.masterSendStillAllowed(x); why == "" {
				t.Fatal("a message to a session below a run that is not live would run")
			}
			if why := r.h.answerStillAllowed(x); why == "" {
				t.Fatal("an answer note to a session below a run that is not live would run")
			}
			if sendRuns(t, r.h, r.st, "m", "k1", "carry on") {
				t.Fatal("the host ran a message to a session below a run that is not live")
			}
		})
	}
}

func TestASessionInNoRunStillStopsAtTheCheckinLimit(t *testing.T) {
	h, _, st := newHost(t)
	m, _ := master(t, st, "coding")
	a := spawn(t, st, m)
	settings, _ := st.GetSettings("p", a)
	hostStreak(t, st, a, settings.CheckinLimit, time.Now().Add(-time.Hour))
	if why := h.answerStillAllowed(state(t, st, a)); why == "" {
		t.Fatal("an answer note ran past the attended chat's limit")
	}
	if sendRuns(t, h, st, m.ConversationID, a, "again") {
		t.Fatal("a master drove a child in no run past the limit")
	}
}

// A profile has one run row; an earlier run's boss (an older charter and generation, its session still marked running) is
// another run, and not a running one.
func TestASessionOfAnotherRunThatIsNotRunningStops(t *testing.T) {
	r := boundedRig(t)
	ctx := context.Background()
	addConversation(t, r.st, "m2", "/work/m2")
	addConversation(t, r.st, "j1", "/work/j1")
	ts := tasks.NewStore(r.st.db)
	b2, err := ts.CreateSession(ctx, "p", tasks.SessionInput{Title: "boss 2", Kind: tasks.SessionKindMission, ConversationID: "m2", MaxTasks: 5}, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE task_sessions SET doomsday_charter_id = 'c0', doomsday_generation = 0, client_id = ?, created_by = 'you', state = 'running' WHERE id = ?`,
		tasks.BossClientID("f2", 1), b2.ID)
	if err := r.st.SetRole("p", "m2", "master", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetRole("p", "j1", "child", "m2"); err != nil {
		t.Fatal(err)
	}
	settings, _ := r.st.GetSettings("p", "j1")
	hostStreak(t, r.st, "j1", settings.CheckinLimit, t0)
	hostStreak(t, r.st, "k1", settings.CheckinLimit, t0)
	if why := r.h.masterSendStillAllowed(state(t, r.st, "j1")); !strings.Contains(why, "not running") {
		t.Fatalf("a session of a run that is not running would get a host-made turn: %q", why)
	}
	if why := r.h.masterSendStillAllowed(state(t, r.st, "k1")); why != "" {
		t.Fatalf("the running run's session was held by the other run: %q", why)
	}
}

func TestTheBackstopStopsASessionBelowALiveRun(t *testing.T) {
	r := boundedRig(t)
	hostStreak(t, r.st, "k1", RunCheckinBackstop-1, t0)
	if why := r.h.masterSendStillAllowed(state(t, r.st, "k1")); why != "" {
		t.Fatalf("held below the backstop: %q", why)
	}
	addTurn(t, r.st, "k1", MasterTurnPrefix+"k1-last", "completed", "x", t0.Add(time.Hour))
	if why := r.h.masterSendStillAllowed(state(t, r.st, "k1")); !strings.Contains(why, "waits for a person") {
		t.Fatalf("a session below a live run ran past %d host-made turns in a row: %q", RunCheckinBackstop, why)
	}
	if why := r.h.answerStillAllowed(state(t, r.st, "k1")); why == "" {
		t.Fatal("an answer note ran past the backstop")
	}
}

// A run with no budget is never used up, so it does not lift the attended chat's limit.
func TestASessionBelowALiveRunWithNoBudgetStopsAtTheCheckinLimit(t *testing.T) {
	r := newBossRig(t, 1, 0)
	settings, _ := r.st.GetSettings("p", "k1")
	if limit, stop := r.st.EffectiveCheckinLimit("p", "k1", settings); limit != settings.CheckinLimit || stop != "" {
		t.Fatalf("below a live run with no budget: limit %d, stop %q", limit, stop)
	}
	hostStreak(t, r.st, "k1", settings.CheckinLimit, t0)
	if why := r.h.masterSendStillAllowed(state(t, r.st, "k1")); !strings.Contains(why, "waits for a person") {
		t.Fatalf("a session below a run with no budget ran past %d host-made turns in a row: %q", settings.CheckinLimit, why)
	}
	if sendRuns(t, r.h, r.st, "m", "k1", "carry on") {
		t.Fatal("the boss drove a session below a run with no budget past the limit")
	}
}

func TestASessionBelowABoundedLiveRunGoesPastTheCheckinLimit(t *testing.T) {
	r := boundedRig(t)
	settings, _ := r.st.GetSettings("p", "k1")
	if limit, stop := r.st.EffectiveCheckinLimit("p", "k1", settings); limit != RunCheckinBackstop || stop != "" {
		t.Fatalf("below a bounded live run: limit %d, stop %q", limit, stop)
	}
	hostStreak(t, r.st, "k1", settings.CheckinLimit+1, t0)
	if why := r.h.masterSendStillAllowed(state(t, r.st, "k1")); why != "" {
		t.Fatalf("held at the attended chat's limit below a bounded live run: %q", why)
	}
}

// A session with no cap of its own (or below one that has none) spends what no hold of the run counts: it keeps the
// attended chat's limit even below a bounded live run.
func TestASessionWithNoCountedCapBelowABoundedRunStopsAtTheCheckinLimit(t *testing.T) {
	r := newBossRig(t, 1, 10) // k1 is linked to the boss with no cap
	addConversation(t, r.st, "g1", "/work/g1")
	if err := r.st.SetRole("p", "g1", "child", "k1"); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetBudget("p", "g1", 1); err != nil { // a cap of its own, carved from no counted hold
		t.Fatal(err)
	}
	for _, conv := range []string{"k1", "g1"} {
		settings, _ := r.st.GetSettings("p", conv)
		if limit, stop := r.st.EffectiveCheckinLimit("p", conv, settings); limit != settings.CheckinLimit || stop != "" {
			t.Fatalf("%s: limit %d, stop %q", conv, limit, stop)
		}
		hostStreak(t, r.st, conv, settings.CheckinLimit, t0)
		if why := r.h.answerStillAllowed(state(t, r.st, conv)); !strings.Contains(why, "waits for a person") {
			t.Fatalf("%s ran past the attended chat's limit with its spend outside the run's total: %q", conv, why)
		}
	}
	// the same session with a cap is counted and follows the run's limits
	if err := r.st.SetBudget("p", "k1", 2); err != nil {
		t.Fatal(err)
	}
	if why := r.h.answerStillAllowed(state(t, r.st, "k1")); why != "" {
		t.Fatalf("a capped session below a bounded live run was held: %q", why)
	}
}

func TestThePursuitWakeFollowsTheRunAboveTheLead(t *testing.T) {
	r := boundedRig(t)
	settings, _ := r.st.GetSettings("p", "k1")
	hostStreak(t, r.st, "k1", settings.CheckinLimit, t0)
	if why := r.h.pursuitStreakStop("p", "k1", settings); why != "" {
		t.Fatalf("a pursuit lead below a bounded live run was held at the attended chat's limit: %q", why)
	}
	r.exec(t, `UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'p'`)
	addTurn(t, r.st, "k1", "k1-person-2", "completed", "hi", t0.Add(time.Hour)) // the streak is 0
	if why := r.h.pursuitStreakStop("p", "k1", settings); why == "" {
		t.Fatal("a pursuit lead below a run that is not live would be woken")
	}

	u := newBossRig(t, 1, 0)
	hostStreak(t, u.st, "k1", settings.CheckinLimit, t0)
	if why := u.h.pursuitStreakStop("p", "k1", settings); !strings.Contains(why, "waits for a person") {
		t.Fatalf("a pursuit lead below a run with no budget was woken past the limit: %q", why)
	}
}

// A capped session runs on the hold carved for it: a run whose remainder is all held below the boss (used up for the boss,
// not committed past its budget) still gives it host-made turns. Committed past the budget, it gets none.
func TestACappedSessionHoldingTheRunsRemainderKeepsItsHostMadeTurns(t *testing.T) {
	r := boundedRig(t)
	ts := tasks.NewStore(r.st.db)
	rb, _, err := ts.RunBudgetOf(context.Background(), "p", r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.AddSessionSpend(context.Background(), "p", r.boss.ID, rb.LeftUSD()-0.005, "the boss's turns", runOperator); err != nil {
		t.Fatal(err)
	}
	rb, _, _ = ts.RunBudgetOf(context.Background(), "p", r.boss.ID)
	if !rb.Spent() || rb.Over() {
		t.Fatalf("the rig is not used up but within its budget: left $%.4f, over %v", rb.LeftUSD(), rb.Over())
	}
	settings, _ := r.st.GetSettings("p", "k1")
	if limit, stop := r.st.EffectiveCheckinLimit("p", "k1", settings); limit != RunCheckinBackstop || stop != "" {
		t.Fatalf("a capped session below a used-up run: limit %d, stop %q", limit, stop)
	}
	if !sendRuns(t, r.h, r.st, "m", "k1", "carry on") {
		t.Fatal("the boss's message to a capped session below a used-up run did not run")
	}
	// committed past the budget: nothing below the boss runs
	if _, err := ts.AddSessionSpend(context.Background(), "p", r.boss.ID, 1, "the boss's turns", runOperator); err != nil {
		t.Fatal(err)
	}
	if limit, stop := r.st.EffectiveCheckinLimit("p", "k1", settings); stop == "" {
		t.Fatalf("a capped session below a run past its budget: limit %d, no stop", limit)
	}
}
