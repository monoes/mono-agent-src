package ai

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCreateTurnWithHolderRefusesActiveRegardlessOfOwnerAndReapsDead(t *testing.T) {
	s, _ := newChatEventStore(t)
	conv, err := s.CreateConversation("p1", "agent", "general", "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}

	orig := isTurnProcessAlive
	defer func() { isTurnProcessAlive = orig }()
	alivePIDs := map[int]bool{11111: true}
	isTurnProcessAlive = func(pid int, _ string) bool { return alivePIDs[pid] }

	// 1. Live turn with empty owner still refuses a second turn (even with empty or same owner).
	if _, _, err := s.CreateTurnWithHolder(conv.ID, "p1", "t-1", "", "first", 11111, "stamp-1"); err != nil {
		t.Fatalf("CreateTurnWithHolder(t-1): %v", err)
	}
	if _, _, err := s.CreateTurnWithHolder(conv.ID, "p1", "t-2", "", "second", 22222, "stamp-2"); !errors.Is(err, ErrTurnOwnedByOtherInstance) {
		t.Fatalf("CreateTurnWithHolder(t-2) while t-1 alive: err = %v, want ErrTurnOwnedByOtherInstance", err)
	}

	// 2. ReconcileActiveTurns skips t-1 because its holder process is alive.
	rec, errs := s.ReconcileActiveTurns("other-instance")
	if len(errs) != 0 || len(rec) != 0 {
		t.Fatalf("ReconcileActiveTurns while alive: rec=%d errs=%v, want 0", len(rec), errs)
	}

	// 3. Once holder dies, CreateTurnWithHolder clears the dead turn on the spot and admits t-2.
	alivePIDs[11111] = false
	alivePIDs[22222] = true
	t2, existed, err := s.CreateTurnWithHolder(conv.ID, "p1", "t-2", "inst-2", "second", 22222, "stamp-2")
	if err != nil || existed || t2.ID != "t-2" || t2.Reason != "" {
		t.Fatalf("CreateTurnWithHolder(t-2) after t-1 died: turn=%+v existed=%v err=%v", t2, existed, err)
	}
	t1, err := s.GetTurn("t-1", "p1")
	if err != nil || t1.Status != "interrupted" {
		t.Fatalf("GetTurn(t-1) after auto-reap: turn=%+v err=%v, want interrupted", t1, err)
	}

	// 4. Once t-2 dies, ReconcileActiveTurns marks it interrupted.
	alivePIDs[22222] = false
	rec, errs = s.ReconcileActiveTurns("other-instance")
	if len(errs) != 0 || len(rec) != 1 || rec[0].ID != "t-2" {
		t.Fatalf("ReconcileActiveTurns after t-2 died: rec=%+v errs=%v", rec, errs)
	}
}

func TestCreateTurnConcurrentAdmitsOnlyOne(t *testing.T) {
	s, _ := newChatEventStore(t)
	conv, err := s.CreateConversation("p1", "agent", "general", "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		id := "turn-" + string(rune('a'+i))
		go func(turnID string) {
			defer wg.Done()
			if _, existed, err := s.CreateTurn(conv.ID, "p1", turnID, "same-owner", "hi"); err == nil && !existed {
				admitted.Add(1)
			}
		}(id)
	}
	wg.Wait()
	if got := admitted.Load(); got != 1 {
		t.Fatalf("concurrent CreateTurn admitted %d turns, want exactly 1", got)
	}
}
