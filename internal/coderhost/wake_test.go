package coderhost

import (
	"context"
	"testing"
	"time"
)

// A command is picked up long before the next pass is due.
func TestRunWakesForANewCommand(t *testing.T) {
	h, l, st := newHost(t)
	h.Poll, h.WakePoll = time.Hour, 5*time.Millisecond
	started := make(chan struct{}, 1)
	l.onStart = func() { started <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	time.Sleep(100 * time.Millisecond) // past the first pass
	send(t, st, "c", "t1", "hello")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the command waited for the next pass")
	}
}

// A mission send waits for its confirmation to be recorded before it wakes a pass.
func TestMissionSendWakesOnceSettled(t *testing.T) {
	_, _, st := newHost(t)
	clock := time.Date(2026, 10, 26, 9, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return clock }
	if _, ready := st.newestCommand(); ready {
		t.Fatal("ready with an empty queue")
	}
	c, err := st.Enqueue(Command{ProfileID: "p", ConversationID: "c", Kind: KindSend, TurnID: "t1", Message: "go", WantsMission: true})
	if err != nil {
		t.Fatal(err)
	}
	if id, ready := st.newestCommand(); ready || id != c.ID {
		t.Fatalf("just queued: %d %v", id, ready)
	}
	clock = clock.Add(missionSettle)
	if id, ready := st.newestCommand(); !ready || id != c.ID {
		t.Fatalf("settled: %d %v", id, ready)
	}
}
