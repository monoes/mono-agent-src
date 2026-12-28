package coderhost

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

func setChildState(t *testing.T, r *bossRig, conv string, s State) {
	t.Helper()
	if _, err := r.st.db.Exec(`UPDATE coder_sessions SET state = ? WHERE profile_id = 'p' AND conversation_id = ?`, s, conv); err != nil {
		t.Fatal(err)
	}
}

func childStuckItems(t *testing.T, r *bossRig) []PersonItem {
	t.Helper()
	items, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	var out []PersonItem
	for _, it := range items {
		if it.Kind == ItemChildStuck {
			out = append(out, it)
		}
	}
	return out
}

// A session parked for a person is named to the boss once, not on every pass.
func TestAStalledSessionIsFlaggedOncePerInterval(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	setChildState(t, r, "k1", StateWaitingUser)
	c := r.wake(t, t0.Add(2*time.Minute))
	if c.ID == 0 || !strings.Contains(c.Message, "session k1 is stalled: it waits for an answer") || !strings.Contains(c.Message, "mention 1 of 3") {
		t.Fatalf("stall wake = %+v", c)
	}
	if !strings.Contains(c.Message, "do not approve it yourself") {
		t.Fatalf("the prompt does not keep approvals with the person: %q", c.Message)
	}
	r.run(t, c, "completed", t0.Add(3*time.Minute))
	for _, m := range []time.Duration{4, 8, 12, 16} { // inside the interval of the mention at +2: no flood
		if c := r.wake(t, t0.Add(m*time.Minute)); c.ID != 0 {
			t.Fatalf("flagged again after %d min: %q", m, c.Message)
		}
	}
	c = r.wake(t, t0.Add(18*time.Minute))
	if c.ID == 0 || !strings.Contains(c.Message, "mention 2 of 3") {
		t.Fatalf("second mention = %+v", c)
	}
}

// A silent running session and a failed one are stalled as well; a healthy one is not.
func TestSilentAndFailedSessionsAreStalled(t *testing.T) {
	for _, k := range []childFact{
		{ID: "a", State: StateRunning, Silent: true, SilentMi: 40},
		{ID: "b", State: StateIdle, Status: "failed"},
		{ID: "c", State: StatePaused},
	} {
		if stallKind(k) == "" {
			t.Errorf("%+v not stalled", k)
		}
	}
	for _, k := range []childFact{
		{ID: "a", State: StateRunning},
		{ID: "b", State: StateIdle, Status: "completed"},
		{ID: "c", State: StateStopped, Status: "failed"},
		{ID: "d", State: StateIdle, Status: "failed", Queued: 1},
	} {
		if stallKind(k) != "" {
			t.Errorf("%+v stalled", k)
		}
	}
}

// After ChildStallMaxAttempts mentions the person gets an item naming the session, once, and the boss is not told again.
func TestAStallThatSurvivesTheAttemptsGoesToThePerson(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	setChildState(t, r, "k1", StateWaitingUser)
	at := t0.Add(2 * time.Minute)
	for i := 1; i <= ChildStallMaxAttempts; i++ {
		c := r.wake(t, at)
		if c.ID == 0 || !strings.Contains(c.Message, "is stalled") {
			t.Fatalf("mention %d = %+v", i, c)
		}
		if len(childStuckItems(t, r)) != 0 {
			t.Fatalf("person told after %d mentions", i)
		}
		r.run(t, c, "completed", at.Add(time.Minute))
		at = at.Add(ChildStallInterval + 3*time.Minute)
	}
	if c := r.wake(t, at); c.ID != 0 && strings.Contains(c.Message, "is stalled") {
		t.Fatalf("mentioned a %dth time: %q", ChildStallMaxAttempts+1, c.Message)
	}
	items := childStuckItems(t, r)
	if len(items) != 1 || items[0].ConversationID != "k1" || items[0].RefID != r.boss.ID {
		t.Fatalf("items = %+v", items)
	}
	r.h.checkinPass(at.Add(time.Minute))
	if n := len(childStuckItems(t, r)); n != 1 {
		t.Fatalf("%d items after another pass", n)
	}
	// the session recovers: the item goes
	setChildState(t, r, "k1", StateIdle)
	r.h.checkinPass(at.Add(2 * time.Minute))
	if n := len(childStuckItems(t, r)); n != 0 {
		t.Fatalf("%d items after the session recovered", n)
	}
}

// The supervision pass has no way to approve, answer or grant: the wake only carries text and the item only lists.
func TestSupervisionApprovesNothing(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	if _, err := r.st.db.Exec(`INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'critical', 'may I run it?', 6, 'open', 'now')`, r.dirs[0].ID, r.boss.ID); err != nil {
		t.Fatal(err)
	}
	setChildState(t, r, "k1", StateWaitingUser)
	r.wake(t, t0.Add(2*time.Minute))
	r.h.checkinPass(t0.Add(40 * time.Minute))
	var status string
	if err := r.st.db.QueryRow(`SELECT status FROM coder_session_asks WHERE profile_id = 'p'`).Scan(&status); err != nil || status != "open" {
		t.Fatalf("ask status %q (%v): supervision answered it", status, err)
	}
	var d tasksState
	if err := r.st.db.QueryRow(`SELECT state FROM task_sessions WHERE id = ?`, r.dirs[0].ID).Scan(&d.s); err != nil || d.s != string(r.dirs[0].State) {
		t.Fatalf("direction session state changed to %q (%v)", d.s, err)
	}
}

type tasksState struct{ s string }

// With the run's budget used up a stall does not wake the boss (the existing block applies).
func TestStallWakeRespectsTheRunBudget(t *testing.T) {
	r := newBossRig(t, 1, 1)
	r.wake(t, t0)
	if _, err := tasks.NewStore(r.st.db).AddSessionSpend(context.Background(), "p", r.boss.ID, 1, "the boss's turns", runOperator); err != nil {
		t.Fatal(err)
	}
	setChildState(t, r, "k1", StateWaitingUser)
	if c := r.wake(t, t0.Add(2*time.Minute)); c.ID != 0 {
		t.Fatalf("woken for a stall with the run's budget used up: %q", c.Message)
	}
}

func TestStoppedChildClearsChildStuckPersonItem(t *testing.T) {
	r := newBossRig(t, 1, 0)
	r.wake(t, t0)
	setChildState(t, r, "k1", StateWaitingUser)
	at := t0.Add(2 * time.Minute)
	for i := 1; i <= ChildStallMaxAttempts; i++ {
		c := r.wake(t, at)
		if c.ID == 0 {
			t.Fatalf("mention %d missing", i)
		}
		r.run(t, c, "completed", at.Add(time.Minute))
		at = at.Add(ChildStallInterval + 3*time.Minute)
	}
	r.h.checkinPass(at)
	if n := len(childStuckItems(t, r)); n != 1 {
		t.Fatalf("expected 1 child_stuck item before stop, got %d", n)
	}
	// Stopping the child removes it from active children; the next pass must delete the stale row.
	setChildState(t, r, "k1", StateStopped)
	r.h.checkinPass(at.Add(2 * time.Minute))
	var rows int
	if err := r.st.db.QueryRow(`SELECT COUNT(*) FROM coder_session_person_items WHERE profile_id = 'p' AND kind = ? AND conversation_id = 'k1'`, ItemChildStuck).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("expected stale child_stuck row to be deleted after child stopped, got %d", rows)
	}
}
