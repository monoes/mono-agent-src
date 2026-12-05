package missionrecord

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/testhome"
)

func TestMain(m *testing.M) { testhome.Main(m) }

var (
	bg    = context.Background()
	human = tasks.Actor{Kind: tasks.Human}
)

// The cost of an open-ended run goes to its roles by the notes the app writes with each charge: the lead's turn of the
// run's top session is the boss's, a lead's turn below it a lead's, the strategy judge's call the judge's, a verifier's
// run and a verifier's reservation the verifier's, and every other run a worker's.
func TestCostGoesToTheRoleTheSpendNoteNames(t *testing.T) {
	db := testdb.Open(t)
	st := tasks.NewStore(db.DB)
	boss, err := st.CreateSession(bg, "default", tasks.SessionInput{Title: "boss", Goal: "ship it", Kind: tasks.SessionKindMission}, human)
	if err != nil {
		t.Fatal(err)
	}
	// the run's charter stamps the boss's session (what the open-ended start writes)
	if _, err := db.DB.Exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateSession(bg, "default", tasks.SessionInput{Title: "below", Goal: "g", ParentSessionID: boss.ID, Kind: tasks.SessionKindMission}, human)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		session int64
		usd     float64
		note    string
	}{
		{boss.ID, 0.5, leadSpendNote},
		{boss.ID, 0.25, judgeSpendNote},
		{child.ID, 0.125, leadSpendNote},
		{child.ID, 0.0625, "w1 on task #4"},
		{child.ID, 0.03125, VerifierSpendPrefix + "w2 on task #4"},
	} {
		if _, err := st.AddSessionSpend(bg, "default", s.session, s.usd, s.note, human); err != nil {
			t.Fatal(err)
		}
	}
	// a verifier's run accounted as a reservation is charged when the reservation ends (tasks.reservation_end.go)
	if _, err := db.DB.Exec(`INSERT INTO task_session_events (session_id, at, actor, kind, note) VALUES (?, ?, 'v2-t4', 'spend', '$0.015625 (reservation #3 of v2-t4, ended)')`,
		child.ID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	rec, err := Build(bg, db.DB, "default", boss.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{RoleBoss: 0.5, RoleJudge: 0.25, RoleLead: 0.125, RoleWorker: 0.0625, RoleVerifier: 0.03125 + 0.015625}
	for role, usd := range want {
		if rec.CostUSD[role] != usd {
			t.Errorf("%s: $%v, want $%v (all: %v)", role, rec.CostUSD[role], usd, rec.CostUSD)
		}
	}
	if rec.GoalReached || rec.Turns != 0 || len(rec.ToolErrors) != 0 {
		t.Errorf("a run with no task and no turn: %+v", rec)
	}
	// the same session read as a mission of its own: its lead is a lead, not a boss
	rec, err = Build(bg, db.DB, "default", child.ID, time.Now())
	if err != nil || rec.CostUSD[RoleBoss] != 0 || rec.CostUSD[RoleLead] != 0.125 {
		t.Fatalf("%+v %v", rec, err)
	}
}

// The longest stall runs to now while the run is open, and to its last change once it is closed.
func TestTheLongestStallEndsAtNowOrAtTheClose(t *testing.T) {
	db := testdb.Open(t)
	st := tasks.NewStore(db.DB)
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	clock := start
	st.SetClock(func() time.Time { return clock })
	se, err := st.CreateSession(bg, "default", tasks.SessionInput{Title: "m", Goal: "g", Kind: tasks.SessionKindMission}, human)
	if err != nil {
		t.Fatal(err)
	}
	clock = start.Add(10 * time.Second)
	if _, err := st.AddSessionSpend(bg, "default", se.ID, 1, "w1 on task #1", human); err != nil { // spend is no change
		t.Fatal(err)
	}
	if rec, _ := Build(bg, db.DB, "default", se.ID, start.Add(time.Minute)); rec.LongestStallSeconds != 60 {
		t.Fatalf("open: %d", rec.LongestStallSeconds)
	}
	clock = start.Add(20 * time.Second)
	if _, err := st.StopSession(bg, "default", se.ID, human); err != nil {
		t.Fatal(err)
	}
	rec, err := Build(bg, db.DB, "default", se.ID, start.Add(time.Hour))
	if err != nil || rec.LongestStallSeconds != 20 || rec.GoalReached {
		t.Fatalf("stopped: %+v %v", rec, err)
	}
}

// An open-ended run's boss session stays open after the run stopped or began its finish: the record ends the run at its
// stop, and its goal is reached only when its finish committed (the operator verified every criterion).
func TestAnOpenEndedRunEndsAtItsStopAndReachesItsGoalWhenItsFinishCommits(t *testing.T) {
	db := testdb.Open(t)
	st := tasks.NewStore(db.DB)
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return start })
	boss, err := st.CreateSession(bg, "default", tasks.SessionInput{Title: "boss", Goal: "ship it", Kind: tasks.SessionKindMission}, human)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1, state = 'running' WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', 'running', x'00')`); err != nil {
		t.Fatal(err)
	}
	later := start.Add(time.Hour)
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || rec.GoalReached || rec.LongestStallSeconds != 3600 {
		t.Fatalf("a running run: %+v %v", rec, err)
	}
	// the boss's finish.begin stops the run 30 seconds in; the session itself stays running
	if _, err := db.DB.Exec(`UPDATE doomsday_runs SET state = 'stop-requested', intent_at = ?, cause = 'finish' WHERE profile = 'default' AND generation = 1`,
		start.Add(30*time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || rec.GoalReached || rec.LongestStallSeconds != 30 {
		t.Fatalf("a run that stopped, its finish not committed: %+v %v", rec, err)
	}
	if _, err := db.DB.Exec(`INSERT INTO doomsday_audit (profile, generation, seq, kind, payload, prev, mac) VALUES ('default', 1, 9, 'finish.commit', '{}', x'00', x'00')`); err != nil {
		t.Fatal(err)
	}
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || !rec.GoalReached || rec.LongestStallSeconds != 30 {
		t.Fatalf("a finished run: %+v %v", rec, err)
	}
	// the commit of another generation is not this run's
	if _, err := db.DB.Exec(`UPDATE task_sessions SET doomsday_generation = 2 WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || rec.GoalReached {
		t.Fatalf("another generation's commit: %+v %v", rec, err)
	}
}

// The boss's request for the host's finish check (#1816) is a change of the run: the turn that made it is not idle, though
// the run's stop comes with the check, after the turn. A request of another generation is not this run's.
func TestAFinishRequestIsAChangeOfTheRun(t *testing.T) {
	db := testdb.Open(t)
	st := tasks.NewStore(db.DB)
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return start })
	boss, err := st.CreateSession(bg, "default", tasks.SessionInput{Title: "boss", Goal: "ship it", Kind: tasks.SessionKindMission}, human)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO ai_chat_conversations (id, profile_id, backend, created_at, updated_at) VALUES ('conv-boss', 'default', 'x', '', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1, state = 'running', conversation_id = 'conv-boss' WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', 'running', x'00')`); err != nil {
		t.Fatal(err)
	}
	stamp := func(d time.Duration) string { return start.Add(d).Format(time.RFC3339Nano) }
	if _, err := db.DB.Exec(`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, prompt, status, created_at, updated_at) VALUES ('t1', 'conv-boss', 'default', 'wake', 'completed', ?, ?)`,
		stamp(10*time.Second), stamp(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	request := func(gen, seq int64) {
		t.Helper()
		payload := fmt.Sprintf("round=1 at=%d subject=/work", start.Add(15*time.Second).Unix())
		if _, err := db.DB.Exec(`INSERT INTO doomsday_audit (profile, generation, seq, kind, payload, prev, mac) VALUES ('default', ?, ?, 'finish-check-request', ?, x'00', x'00')`,
			gen, seq, payload); err != nil {
			t.Fatal(err)
		}
	}
	later := start.Add(time.Hour)
	request(2, 1)
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || rec.Turns != 1 || rec.IdleWakes != 1 {
		t.Fatalf("another generation's request: %+v %v", rec, err)
	}
	request(1, 1)
	if rec, err := Build(bg, db.DB, "default", boss.ID, later); err != nil || rec.Turns != 1 || rec.IdleWakes != 0 {
		t.Fatalf("the turn that asked for the finish: %+v %v", rec, err)
	}
}
