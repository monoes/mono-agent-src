package tasks

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
)

func dropLead(session int64) Actor {
	return Actor{Kind: Agent, Name: MissionPlannerName, Session: session, MissionPlanner: true}
}

// blockedChain is a running session a <- b <- c with a blocked in Review.
func blockedChain(t *testing.T) (*Store, *sql.DB, Session, Task, Task, Task) {
	t.Helper()
	s, db, _ := newTestStore(t)
	se := mustSession(t, s, "default", "m")
	a := mustTask(t, s, "default", se.ID, "a")
	b := mustTask(t, s, "default", se.ID, "b", a.ID)
	c := mustTask(t, s, "default", se.ID, "c", b.ID)
	se = mustRun(t, s, "default", se)
	if _, err := db.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	return s, db, se, a, b, c
}

func depsOf(t *testing.T, db *sql.DB, id int64) []int64 {
	t.Helper()
	rows, err := db.Query(`SELECT depends_on_task_id FROM task_deps WHERE task_id = ? ORDER BY 1`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

func TestDropProposalOnlyFromTheLeadAndChangesNothing(t *testing.T) {
	s, db, se, a, b, _ := blockedChain(t)
	for name, who := range map[string]Actor{
		"worker":   bot("w"),
		"verifier": {Kind: Agent, Name: "v", Session: se.ID, Task: a.ID, Verifier: true},
		"bound":    {Kind: Agent, Name: MissionPlannerName, Session: se.ID, Task: b.ID, MissionPlanner: true},
		"operator": human,
	} {
		if _, err := s.ProposeTaskDrop(bg, "default", se.ID, a.ID, "x", nil, who); !errors.Is(err, ErrOperatorOnly) {
			t.Fatalf("%s proposed a drop: %v", name, err)
		}
	}
	if _, err := s.ProposeTaskDrop(bg, "default", se.ID, b.ID, "not blocked", nil, dropLead(se.ID)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a task that is not blocked: %v", err)
	}
	p, err := s.ProposeTaskDrop(bg, "default", se.ID, a.ID, "cannot be done", &DropReplacement{Title: "a2", Acceptance: "a2 works"}, dropLead(se.ID))
	if err != nil || p.EventID == 0 || p.Replacement == nil {
		t.Fatalf("propose: %+v %v", p, err)
	}
	if n := countWhere(t, db, "tasks", "session_id = ? AND status <> 'archived'", se.ID); n != 3 {
		t.Fatalf("a proposal added or removed tasks: %d", n)
	}
	if got := depsOf(t, db, b.ID); !slices.Equal(got, []int64{a.ID}) {
		t.Fatalf("a proposal rewired b: %v", got)
	}
	if n := countWhere(t, db, "tasks", "id = ? AND status = 'review' AND blocked = 1", a.ID); n != 1 {
		t.Fatal("a proposal changed the blocked task")
	}
}

func TestDropApprovalIsThePersonsAndRewiresToTheReplacement(t *testing.T) {
	s, db, se, a, b, c := blockedChain(t)
	p, err := s.ProposeTaskDrop(bg, "default", se.ID, a.ID, "cannot be done", &DropReplacement{Title: "a2", Acceptance: "a2 works"}, dropLead(se.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID, dropLead(se.ID)); !errors.Is(err, ErrOperatorOnly) {
		t.Fatalf("the lead approved its own proposal: %v", err)
	}
	if _, _, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID, bot("w")); !errors.Is(err, ErrOperatorOnly) {
		t.Fatalf("an agent approved: %v", err)
	}
	if _, _, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID-1, human); !errors.Is(err, ErrPlanChanged) {
		t.Fatalf("an approval of another proposal: %v", err)
	}
	if n := countWhere(t, db, "tasks", "id = ? AND status = 'review' AND blocked = 1", a.ID); n != 1 {
		t.Fatal("a refused approval changed the task")
	}
	dropped, repl, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID, human)
	if err != nil || repl == nil {
		t.Fatalf("approve: %v %v", repl, err)
	}
	if dropped.Status != StatusArchived || dropped.Verified || dropped.Blocked {
		t.Fatalf("the dropped task: %+v", dropped)
	}
	if repl.Status != StatusReady || repl.Title != "a2" || repl.Notes != a.Notes {
		t.Fatalf("the replacement: %+v", repl)
	}
	if got := depsOf(t, db, b.ID); !slices.Equal(got, []int64{repl.ID}) {
		t.Fatalf("b waits for %v, want the replacement #%d", got, repl.ID)
	}
	if got := depsOf(t, db, c.ID); !slices.Equal(got, []int64{b.ID}) {
		t.Fatalf("c was rewired: %v", got)
	}
	if n := countWhere(t, db, "task_events", "task_id = ? AND kind = ? AND note LIKE '%cannot be done%'", a.ID, EventDropped); n != 1 {
		t.Fatal("the reason is not in the dropped task's history")
	}
	if _, ok, _ := s.PendingDrop(bg, "default", se.ID, a.ID, human); ok {
		t.Fatal("a proposal is still pending after the drop")
	}
	if got := claimNext(t, s, se.ID, "w"); got == nil || got.ID != repl.ID {
		t.Fatalf("the replacement is the next task: %+v", got)
	}
}

func TestDropWithoutReplacementFreesTheDependents(t *testing.T) {
	s, db, se, a, b, _ := blockedChain(t)
	p, err := s.ProposeTaskDrop(bg, "default", se.ID, a.ID, "not needed", nil, dropLead(se.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, repl, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID, human); err != nil || repl != nil {
		t.Fatalf("approve: %v %v", repl, err)
	}
	if got := depsOf(t, db, b.ID); len(got) != 0 {
		t.Fatalf("b still waits for %v", got)
	}
	if got := claimNext(t, s, se.ID, "w"); got == nil || got.ID != b.ID {
		t.Fatalf("b is free to start: %+v", got)
	}
}

func TestDropDenyChangesNothing(t *testing.T) {
	s, db, se, a, b, _ := blockedChain(t)
	p, err := s.ProposeTaskDrop(bg, "default", se.ID, a.ID, "cannot be done", nil, dropLead(se.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DenyTaskDrop(bg, "default", se.ID, a.ID, "keep it", dropLead(se.ID)); !errors.Is(err, ErrOperatorOnly) {
		t.Fatalf("the lead denied: %v", err)
	}
	if err := s.DenyTaskDrop(bg, "default", se.ID, a.ID, "keep it, I will unblock it", human); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.PendingDrop(bg, "default", se.ID, a.ID, human); ok {
		t.Fatal("the denied proposal is still pending")
	}
	if _, _, err := s.DropTaskAsPerson(bg, "default", se.ID, a.ID, p.EventID, human); !errors.Is(err, ErrPlanChanged) {
		t.Fatalf("a denied proposal was approved: %v", err)
	}
	if n := countWhere(t, db, "tasks", "id = ? AND status = 'review' AND blocked = 1", a.ID); n != 1 {
		t.Fatal("a deny changed the task")
	}
	if got := depsOf(t, db, b.ID); !slices.Equal(got, []int64{a.ID}) {
		t.Fatalf("a deny rewired b: %v", got)
	}
}
