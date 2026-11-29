package coderhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

// pause plays wakes until the boss is paused and returns when the last pass was.
func (r *bossRig) pause(t *testing.T) time.Time {
	t.Helper()
	r.wake(t, t0)
	_, at := idleWakes(t, r, t0, 10)
	if !r.paused(t) {
		t.Fatal("not paused")
	}
	return at
}

func (r *bossRig) exec(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	res, err := r.st.db.Exec(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (r *bossRig) snap(t *testing.T) bossFact {
	t.Helper()
	c, err := r.st.GetCheckin("p", "m")
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal([]byte(c.Snapshot), &s); err != nil || s.Boss == nil {
		t.Fatalf("snapshot %q: %v", c.Snapshot, err)
	}
	return *s.Boss
}

// A boss that only pokes a session below it every wake (the session's turn ends, a new session is spawned) is woken by
// each of those, but none is progress: it is paused after MaxBossIdleWakes wake-ups.
func TestABossThatOnlyPokesAChildIsPausedAfterThreeWakes(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	got, at := idleWakes(t, r, t0, 1) // the first wake, after the person's turn
	for i := 0; i < 10; i++ {
		// the boss's turn pokes k1 and spawns another session; k1's turn ends a minute later
		if _, err := tasks.NewStore(r.st.db).CreateSession(context.Background(), "p", tasks.SessionInput{Title: fmt.Sprintf("poke %d", i), Kind: tasks.SessionKindDirection,
			ParentSessionID: r.boss.ID, MaxTasks: 5}, runOperator); err != nil {
			t.Fatal(err)
		}
		addTurn(t, r.st, "k1", fmt.Sprintf("k1-poke-%d", i), "completed", "poked", at.Add(time.Minute))
		at = at.Add(2 * time.Minute)
		c := r.wake(t, at)
		if c.ID == 0 {
			break
		}
		got = append(got, c)
		r.run(t, c, "completed", at.Add(time.Minute))
		at = at.Add(time.Minute)
	}
	if len(got) != 1+MaxBossIdleWakes {
		t.Fatalf("wakes before the pause = %d, want %d", len(got), 1+MaxBossIdleWakes)
	}
	for _, c := range got[1:] {
		if !strings.Contains(c.Message, "session k1 finished its turn") {
			t.Fatalf("a poke's turn end did not wake the boss: %q", c.Message)
		}
	}
	if !r.paused(t) {
		t.Fatal("a boss that only pokes was not paused")
	}
}

// Progress is what the boss cannot make cheaply itself; each case is played on a paused boss.
func TestOnlyRealProgressResumesAPausedBoss(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, r *bossRig) int64 // before the baseline; returns the id the move needs
		move    func(t *testing.T, r *bossRig, id int64)
		resumes bool
	}{
		{"a task done", nil, func(t *testing.T, r *bossRig, _ int64) {
			r.exec(t, `INSERT INTO tasks (profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES ('p', 'x', 'done', 1, ?, 'task', 'x', 'x')`, r.dirs[0].ID)
		}, true},
		{"a task in review", nil, func(t *testing.T, r *bossRig, _ int64) {
			r.exec(t, `INSERT INTO tasks (profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES ('p', 'x', 'review', 1, ?, 'task', 'x', 'x')`, r.dirs[0].ID)
		}, true},
		{"a session reached done", nil, func(t *testing.T, r *bossRig, _ int64) {
			r.exec(t, `UPDATE task_sessions SET state = 'done' WHERE id = ?`, r.dirs[0].ID)
		}, true},
		{"a session's turn ended", nil, func(t *testing.T, r *bossRig, _ int64) {
			addTurn(t, r.st, "k1", "k1-late", "completed", "x", t0.Add(30*time.Hour))
		}, false},
		{"a session started running (not by an approval)", nil, func(t *testing.T, r *bossRig, _ int64) {
			r.exec(t, `UPDATE task_sessions SET state = 'running' WHERE id = ?`, r.dirs[0].ID)
		}, false},
		{"the boss approved a waiting plan", func(t *testing.T, r *bossRig) int64 {
			if err := r.st.addPersonItem("p", "k1", ItemPlanApproval, "", r.dirs[0].ID); err != nil {
				t.Fatal(err)
			}
			return r.dirs[0].ID
		}, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE task_sessions SET state = 'running' WHERE id = ?`, id)
		}, true},
		{"a budget request granted", func(t *testing.T, r *bossRig) int64 {
			return r.exec(t, `INSERT INTO coder_budget_requests (profile_id, session_id, lead_conversation_id, target, target_conversation_id, amount_usd, budget_usd, spent_usd, status, created_at)
				VALUES ('p', ?, 'k1', 'lead', 'k1', 1, 1, 1, 'open', 'now')`, r.dirs[0].ID)
		}, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE coder_budget_requests SET status = 'granted', granted_usd = 1 WHERE id = ?`, id)
		}, true},
		{"a budget request voided", func(t *testing.T, r *bossRig) int64 {
			return r.exec(t, `INSERT INTO coder_budget_requests (profile_id, session_id, lead_conversation_id, target, target_conversation_id, amount_usd, budget_usd, spent_usd, status, created_at)
				VALUES ('p', ?, 'k1', 'lead', 'k1', 1, 1, 1, 'open', 'now')`, r.dirs[0].ID)
		}, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE coder_budget_requests SET status = 'void' WHERE id = ?`, id)
		}, false},
		{"an ask the person answered", bossAsk, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE coder_session_asks SET status = 'answered', answered_by = 'person' WHERE id = ?`, id)
		}, true},
		{"an ask the boss answered itself", bossAsk, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE coder_session_asks SET status = 'answered', answered_by = 'boss' WHERE id = ?`, id)
		}, false},
		{"an ask the boss answered as a lead", bossAsk, func(t *testing.T, r *bossRig, id int64) {
			r.exec(t, `UPDATE coder_session_asks SET status = 'answered', answered_by = 'lead:m' WHERE id = ?`, id)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBossRig(t, 1, 0)
			var id int64
			if tc.setup != nil {
				id = tc.setup(t, r)
			}
			at := r.pause(t)
			tc.move(t, r, id)
			at = at.Add(time.Minute)
			r.wake(t, at)
			if r.paused(t) == tc.resumes {
				t.Fatalf("paused %v after %s", !tc.resumes, tc.name)
			}
		})
	}
}

func bossAsk(t *testing.T, r *bossRig) int64 {
	return r.exec(t, `INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'normal', 'which?', 6, 'open', 'now')`, r.dirs[0].ID, r.boss.ID)
}

// A wake whose turn never started (refused at its launch) is no wake-up: it does not raise the count.
func TestAWakeRefusedAtItsLaunchDoesNotCount(t *testing.T) {
	r := newBossRig(t, 1, 0)
	l := r.h.L.(*fakeLauncher)
	r.h.CheckinEvery, r.h.lastCheckin = 1000*time.Hour, time.Now() // Tick only dispatches
	r.wake(t, t0)
	got, at := idleWakes(t, r, t0, 1) // the first wake, after the person's turn
	if len(got) != 1 {
		t.Fatalf("wakes = %d", len(got))
	}
	l.startErr = errors.New("no runtime")
	for i := 0; i < 2*MaxBossIdleWakes; i++ {
		at = at.Add(31 * time.Minute)
		c := r.wake(t, at)
		if c.ID == 0 {
			t.Fatalf("wake %d was not queued (paused %v)", i, r.paused(t))
		}
		_ = r.h.Tick()
		if cur, _, _ := r.st.GetCommand(c.ID); cur.Status != CmdFailed {
			t.Fatalf("the wake was not refused at its launch: %+v", cur)
		}
	}
	if r.paused(t) || r.snap(t).Idle != 0 {
		t.Fatalf("refused wakes counted: paused %v, idle %d", r.paused(t), r.snap(t).Idle)
	}
	// wakes whose turns start count again
	l.startErr = nil
	more, _ := idleWakes(t, r, at, 10)
	if len(more) != MaxBossIdleWakes || !r.paused(t) {
		t.Fatalf("after the refusals: %d wakes (want %d), paused %v", len(more), MaxBossIdleWakes, r.paused(t))
	}
}

// When the bosses' rows do not read, a boss's conversation is never looked at as an attended chat.
func TestABossIsNotCheckedInAsAnAttendedChatWhenTheBossesDoNotRead(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	r.exec(t, `ALTER TABLE doomsday_runs RENAME TO doomsday_runs_x`)
	if _, err := r.st.bossRows(""); err == nil {
		t.Fatal("the injected fault did not take")
	}
	addTurn(t, r.st, "k1", "k1-t1", "completed", "work", t0.Add(2*time.Minute))
	for _, at := range []time.Time{t0.Add(3 * time.Minute), t0.Add(3 * time.Hour)} {
		if c := r.wake(t, at); c.ID != 0 {
			t.Fatalf("the boss got an attended check-in: %q", c.Message)
		}
	}
}

// The pause item closes when the tree makes progress even while the run waits for its budget, and is not open once the
// run is no longer running.
func TestThePauseItemClosesOnProgressWhileTheBudgetIsUsedUpAndAfterStop(t *testing.T) {
	r := newBossRig(t, 1, 1)
	at := r.pause(t)
	if _, err := tasks.NewStore(r.st.db).AddSessionSpend(context.Background(), "p", r.boss.ID, 1, "the boss's turns", runOperator); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `INSERT INTO tasks (profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES ('p', 'x', 'done', 1, ?, 'task', 'x', 'x')`, r.dirs[0].ID)
	if c := r.wake(t, at.Add(time.Hour)); c.ID != 0 {
		t.Fatalf("woken with the budget used up: %q", c.Message)
	}
	if r.paused(t) {
		t.Fatal("the pause item stayed open after progress while the budget was used up")
	}

	s := newBossRig(t, 1, 0)
	s.pause(t)
	s.exec(t, `UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'p'`)
	if s.paused(t) {
		t.Fatal("the pause item is open after Stop")
	}
}

type fixedCharters struct{ c ops.Constraints }

func (f fixedCharters) Active(context.Context, string) (ops.Active, bool, error) {
	return ops.Active{ID: "c1", Hash: "h", Generation: 1, Profile: "p", Constraints: f.c}, true, nil
}

// Requests the charter keeps for the person (over a per-ask limit, by the boss tools' own test) are not named to the boss
// and do not wake it; the boss's own still do.
func TestRequestsForThePersonAreNotTheBosses(t *testing.T) {
	r := newBossRig(t, 1, 0)
	// plan.approve and spend.grant are not enabled, and a critical ask's class is not lifted
	r.st.SetDoomsdayRoute(&DoomsdayRoute{Enforcer: &ops.Enforcer{Facts: r.st.NewDoomsdayFacts(), Bounds: SpendBounds(), Charters: fixedCharters{ops.Constraints{
		AskAnswer: &ops.AskAnswer{AskLimits: ops.AskLimits{SpendMicro: 1, Tasks: 1, Access: "scoped", Depth: 1}, Classes: []string{"legal"}},
		Run:       ops.RunCaps{SpendMicro: 1, Tasks: 5},
	}}}})
	r.wake(t, t0)
	if err := r.st.addPersonItem("p", "k1", ItemPlanApproval, "", r.dirs[0].ID); err != nil {
		t.Fatal(err)
	}
	budget := r.exec(t, `INSERT INTO coder_budget_requests (profile_id, session_id, lead_conversation_id, target, target_conversation_id, amount_usd, budget_usd, spent_usd, status, created_at)
		VALUES ('p', ?, 'k1', 'lead', 'k1', 1, 1, 1, 'open', 'now')`, r.dirs[0].ID)
	critical := r.exec(t, `INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'critical', 'which?', 6, 'open', 'now')`, r.dirs[0].ID, r.boss.ID)
	if c := r.wake(t, t0.Add(2*time.Minute)); c.ID != 0 {
		t.Fatalf("woken for the person's requests: %q", c.Message)
	}
	if f, err := r.st.bossTree("p", r.boss.ID); err != nil || len(f.Waiting) != 0 || len(f.Person) != 3 {
		t.Fatalf("waiting %v, the person's %v (%v)", f.Waiting, f.Person, err)
	}
	normal := bossAsk(t, r) // an ordinary ask is the boss's to answer
	c := r.wake(t, t0.Add(4*time.Minute))
	if c.ID == 0 || !strings.Contains(c.Message, fmt.Sprintf("ask #%d waits for your answer", normal)) {
		t.Fatalf("the boss's own ask did not wake it: %+v", c)
	}
	for _, not := range []string{fmt.Sprintf("budget request #%d", budget), fmt.Sprintf("ask #%d", critical), fmt.Sprintf("the plan of session #%d", r.dirs[0].ID)} {
		if strings.Contains(c.Message, not) {
			t.Fatalf("the wake names the person's %q: %q", not, c.Message)
		}
	}
}
