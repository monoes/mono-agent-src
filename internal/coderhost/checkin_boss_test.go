package coderhost

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// bossRig is the boss of a running open-ended run as the start leaves it: its task session (conversation "m", a boss key
// for the chat "f") stamped with the run and running on the charter, its coder session a master, its first turn (the
// person's) done an hour before t0, and n direction sessions below it, each a child coder session with a task session.
type bossRig struct {
	h    *Host
	st   *Store
	boss tasks.Session
	kids []string
	dirs []tasks.Session
}

func newBossRig(t *testing.T, n int, budget float64) *bossRig {
	t.Helper()
	h, _, st := newHost(t)
	ctx := context.Background()
	if _, err := st.db.Exec(`INSERT OR IGNORE INTO profiles (id, name) VALUES ('p', 'P')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('p', 1, 'c1', 'running', x'00')`); err != nil {
		t.Fatal(err)
	}
	addConversation(t, st, "f", "/work/f")
	addConversation(t, st, "m", "/work/m")
	ts := tasks.NewStore(st.db)
	boss, err := ts.CreateSession(ctx, "p", tasks.SessionInput{Title: "boss", Kind: tasks.SessionKindMission, ConversationID: "m", BudgetUSD: budget, MaxTasks: 5}, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1, client_id = ?, created_by = 'you', state = 'running' WHERE id = ?`,
		tasks.BossClientID("f", 1), boss.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRole("p", "m", "master", ""); err != nil {
		t.Fatal(err)
	}
	if budget > 0 {
		if err := st.SetBudget("p", "m", budget); err != nil {
			t.Fatal(err)
		}
	}
	addTurn(t, st, "m", "t-first", "completed", "you are the boss", t0.Add(-time.Hour))
	r := &bossRig{h: h, st: st, boss: boss}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("k%d", i+1)
		addConversation(t, st, id, "/work/"+id)
		if err := st.SetRole("p", id, "child", "m"); err != nil {
			t.Fatal(err)
		}
		d, err := ts.CreateSession(ctx, "p", tasks.SessionInput{Title: "dir " + id, Kind: tasks.SessionKindDirection, ConversationID: id, ParentSessionID: boss.ID, MaxTasks: 5}, runOperator)
		if err != nil {
			t.Fatal(err)
		}
		r.kids, r.dirs = append(r.kids, id), append(r.dirs, d)
	}
	return r
}

// run plays the wake c as the host would: the command done and its turn ended at at.
func (r *bossRig) run(t *testing.T, c Command, status string, at time.Time) {
	t.Helper()
	if _, err := r.st.db.Exec(`UPDATE coder_session_commands SET status = 'done' WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	addTurn(t, r.st, "m", c.TurnID, status, c.Message, at)
}

// wake runs a pass at at and returns the one wake it queued ("" when none).
func (r *bossRig) wake(t *testing.T, at time.Time) Command {
	t.Helper()
	before := len(checkins(t, r.st))
	r.h.checkinPass(at)
	got := checkins(t, r.st)
	switch len(got) - before {
	case 0:
		return Command{}
	case 1:
		return got[len(got)-1]
	}
	t.Fatalf("more than one wake queued at once: %+v", got)
	return Command{}
}

func (r *bossRig) paused(t *testing.T) bool {
	t.Helper()
	p, err := r.st.BossWakePaused("p", r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	item := false
	for _, it := range items {
		if it.ID > 0 && it.Kind == ItemBossPaused && it.RefID == r.boss.ID && it.ConversationID == "m" {
			item = true
		}
	}
	if p != item {
		t.Fatalf("BossWakePaused %v but the person item open %v", p, item)
	}
	return p
}

func TestTheBossIsWokenWhenASessionBelowItFinishesOrFails(t *testing.T) {
	for _, tc := range []struct{ status, words string }{{"completed", "session k1 finished its turn"}, {"failed", "session k1 failed"}} {
		r := newBossRig(t, 1, 0)
		if c := r.wake(t, t0); c.ID != 0 {
			t.Fatalf("woken on first sight: %q", c.Message)
		}
		addTurn(t, r.st, "k1", "k1-t1", tc.status, "work", t0.Add(2*time.Minute))
		c := r.wake(t, t0.Add(3*time.Minute))
		if c.ID == 0 || !strings.Contains(c.Message, "[CHECK-IN] Boss wake-up ("+tc.words+")") || !strings.Contains(c.Message, "- k1: idle; last turn "+tc.status) {
			t.Fatalf("%s: wake = %+v", tc.status, c)
		}
		// the boss's role, not a lead's: nothing about open tasks
		if strings.Contains(c.Message, "open tasks") || !strings.Contains(c.Message, "You direct; you do not do the work") {
			t.Fatalf("the wake text does not fit the boss: %q", c.Message)
		}
	}
}

func TestTheBossIsWokenWhenARequestWaitsForIt(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	dir := r.dirs[0]
	if err := r.st.addPersonItem("p", "k1", ItemPlanApproval, "", dir.ID); err != nil {
		t.Fatal(err)
	}
	c := r.wake(t, t0.Add(2*time.Minute))
	want := fmt.Sprintf("the plan of session #%d waits for your approval (read it with session_boss_pending, then session_boss_approve_plan)", dir.ID)
	if c.ID == 0 || !strings.Contains(c.Message, "Boss wake-up ("+want+")") {
		t.Fatalf("plan wake = %+v", c)
	}
	r.run(t, c, "completed", t0.Add(3*time.Minute))

	res, err := r.st.db.Exec(`INSERT INTO coder_budget_requests (profile_id, session_id, lead_conversation_id, target, target_conversation_id, amount_usd, budget_usd, spent_usd, status, created_at)
		VALUES ('p', ?, 'k1', 'lead', 'k1', 1, 1, 1, 'open', 'now')`, dir.ID)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := res.LastInsertId()
	res, err = r.st.db.Exec(`INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'critical', 'which?', 6, 'open', 'now')`, dir.ID, r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	ask, _ := res.LastInsertId()
	c = r.wake(t, t0.Add(5*time.Minute))
	for _, w := range []string{fmt.Sprintf("budget request #%d waits for you (read it with session_boss_pending, then session_boss_grant_budget)", req), fmt.Sprintf("ask #%d waits for your answer (session_boss_answer_ask)", ask)} {
		if c.ID == 0 || !strings.Contains(c.Message, w) {
			t.Fatalf("request wake lacks %q: %+v", w, c)
		}
	}
	if !strings.Contains(c.Message, "Waiting for you: "+fmt.Sprintf("the plan of session #%d", dir.ID)) {
		t.Fatalf("the wake does not list what still waits: %q", c.Message)
	}
}

func TestTheBossIsWokenEveryThirtyMinutes(t *testing.T) {
	r := newBossRig(t, 0, 0)
	r.wake(t, t0)
	if c := r.wake(t, t0.Add(29*time.Minute)); c.ID != 0 {
		t.Fatalf("woken before the timer: %q", c.Message)
	}
	c := r.wake(t, t0.Add(30*time.Minute))
	if c.ID == 0 || !strings.Contains(c.Message, "Boss wake-up (30 minutes since you were last woken)") || !strings.Contains(c.Message, "No session runs below you now.") {
		t.Fatalf("timer wake = %+v", c)
	}
	// the timer counts from the end of the boss's own turn as well
	r.run(t, c, "completed", t0.Add(50*time.Minute))
	if c := r.wake(t, t0.Add(70*time.Minute)); c.ID != 0 {
		t.Fatal("woken 20 minutes after its turn ended")
	}
	if c := r.wake(t, t0.Add(80*time.Minute)); c.ID == 0 {
		t.Fatal("not woken 30 minutes after its turn ended")
	}
}

// idleWakes plays timer wakes from t0 until the boss is paused and returns them and when the last pass was.
func idleWakes(t *testing.T, r *bossRig, from time.Time, max int) ([]Command, time.Time) {
	t.Helper()
	var got []Command
	at := from
	for i := 0; i < max; i++ {
		at = at.Add(31 * time.Minute)
		c := r.wake(t, at)
		if c.ID == 0 {
			return got, at
		}
		got = append(got, c)
		r.run(t, c, "completed", at.Add(time.Minute))
		at = at.Add(time.Minute)
	}
	return got, at
}

// After 3 wake-ups with nothing new the boss is not woken again and the person is told; the attended chats' streak limit
// does not apply (checkin_limit 1 here).
func TestThreeWakesWithNoProgressPauseTheBossAndTellThePerson(t *testing.T) {
	r := newBossRig(t, 1, 0)
	setSettings(t, r.st, "m", `{"checkin_limit": 1}`)
	r.wake(t, t0)
	got, at := idleWakes(t, r, t0, 10)
	// the first wake follows the person's first turn (progress); the next three find nothing new
	if len(got) != 1+MaxBossIdleWakes {
		t.Fatalf("wakes before the pause = %d, want %d", len(got), 1+MaxBossIdleWakes)
	}
	if !strings.Contains(got[len(got)-1].Message, fmt.Sprintf("nothing new in your run: %d of %d", MaxBossIdleWakes, MaxBossIdleWakes)) {
		t.Fatalf("the last wake does not say where the count is: %q", got[len(got)-1].Message)
	}
	if !r.paused(t) {
		t.Fatal("the person was not told the boss is paused")
	}
	if c := r.wake(t, at.Add(3*time.Hour)); c.ID != 0 {
		t.Fatal("a paused boss was woken by the timer")
	}
}

func TestProgressResetsTheCountAndResumesTheBoss(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	_, at := idleWakes(t, r, t0, 10)
	if !r.paused(t) {
		t.Fatal("not paused")
	}
	// a task below the boss is done: the count resets and the item closes
	if _, err := r.st.db.Exec(`INSERT INTO tasks (profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES ('p', 'x', 'done', 1, ?, 'task', 'x', 'x')`, r.dirs[0].ID); err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Minute)
	r.wake(t, at)
	if r.paused(t) {
		t.Fatal("the pause item stayed open after the tree moved")
	}
	c := r.wake(t, at.Add(BossWakeInterval))
	if c.ID == 0 || strings.Contains(c.Message, "nothing new in your run") {
		t.Fatalf("the boss was not woken afresh after progress: %+v", c)
	}
	// and a session that finishes wakes it at once
	r.run(t, c, "completed", at.Add(BossWakeInterval+time.Minute))
	addTurn(t, r.st, "k1", "k1-t9", "completed", "done", at.Add(BossWakeInterval+3*time.Minute))
	if c := r.wake(t, at.Add(BossWakeInterval+4*time.Minute)); c.ID == 0 || !strings.Contains(c.Message, "session k1 finished its turn") {
		t.Fatalf("finish wake = %+v", c)
	}
}

// The count is the host's record, not its memory: a new host over the same database goes on from it.
func TestAHostRestartKeepsTheBossesCount(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	got, at := idleWakes(t, r, t0, 2) // the first wake and one with nothing new
	if len(got) != 2 {
		t.Fatalf("wakes = %d", len(got))
	}
	r.h = &Host{Store: NewStore(r.st.db), L: newFakeLauncher()}
	more, _ := idleWakes(t, r, at, 10)
	if len(more) != MaxBossIdleWakes-1 || !r.paused(t) {
		t.Fatalf("after the restart: %d more wakes (want %d), paused %v", len(more), MaxBossIdleWakes-1, r.paused(t))
	}
}

func TestNothingWakesTheBossOnceItsRunStopped(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	addTurn(t, r.st, "k1", "k1-t1", "failed", "work", t0.Add(2*time.Minute))
	if _, err := r.st.db.Exec(`UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'p'`); err != nil {
		t.Fatal(err)
	}
	if c := r.wake(t, t0.Add(3*time.Minute)); c.ID != 0 {
		t.Fatalf("woken after Stop: %q", c.Message)
	}
	if c := r.wake(t, t0.Add(3*time.Hour)); c.ID != 0 {
		t.Fatalf("woken by the timer after Stop: %q", c.Message)
	}
	if why := r.h.checkinStillAllowed(state(t, r.st, "m"), t0.Add(3*time.Hour)); !strings.Contains(why, "not running") {
		t.Fatalf("a wake queued before Stop would still run: %q", why)
	}
}

func TestNoWakeWhileTheRunsBudgetIsUsedUp(t *testing.T) {
	r := newBossRig(t, 1, 1)
	r.wake(t, t0)
	if _, err := tasks.NewStore(r.st.db).AddSessionSpend(context.Background(), "p", r.boss.ID, 1, "the boss's turns", runOperator); err != nil {
		t.Fatal(err)
	}
	addTurn(t, r.st, "k1", "k1-t1", "completed", "work", t0.Add(2*time.Minute))
	if c := r.wake(t, t0.Add(3*time.Minute)); c.ID != 0 {
		t.Fatalf("woken with the run's budget used up: %q", c.Message)
	}
	if c := r.wake(t, t0.Add(2*time.Hour)); c.ID != 0 {
		t.Fatalf("woken by the timer with the run's budget used up: %q", c.Message)
	}
	if why := r.h.checkinStillAllowed(state(t, r.st, "m"), t0.Add(2*time.Hour)); !strings.Contains(why, "budget is used up") {
		t.Fatalf("a wake queued before the budget ran out would still run: %q", why)
	}
	if r.paused(t) {
		t.Fatal("a run that waits for its budget is not a paused boss")
	}
}

func TestBossIdleOneSurfacesInInboxWithoutPausingChildren(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	// Wake 1 follows the person's first turn (progress -> Idle=0); wake 2 sets Pending (Idle=0);
	// wake 3 counts wake 2 as the first idle wake (Idle=1 < MaxBossIdleWakes).
	got, _ := idleWakes(t, r, t0, 3)
	if len(got) != 3 {
		t.Fatalf("wakes = %d, want 3", len(got))
	}
	// Mark the second wake's turn done so the boss is idle with no pending commands.
	if paused, err := r.st.BossWakePaused("p", r.boss.ID); err != nil || paused {
		t.Fatalf("BossWakePaused at Idle=1 = %v, %v; want false", paused, err)
	}
	items, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	foundSynthetic := false
	for _, it := range items {
		if it.ID == -r.boss.ID && it.Kind == ItemBossPaused && it.RefID == r.boss.ID && it.ConversationID == "m" {
			foundSynthetic = true
		}
	}
	if !foundSynthetic {
		t.Fatalf("expected synthetic idle-boss inbox item at Idle=1, got %+v", items)
	}
	// Child sessions below the boss must still be allowed to run turns at Idle=1.
	if why := r.h.Store.runLive("p", r.boss.ID, false); why != "" {
		t.Fatalf("child k1 blocked at Idle=1: %q", why)
	}
}

func TestSyntheticBossPausedClearsOnPersonReplyAndTreeProgress(t *testing.T) {
	hasSynthetic := func(t *testing.T, r *bossRig) bool {
		t.Helper()
		items, err := r.st.OpenPersonItems("p")
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.ID == -r.boss.ID && it.Kind == ItemBossPaused {
				return true
			}
		}
		return false
	}

	t.Run("person reply clears synthetic item immediately", func(t *testing.T) {
		r := newBossRig(t, 1, 0)
		r.wake(t, t0)
		_, at := idleWakes(t, r, t0, 3)
		if !hasSynthetic(t, r) {
			t.Fatal("setup: expected synthetic boss_paused at Idle=1")
		}
		// User replies to the boss and that turn completes (streak resets to 0).
		addTurn(t, r.st, "m", "t-person-reply", "completed", "go ahead", at.Add(time.Minute))
		if hasSynthetic(t, r) {
			t.Fatal("synthetic boss_paused stayed open after person reply completed")
		}
	})

	t.Run("tree progress clears snapshot idle count without shifting wake timer", func(t *testing.T) {
		r := newBossRig(t, 1, 0)
		r.wake(t, t0)
		_, at := idleWakes(t, r, t0, 3)
		if !hasSynthetic(t, r) {
			t.Fatal("setup: expected synthetic boss_paused at Idle=1")
		}
		// A child completes a task (progress) without generating a wake event yet (< 30m).
		if _, err := r.st.db.Exec(`INSERT INTO tasks (profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES ('p', 'done-task', 'done', 1, ?, 'task', 'x', 'x')`, r.dirs[0].ID); err != nil {
			t.Fatal(err)
		}
		if c := r.wake(t, at.Add(2*time.Minute)); c.ID != 0 {
			t.Fatalf("unexpected early wake: %+v", c)
		}
		if hasSynthetic(t, r) {
			t.Fatal("synthetic boss_paused stayed open after tree progress cleared idle count")
		}
		// Wake timer (30 min after at) was not shifted forward by saving the cleared snapshot.
		if c := r.wake(t, at.Add(BossWakeInterval)); c.ID == 0 {
			t.Fatal("expected scheduled wake at BossWakeInterval after original turn end")
		}
	})
}

func TestBossPausedSuppressedWhenFinishDecideOpen(t *testing.T) {
	hasKind := func(t *testing.T, r *bossRig, kind string) bool {
		t.Helper()
		items, err := r.st.OpenPersonItems("p")
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Kind == kind && it.RefID == r.boss.ID {
				return true
			}
		}
		return false
	}

	t.Run("suppresses synthetic boss_paused when finish_decide is open", func(t *testing.T) {
		r := newBossRig(t, 1, 0)
		r.wake(t, t0)
		_, _ = idleWakes(t, r, t0, 3)
		if !hasKind(t, r, ItemBossPaused) {
			t.Fatal("setup: expected synthetic boss_paused at Idle=1")
		}
		if err := r.st.RaiseFinishDecide("p", "m", r.boss.ID); err != nil {
			t.Fatal(err)
		}
		if !hasKind(t, r, ItemFinishDecide) {
			t.Fatal("expected finish_decide item to be open")
		}
		if hasKind(t, r, ItemBossPaused) {
			t.Fatal("synthetic boss_paused should be suppressed while finish_decide is open")
		}
	})

	t.Run("suppresses persisted boss_paused when finish_decide is open", func(t *testing.T) {
		r := newBossRig(t, 1, 0)
		r.wake(t, t0)
		_, at := idleWakes(t, r, t0, MaxBossIdleWakes+2)
		r.wake(t, at.Add(BossWakeInterval))
		if !hasKind(t, r, ItemBossPaused) {
			t.Fatal("setup: expected persisted boss_paused at MaxBossIdleWakes")
		}
		if err := r.st.RaiseFinishDecide("p", "m", r.boss.ID); err != nil {
			t.Fatal(err)
		}
		if !hasKind(t, r, ItemFinishDecide) {
			t.Fatal("expected finish_decide item to be open")
		}
		if hasKind(t, r, ItemBossPaused) {
			t.Fatal("persisted boss_paused should be suppressed while finish_decide is open")
		}
	})
}
