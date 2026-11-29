package tasks

import (
	"context"
	"errors"
	"testing"
)

func stampBoss(ctx context.Context, x Queryer, id int64) error {
	_, err := x.ExecContext(ctx, `UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, id)
	return err
}

// The operator's start of a run starts its boss: a draft with no tasks runs on the charter's basis, in the transaction of the
// stamp. No agent, worker or capture can do it, and nothing they ask is written; a bind that fails or stamps nothing starts nothing.
func TestStartBossSessionIsTheOperatorsAndNeedsTheStamp(t *testing.T) {
	s, _, _ := newTestStore(t)
	boss, err := s.CreateSession(bg, "default", SessionInput{Title: "boss", Kind: SessionKindMission, ConversationID: "conv-boss"}, human)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	bind := func(ctx context.Context, x Queryer) error { called = true; return stampBoss(ctx, x, boss.ID) }
	for name, a := range map[string]Actor{
		"the boss's own lead": {Kind: Agent, Name: "lead-boss", Session: boss.ID, Conversation: "conv-boss"},
		"an agent":            {Kind: Agent, Name: "x"},
		"a capture":           {Kind: Capture},
	} {
		if _, err := s.StartBossSession(bg, "default", boss.ID, a, bind); !errors.Is(err, ErrOperatorOnly) || called {
			t.Fatalf("%s: %v (bind called %t)", name, err, called)
		}
	}
	if _, err := s.StartBossSession(bg, "default", boss.ID, human, func(context.Context, Queryer) error { return nil }); err == nil {
		t.Fatal("a bind that stamped nothing started the session")
	}
	if _, err := s.StartBossSession(bg, "default", boss.ID, human, func(ctx context.Context, x Queryer) error {
		_ = stampBoss(ctx, x, boss.ID)
		return errors.New("the run is not running")
	}); err == nil {
		t.Fatal("a failed bind started the session")
	}
	if se, _ := s.GetSession(bg, "default", boss.ID, human); se.State != SessionDraft || se.Boss || se.ApprovalBasis != "" {
		t.Fatalf("a refused start changed the session: %+v", se)
	}
	se, err := s.StartBossSession(bg, "default", boss.ID, human, bind)
	if err != nil || se.State != SessionRunning || !se.Boss || se.ApprovalBasis != ApprovalCharter || se.ApprovedBy != human.Label() || se.Counts.Total != 0 {
		t.Fatalf("the operator's start: %+v %v", se, err)
	}
}

// Only an open top-level mission session can be a run's boss.
func TestStartBossSessionRefusesAChildAndABoard(t *testing.T) {
	s, _, _ := newTestStore(t)
	root, err := s.CreateSession(bg, "default", SessionInput{Title: "root", Kind: SessionKindMission, BudgetUSD: 10, MaxTasks: 5}, human)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := s.CreateSession(bg, "default", SessionInput{Title: "kid", Kind: SessionKindDirection, ParentSessionID: root.ID, BudgetUSD: 1, MaxTasks: 1}, human)
	if err != nil {
		t.Fatal(err)
	}
	board, err := s.CreateSession(bg, "default", SessionInput{Title: "board"}, human)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{kid.ID, board.ID} {
		if _, err := s.StartBossSession(bg, "default", id, human, func(ctx context.Context, x Queryer) error { return stampBoss(ctx, x, id) }); err == nil {
			t.Fatalf("session %d was started as a boss", id)
		}
	}
}
