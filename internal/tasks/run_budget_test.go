package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// runTree is a boss stamped with an open run (budget usd) and a direction below it holding kid.
func runTree(t *testing.T, s *Store, budget, kid float64) (boss, child Session) {
	t.Helper()
	return runTreeIn(t, s, "running", budget, kid)
}

func runTreeIn(t *testing.T, s *Store, state string, budget, kid float64) (boss, child Session) {
	t.Helper()
	db := s.db
	if _, err := db.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', ?, x'00')`, state); err != nil {
		t.Fatal(err)
	}
	boss, err := s.CreateSession(bg, "default", SessionInput{Title: "boss", Kind: SessionKindMission, ConversationID: "conv-boss", BudgetUSD: budget, MaxTasks: 5}, human)
	if err != nil {
		t.Fatal(err)
	}
	if err := stampBoss(bg, db, boss.ID); err != nil {
		t.Fatal(err)
	}
	child, err = s.CreateSession(bg, "default", SessionInput{Title: "kid", Kind: SessionKindDirection, ConversationID: "conv-kid", ParentSessionID: boss.ID, BudgetUSD: kid, MaxTasks: 1}, human)
	if err != nil {
		t.Fatal(err)
	}
	return boss, child
}

// The run's total is the boss session's commitment: its own spend (its turns, the judge) and what the sessions below it hold
// or spent. The boss runs on what is left; a session below it is refused only once the run is committed past its budget.
func TestRunBudgetCountsTheBossItsSessionsAndItsOwnSpend(t *testing.T) {
	s, _, _ := newTestStore(t)
	boss, kid := runTree(t, s, 1, 0.25)

	rb, ok, err := s.RunBudgetOfConversation(bg, "default", "conv-boss")
	if err != nil || !ok || !rb.IsBoss || rb.Boss != boss.ID || !rb.Bounded() || rb.LeftUSD() != 0.75 || rb.Spent() {
		t.Fatalf("the boss: %+v %v %v", rb, ok, err)
	}
	if _, err := s.AddSessionSpend(bg, "default", boss.ID, 0.5, "the boss's turn", human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSessionSpend(bg, "default", boss.ID, 0.25, "the strategy judge's call", human); err != nil {
		t.Fatal(err)
	}
	rb, _, _ = s.RunBudgetOfConversation(bg, "default", "conv-boss")
	if !rb.Spent() || rb.Over() || rb.CommittedUSD() != 1 {
		t.Fatalf("boss + judge + the child's hold reach the budget: %+v", rb)
	}
	var re *RunBudgetError
	if err := error(&RunBudgetError{rb}); !errors.As(err, &re) || !errors.Is(err, ErrRunBudgetSpent) || !errors.Is(err, ErrLimit) {
		t.Fatalf("the refusal: %v", err)
	}
	kr, ok, err := s.RunBudgetOfConversation(bg, "default", "conv-kid")
	if err != nil || !ok || kr.IsBoss || kr.Boss != boss.ID || kr.Over() {
		t.Fatalf("the child runs on its own carve while the run is not over: %+v %v %v", kr, ok, err)
	}
	if _, err := s.AddSessionSpend(bg, "default", kid.ID, 0.5, "past its carve", human); err != nil {
		t.Fatal(err)
	}
	if kr, _, _ = s.RunBudgetOfConversation(bg, "default", "conv-kid"); !kr.Over() {
		t.Fatalf("a run committed past its budget refuses its sessions too: %+v", kr)
	}
}

// A charter with no ceiling leaves the run unlimited; a chat in no open run, or a run that is quiescent, has no run budget.
func TestRunBudgetUnlimitedAndOutsideARun(t *testing.T) {
	s, _, _ := newTestStore(t)
	runTree(t, s, 0, 0)
	rb, ok, err := s.RunBudgetOfConversation(bg, "default", "conv-boss")
	if err != nil || !ok || rb.Bounded() || rb.Spent() || rb.Over() {
		t.Fatalf("unlimited: %+v %v %v", rb, ok, err)
	}
	if _, ok, err := s.RunBudgetOfConversation(bg, "default", "conv-elsewhere"); err != nil || ok {
		t.Fatalf("a chat in no run: %v %v", ok, err)
	}
	q, _, _ := newTestStore(t)
	runTreeIn(t, q, "quiescent", 1, 0.25)
	if _, ok, err := q.RunBudgetOfConversation(bg, "default", "conv-kid"); err != nil || ok {
		t.Fatalf("a quiescent run: %v %v", ok, err)
	}
}

// The run's budget is read on the boss the open run stamped, though its conversation also carries an older session (one
// that came first and was archived): the boss's turns are always held to the run's budget.
func TestRunBudgetOfABossConversationIsTheStampedSession(t *testing.T) {
	s, db, _ := newTestStore(t)
	old, err := s.CreateSession(bg, "default", SessionInput{Title: "an earlier mission", Kind: SessionKindMission, ConversationID: "conv-boss", MaxTasks: 5}, human)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE task_sessions SET archived_at = 'x', state = 'done' WHERE id = ?`, old.ID); err != nil {
		t.Fatal(err)
	}
	boss, _ := runTree(t, s, 1, 0.25)
	rb, ok, err := s.RunBudgetOfConversation(bg, "default", "conv-boss")
	if err != nil || !ok || rb.Boss != boss.ID || !rb.IsBoss || rb.LeftUSD() != 0.75 {
		t.Fatalf("the run budget of the boss's conversation: %+v %v %v (old #%d, boss #%d)", rb, ok, err, old.ID, boss.ID)
	}
}

// A boss session that had spent before it was bound starts the run with the whole budget: its earlier spend is the run's
// base, kept out of the run's total, and the boss's own budget sits on top of it.
func TestARunCountsTheBossesSpendSinceItWasBound(t *testing.T) {
	s, db, _ := newTestStore(t)
	if _, err := db.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', 'running', x'00')`); err != nil {
		t.Fatal(err)
	}
	boss, err := s.CreateSession(bg, "default", SessionInput{Title: "boss", Kind: SessionKindMission, ConversationID: "conv-boss", BudgetUSD: 5, MaxTasks: 5}, human)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSessionSpend(bg, "default", boss.ID, 3, "an earlier use of the session", human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartBossSession(bg, "default", boss.ID, human, func(ctx context.Context, x Queryer) error { return stampBoss(ctx, x, boss.ID) }); err != nil {
		t.Fatal(err)
	}
	rb, ok, err := s.RunBudgetOf(bg, "default", boss.ID)
	if err != nil || !ok || rb.BudgetUSD != 5 || rb.BaseUSD != 3 || rb.CommittedUSD() != 0 || rb.LeftUSD() != 5 || rb.Spent() {
		t.Fatalf("the run at its start: %+v %v %v", rb, ok, err)
	}
	if _, err := s.AddSessionSpend(bg, "default", boss.ID, 4.5, "the run's turns", human); err != nil {
		t.Fatal(err)
	}
	rb, _, _ = s.RunBudgetOf(bg, "default", boss.ID)
	if rb.CommittedUSD() != 4.5 || rb.LeftUSD() != 0.5 || rb.Spent() || rb.Over() {
		t.Fatalf("the run after $4.50 of its own: %+v (committed %v, left %v)", rb, rb.CommittedUSD(), rb.LeftUSD())
	}
	if !strings.Contains((&RunBudgetError{rb}).Error(), "budget of $5.00") {
		t.Fatalf("the words: %s", (&RunBudgetError{rb}).Error())
	}
}
