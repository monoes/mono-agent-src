package coderhost

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/tasks"
)

var runOperator = tasks.Actor{Kind: tasks.Human, Name: "operator"}

// runTreeT is a boss in an open run with a run budget of budget (its task session's and its coder session's) and a
// direction below it with a carve of kid.
func runTreeT(t *testing.T, budget, kid float64) (*Store, tasks.Session, tasks.Session) {
	t.Helper()
	st := newStoreT(t)
	ctx := context.Background()
	if _, err := st.db.Exec(`INSERT OR IGNORE INTO profiles (id, name) VALUES ('p', 'P')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('p', 1, 'c1', 'running', x'00')`); err != nil {
		t.Fatal(err)
	}
	ts := tasks.NewStore(st.db)
	boss, err := ts.CreateSession(ctx, "p", tasks.SessionInput{Title: "boss", Kind: tasks.SessionKindMission, ConversationID: "cb", BudgetUSD: budget, MaxTasks: 5}, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	child, err := ts.CreateSession(ctx, "p", tasks.SessionInput{Title: "kid", Kind: tasks.SessionKindDirection, ConversationID: "ck", ParentSessionID: boss.ID, BudgetUSD: kid, MaxTasks: 1}, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetBudget("p", "cb", budget); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBudget("p", "ck", kid); err != nil {
		t.Fatal(err)
	}
	return st, boss, child
}

// The run's budget counts the boss, its sessions and the judge: the boss's next turn runs under what is left of it (less
// than its coder session's own cap once the judge spent), and is refused once boss + child + judge reach the budget. A session
// below the boss keeps its own carve until the run is committed past its budget.
func TestTurnCapHoldsTheTreeToTheRunsBudget(t *testing.T) {
	st, boss, child := runTreeT(t, 1, 0.25)
	ctx := context.Background()
	ts := tasks.NewStore(st.db)
	if _, err := ts.AddSessionSpend(ctx, "p", boss.ID, 0.25, "the strategy judge's call", runOperator); err != nil {
		t.Fatal(err)
	}
	if c, capped, err := st.TurnCap("p", "cb"); err != nil || !capped || c != 0.5 {
		t.Fatalf("the boss runs on the run's remainder ($1 - judge $0.25 - the child's $0.25): %v %v %v", c, capped, err)
	}
	if _, err := ts.AddSessionSpend(ctx, "p", boss.ID, 0.5, "the boss's turn", runOperator); err != nil {
		t.Fatal(err)
	}
	_, capped, err := st.TurnCap("p", "cb")
	if !capped || !errors.Is(err, errBudgetUsedUp) || !errors.Is(err, tasks.ErrRunBudgetSpent) {
		t.Fatalf("the boss's next turn once the run's budget is used up: %v %v", capped, err)
	}
	if c, capped, err := st.TurnCap("p", "ck"); err != nil || !capped || c != 0.25 {
		t.Fatalf("the child keeps the carve the run already counts: %v %v %v", c, capped, err)
	}
	if _, err := ts.AddSessionSpend(ctx, "p", child.ID, 0.5, "past its carve", runOperator); err != nil {
		t.Fatal(err)
	}
	if _, capped, err := st.TurnCap("p", "ck"); !capped || !errors.Is(err, tasks.ErrRunBudgetSpent) {
		t.Fatalf("a run committed past its budget starts no turn below the boss: %v %v", capped, err)
	}
}

// A charter with no ceiling stays unlimited: the boss's turns run with no cap of the run's.
func TestTurnCapOfAnUnlimitedRunStaysUnlimited(t *testing.T) {
	st, boss, _ := runTreeT(t, 0, 0)
	if _, err := tasks.NewStore(st.db).AddSessionSpend(context.Background(), "p", boss.ID, 50, "a lot", runOperator); err != nil {
		t.Fatal(err)
	}
	if c, capped, err := st.TurnCap("p", "cb"); err != nil || capped || c != 0 {
		t.Fatalf("an unlimited run: %v %v %v", c, capped, err)
	}
}
