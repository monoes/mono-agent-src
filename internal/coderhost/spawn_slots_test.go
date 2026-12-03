package coderhost

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// A session a lead spawned frees its slot once its task session ended (#1815): every child that is not stopped counts
// against the lead's max_children, so a finished direction would hold its slot for good and the lead could not spawn
// again after max_children directions.
func TestAFinishedSpawnedSessionFreesItsSlot(t *testing.T) {
	f := newHostFix(t)
	f.h.MissionChildEvery = time.Nanosecond
	cfg := DefaultSettings()
	cfg.MaxChildren = 1
	if err := f.st.SaveSettings("p", f.lead.ConversationID, cfg); err != nil {
		t.Fatal(err)
	}
	first, err := f.spawnSession(req("First direction", f.bigScope()))
	if err != nil {
		t.Fatal(err)
	}
	// its first message is taken and its turn ends: the session is idle
	if err := f.h.Tick(); err != nil {
		t.Fatal(err)
	}
	f.finish()
	if _, err := f.again(f.scope(), req("Second direction", f.bigScope())); !errors.Is(err, ErrLimit) {
		t.Fatalf("a second session while the first one is live: %v (want the max_children limit)", err)
	}
	// While its task session is open the idle session keeps its slot.
	_ = f.h.Tick()
	if x := state(t, f.st, first.ConversationID); x.State == StateStopped {
		t.Fatal("a session whose task session is still open was retired")
	}
	if _, err := f.st.db.Exec(`UPDATE task_sessions SET state = ? WHERE id = ?`, string(tasks.SessionDone), first.TaskSessionID); err != nil {
		t.Fatal(err)
	}
	_ = f.h.Tick()
	if x := state(t, f.st, first.ConversationID); x.State != StateStopped {
		t.Fatalf("the finished session is %s, not retired", x.State)
	}
	if _, err := f.again(f.scope(), req("Second direction", f.bigScope())); err != nil {
		t.Fatalf("a finished session's slot was not freed: %v", err)
	}
}

// A finished session with a message still waiting, or with a live session of its own below it, is not retired yet.
func TestAFinishedSpawnedSessionWithWorkLeftKeepsItsSlot(t *testing.T) {
	f := newHostFix(t)
	f.h.MissionChildEvery = time.Nanosecond
	out, err := f.spawnSession(req("Busy direction", f.bigScope()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.db.Exec(`UPDATE task_sessions SET state = ? WHERE id = ?`, string(tasks.SessionDone), out.TaskSessionID); err != nil {
		t.Fatal(err)
	}
	// The first message has not run: the session is idle with a send queued. Pause it so the pass does not run the send.
	x := state(t, f.st, out.ConversationID)
	x.State = StatePaused
	if err := f.st.SaveSession(x); err != nil {
		t.Fatal(err)
	}
	f.h.retireFinishedSpawns()
	if x := state(t, f.st, out.ConversationID); x.State == StateStopped {
		t.Fatal("a paused session was retired")
	}
	x.State = StateIdle
	if err := f.st.SaveSession(x); err != nil {
		t.Fatal(err)
	}
	f.h.retireFinishedSpawns()
	if x := state(t, f.st, out.ConversationID); x.State == StateStopped {
		t.Fatal("a session with a queued message was retired")
	}
}

// A spawned session's first message that waits for a slot of its master's max_concurrent is kept past the 15 minutes an
// abandoned master's send is kept (#1815); it runs once a sibling's turn ends, and MaxSendAge still bounds it.
func TestASpawnsFirstMessageWaitingForASlotDoesNotExpire(t *testing.T) {
	h, l, st := newHost(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	_, kids := family(t, st, 2)
	setMaxConcurrent(t, st, "m", 1)
	send(t, st, kids[0], "run1", "a long job")
	first := enqueue(t, st, Command{ConversationID: kids[1], Kind: KindSend, TurnID: MasterTurnPrefix + "first", Message: "your goal", Issuer: "m"})
	_ = h.Tick()
	if got := startedConvs(l); len(got) != 1 {
		t.Fatalf("started %q: one slot", got)
	}
	now = now.Add(MaxCheckinAge + 30*time.Minute) // the sibling's turn is still running
	_ = h.Tick()
	if c, _, _ := st.GetCommand(first.ID); c.Status != CmdPending {
		t.Fatalf("a first message waiting for a slot expired: %+v", c)
	}
	l.mu.Lock()
	for _, tn := range l.turns {
		tn.end()
	}
	l.mu.Unlock()
	h.Wait()
	_ = h.Tick()
	if c, _, _ := st.GetCommand(first.ID); c.Status != CmdDone {
		t.Fatalf("the first message did not run once the slot was free: %+v", c)
	}
}

// The open run's governor (ErrDeferred) is waiting for capacity too.
func TestASendTheGovernorDefersDoesNotExpire(t *testing.T) {
	h, _, st := newHost(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	_, kids := family(t, st, 1)
	h.L = deferLauncher{}
	cmd := enqueue(t, st, Command{ConversationID: kids[0], Kind: KindSend, TurnID: MasterTurnPrefix + "first", Message: "your goal", Issuer: "m"})
	_ = h.Tick()
	now = now.Add(MaxCheckinAge + time.Minute)
	_ = h.Tick()
	if c, _, _ := st.GetCommand(cmd.ID); c.Status != CmdPending {
		t.Fatalf("a send the governor deferred expired after 15 minutes: %+v", c)
	}
	now = now.Add(MaxSendAge)
	_ = h.Tick()
	if c, _, _ := st.GetCommand(cmd.ID); c.Status != CmdFailed {
		t.Fatalf("a deferred send outlived MaxSendAge: %+v", c)
	}
}

// deferLauncher has no capacity for any turn, as the governor of an open-ended run with no free slot.
type deferLauncher struct{}

func (deferLauncher) Start(_, _, _, _ string, _ []string, _ string) (Turn, error) {
	return nil, fmt.Errorf("no slot: %w", ErrDeferred)
}
func (deferLauncher) Adopt(int, string) Turn   { return nil }
func (deferLauncher) Finish(_, _, _, _ string) {}
