package coderhost

import (
	"strings"
	"testing"
	"time"
)

// After a clean turn of a mission lead that moved the mission, with work still open, the next turn is queued a minute
// after that turn ended, not an interval later (#1826).
func TestLeadNextTurnComesAMinuteAfterACleanTurnThatMovedTheMission(t *testing.T) {
	h, _, st := newHost(t)
	se, ts := leadOf(t, st, true)
	h.checkinPass(t0) // the first look: the baseline
	finishFirstTask(t, ts, se)
	masterTurn(t, st, "person-1", "completed", t0.Add(4*time.Minute))
	h.checkinPass(t0.Add(4*time.Minute + 30*time.Second))
	if n := len(checkins(t, st)); n != 0 {
		t.Fatalf("queued before the minimum gap: %d", n)
	}
	h.checkinPass(t0.Add(5*time.Minute + time.Second))
	got := checkins(t, st)
	if len(got) != 1 || !strings.Contains(got[0].Message, "moved the mission") {
		t.Fatalf("no next turn a minute after a turn that moved the mission: %+v", got)
	}

	// That turn ends cleanly too, but moves nothing: the next waits for the interval as before.
	if _, err := st.db.Exec(`UPDATE coder_session_commands SET status = 'done' WHERE id = ?`, got[0].ID); err != nil {
		t.Fatal(err)
	}
	masterTurn(t, st, got[0].TurnID, "completed", t0.Add(8*time.Minute))
	h.checkinPass(t0.Add(10 * time.Minute))
	if n := len(checkins(t, st)); n != 0 {
		t.Fatalf("a turn that moved nothing got a next turn at once: %d", n)
	}
}

func TestLeadNextTurnNeedsACleanTurnAndProgress(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		progress bool
	}{{"failed", "failed", true}, {"interrupted", "interrupted", true}, {"cancelled", "cancelled", true}, {"no progress", "completed", false}} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, st := newHost(t)
			se, ts := leadOf(t, st, true)
			h.checkinPass(t0)
			if tc.progress {
				finishFirstTask(t, ts, se)
			}
			masterTurn(t, st, "person-1", tc.status, t0.Add(4*time.Minute))
			h.checkinPass(t0.Add(6 * time.Minute))
			if n := len(checkins(t, st)); n != 0 {
				t.Fatalf("queued early: %d", n)
			}
		})
	}
}

// The check-in limit bounds the early turns like any check-in.
func TestLeadNextTurnStopsAtTheCheckinLimit(t *testing.T) {
	h, _, st := newHost(t)
	se, ts := leadOf(t, st, true)
	setSettings(t, st, "m", `{"checkin_limit": 1}`)
	h.checkinPass(t0)
	finishFirstTask(t, ts, se)
	masterTurn(t, st, "checkin-a", "completed", t0.Add(4*time.Minute))
	h.checkinPass(t0.Add(6 * time.Minute))
	if n := len(checkins(t, st)); n != 0 {
		t.Fatalf("queued past the check-in limit: %d", n)
	}
}
