package coderhost

import (
	"testing"
	"time"
)

// A message a master sends to a child waits while the child's own turn runs, which may take far longer than
// the 15 minutes an abandoned one is kept; it runs once the turn is over. Nothing else about it is loosened: the
// master must still be alive and above the child, and nothing is kept past MaxSendAge.
func TestAMasterSendWaitsWhileTheChildsTurnRuns(t *testing.T) {
	h, l, st := newHost(t)
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	m, _ := master(t, st, "coding")
	a := spawn(t, st, m)
	send(t, st, a, "person-1", "a long job")
	if err := h.Tick(); err != nil || len(l.started) != 1 {
		t.Fatalf("the child's turn did not start: %v %v", err, l.started)
	}
	cmd, err := st.SendToChild(m, a, "one more thing")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(MaxCheckinAge + 45*time.Minute) // the turn is still running
	if err := h.Tick(); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.GetCommand(cmd.ID); got.Status != CmdPending {
		t.Fatalf("the master's message was dropped while the child's turn ran: %+v", got)
	}
	l.mu.Lock()
	for _, tn := range l.turns {
		tn.end()
	}
	l.mu.Unlock()
	h.Wait()
	if err := h.Tick(); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.GetCommand(cmd.ID); got.Status != CmdDone {
		t.Fatalf("the message did not run after the turn: %+v", got)
	}
}

// Work nobody is running is still dropped after MaxCheckinAge, and nothing outlives MaxSendAge.
func TestAMasterSendThatNothingRunsForStillExpires(t *testing.T) {
	h, _, st := newHost(t)
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	m, _ := master(t, st, "coding")
	a := spawn(t, st, m)
	// The session is paused: the master's send is held, not run.
	x := state(t, st, a)
	x.State = StatePaused
	if err := st.SaveSession(x); err != nil {
		t.Fatal(err)
	}
	cmd, err := st.SendToChild(m, a, "stale")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(MaxCheckinAge + time.Minute)
	_ = h.Tick()
	if got, _, _ := st.GetCommand(cmd.ID); got.Status != CmdFailed || got.Error != expiredMarker {
		t.Fatalf("an abandoned send was kept: %+v", got)
	}
}
