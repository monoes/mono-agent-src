package dynorg

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The start rules every route to a worker shares. mission_next, mission_assign and
// org_spawn{task_id} all end in missionPrepare, which asks startRefusal: the budget stop,
// the failure cap, the writer file rule, and two hard bounds on how often one task is
// started, so a steered lead cannot loop org_spawn on a failing task (a retry of a task is
// outside the worker cap, and an unlimited budget bounds nothing).

const (
	// defaultSpawnsPerTask is how many workers one task may get in a Conductor's turn.
	defaultSpawnsPerTask = 6
	// maxStartsPerTask is how many workers one task may get in all, across turns. It is
	// counted from the task's stored "assigned" events, so a restart does not reset it.
	maxStartsPerTask = 12
)

func (m *MissionRun) spawnsPerTask() int {
	if m.MaxSpawnsPerTask > 0 {
		return m.MaxSpawnsPerTask
	}
	return defaultSpawnsPerTask
}

// startLimitNote starts the note of a task blocked at maxStartsPerTask.
const startLimitNote = "start limit reached"

// storedStarts counts the workers a task has been given, from its history: missionStarted
// records each as an "assigned" event naming a worker or subagent (the lead's own is not one).
// Only the starts after the task was last blocked at the limit count: the operator unblocking
// it (a move clears the flag) gives it another round.
func storedStarts(events []tasks.Event) int {
	n := 0
	for _, e := range events {
		switch {
		case e.Kind == "blocked" && strings.HasPrefix(e.Note, startLimitNote):
			n = 0
		case e.Kind == "assigned" && (strings.HasPrefix(e.Note, ExecWorker+":") || strings.HasPrefix(e.Note, ExecSubagent+":")):
			n++
		}
	}
	return n
}

// startRefusal is why a task may not be started now ("" = it may), for a start that is not
// the scheduler's own pass.
func (c *Conductor) startRefusal(ctx context.Context, mc *MissionRun, se tasks.Session, t tasks.Task, events []tasks.Event, exec, access string) string {
	if note := c.missionBudget(ctx, se); note != "" {
		return note
	}
	if why := c.failureCap(mc, t); why != "" {
		return why
	}
	writers, err := c.activeWriters(ctx, mc, se.ID)
	if err != nil {
		return "the running writers could not be read: " + err.Error()
	}
	if why := writerOverlap(t, exec, access, writers); why != "" {
		return why
	}
	if exec == ExecLead {
		return ""
	}
	c.msched.mu.Lock()
	c.msched.init()
	turn := c.msched.starts[t.ID]
	c.msched.mu.Unlock()
	if turn >= mc.spawnsPerTask() {
		return fmt.Sprintf("it was started %d times this turn already: read its comments, then replan it or do it yourself", turn)
	}
	if n := storedStarts(events); n >= maxStartsPerTask {
		return c.blockAtStartLimit(ctx, mc, se.ID, t, n)
	}
	return ""
}

// blockAtStartLimit blocks a task that was started as often as one task may be, so that it no longer shows as Ready
// work nobody will start, and tells the person (#1825). The block also raises the person's inbox item for a blocked
// task. It returns the waiting reason.
func (c *Conductor) blockAtStartLimit(ctx context.Context, mc *MissionRun, sid int64, t tasks.Task, n int) string {
	why := fmt.Sprintf("it was started %d times in all (the limit): the operator decides what happens to it", n)
	if t.Status != tasks.StatusReady || t.Blocked {
		return why
	}
	note := fmt.Sprintf("%s: started %d times without finishing; the operator decides what happens to it (move it to unblock it for another round, or drop it)", startLimitNote, n)
	if _, err := mc.Store.BlockReadySessionTask(ctx, mc.ProfileID, sid, t.ID, note, missionActor()); err != nil {
		return why + " (it could not be blocked: " + boundText(err.Error(), 200) + ")"
	}
	c.notice("mission.start_limit", fmt.Sprintf("Task #%d is blocked for you: it was started %d times without finishing. Move it to unblock it for another round, or drop it.", t.ID, n), chatevents.SeverityError)
	return why + "; it is blocked for the operator"
}

func (c *Conductor) failureCap(mc *MissionRun, t tasks.Task) string {
	c.msched.mu.Lock()
	failed := c.msched.failures[t.ID]
	c.msched.mu.Unlock()
	if failed >= mc.attempts() {
		return fmt.Sprintf("its worker failed %d times this turn: read its comments, then replan it or do it yourself", failed)
	}
	return ""
}

func writerOverlap(t tasks.Task, exec, access string, writers []writerClaim) string {
	if !isWriter(exec, access) {
		return ""
	}
	mine := TaskFiles(t.Notes)
	for _, w := range writers {
		if w.task != t.ID && filesOverlap(mine, w.files) {
			return fmt.Sprintf("it touches files that writer #%d works on (or declares none): it waits", w.task)
		}
	}
	return ""
}
