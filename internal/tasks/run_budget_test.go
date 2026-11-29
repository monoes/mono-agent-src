package tasks

import (
	"errors"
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
