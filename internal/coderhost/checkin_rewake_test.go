package coderhost

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// stuckLead makes "m" a lead with open work whose last turn (the person's) ended at t0, and records the first look.
func stuckLead(t *testing.T, h *Host, st *Store) (tasks.Session, *tasks.Store) {
	t.Helper()
	se, ts := leadOf(t, st, true)
	masterTurn(t, st, "person-0", "completed", t0)
	h.checkinPass(t0.Add(2 * time.Minute))
	if n := len(checkins(t, st)); n != 0 {
		t.Fatalf("first sight queued %d", n)
	}
	return se, ts
}

// ran says the queued check-in ran and ended at at.
func ran(t *testing.T, st *Store, turn string, at time.Time) {
	t.Helper()
	if _, err := st.db.Exec(`UPDATE coder_session_commands SET status = 'done'`); err != nil {
		t.Fatal(err)
	}
	masterTurn(t, st, turn, "completed", at)
}

func wantRewake(t *testing.T, st *Store, n int) {
	t.Helper()
	got := checkins(t, st)
	if len(got) != 1 {
		t.Fatalf("retry %d: check-ins = %d", n, len(got))
	}
	if want := "retry " + string(rune('0'+n)) + " of 3"; !strings.Contains(got[0].Message, want) {
		t.Fatalf("retry %d: message lacks %q:\n%s", n, want, got[0].Message)
	}
}

func wantNone(t *testing.T, st *Store, why string) {
	t.Helper()
	if n := len(checkins(t, st)); n != 0 {
		t.Fatalf("%s: %d check-in(s) queued", why, n)
	}
}

func stalledItems(t *testing.T, st *Store) []PersonItem {
	t.Helper()
	items, err := st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	var out []PersonItem
	for _, it := range items {
		if it.Kind == ItemStalledMission {
			out = append(out, it)
		}
	}
	return out
}

// rewakeThrice drives a stuck lead through its three retries (at 15, 30 and 60 minutes after its last turn), switching
// to a new Host before each pass when restart is set. It returns when the third retry's turn ended.
func rewakeThrice(t *testing.T, h *Host, st *Store, restart bool) time.Time {
	t.Helper()
	host := func() *Host {
		if restart {
			return &Host{Store: NewStore(st.db), L: newFakeLauncher()}
		}
		return h
	}
	end := t0
	for i, wait := range RewakeBackoff {
		host().checkinPass(end.Add(wait - time.Minute))
		wantNone(t, st, "before the backoff")
		host().checkinPass(end.Add(wait))
		wantRewake(t, st, i+1)
		if len(stalledItems(t, st)) != 0 {
			t.Fatal("the person was told before the last retry")
		}
		end = end.Add(wait + 4*time.Minute)
		ran(t, st, "checkin-r"+string(rune('1'+i)), end)
	}
	return end
}

func TestAStuckLeadIsWokenAt15_30_60ThenStopsAndTellsThePerson(t *testing.T) {
	h, _, st := newHost(t)
	se, _ := stuckLead(t, h, st)
	end := rewakeThrice(t, h, st, false)
	for _, at := range []time.Duration{2 * time.Minute, 2 * time.Hour, 24 * time.Hour} {
		h.checkinPass(end.Add(at))
		wantNone(t, st, "after the third retry")
	}
	items := stalledItems(t, st)
	if len(items) != 1 || items[0].RefID != se.ID || items[0].ConversationID != "m" {
		t.Fatalf("stalled items = %+v", items)
	}
}

func TestAHostRestartKeepsTheRewakeCount(t *testing.T) {
	h, _, st := newHost(t)
	stuckLead(t, h, st)
	end := rewakeThrice(t, h, st, true)
	(&Host{Store: NewStore(st.db), L: newFakeLauncher()}).checkinPass(end.Add(3 * time.Hour))
	wantNone(t, st, "a restarted host after the third retry")
	if len(stalledItems(t, st)) != 1 {
		t.Fatal("the person was not told")
	}
}

func TestProgressResetsTheRewakeCountAndClosesTheItem(t *testing.T) {
	h, _, st := newHost(t)
	se, ts := stuckLead(t, h, st)
	end := rewakeThrice(t, h, st, false)
	h.checkinPass(end.Add(2 * time.Minute))
	if len(stalledItems(t, st)) != 1 {
		t.Fatal("setup: no stalled item")
	}
	finishFirstTask(t, ts, se) // progress
	at := end.Add(20 * time.Minute)
	h.checkinPass(at)
	got := checkins(t, st)
	if len(got) != 1 || strings.Contains(got[0].Message, "retry") {
		t.Fatalf("a change did not bring an ordinary check-in: %+v", got)
	}
	if n := len(stalledItems(t, st)); n != 0 {
		t.Fatalf("progress left %d stalled item(s) open", n)
	}
	// The count starts again: the next stall is retried at 15 minutes.
	ran(t, st, "checkin-after", at.Add(time.Minute))
	h.checkinPass(at.Add(time.Minute + RewakeBackoff[0]))
	wantRewake(t, st, 1)
}

func TestAPersonsMessageClosesTheItemAndRestartsTheRetries(t *testing.T) {
	h, _, st := newHost(t)
	stuckLead(t, h, st)
	end := rewakeThrice(t, h, st, false)
	h.checkinPass(end.Add(2 * time.Minute))
	masterTurn(t, st, "person-1", "completed", end.Add(5*time.Minute))
	if n := len(stalledItems(t, st)); n != 0 {
		t.Fatalf("a person's message left %d stalled item(s) open", n)
	}
	h.checkinPass(end.Add(5*time.Minute + RewakeBackoff[0]))
	wantRewake(t, st, 1)
}

func TestAPausedOrDraftLeadIsNeverRewoken(t *testing.T) {
	t.Run("paused", func(t *testing.T) {
		h, _, st := newHost(t)
		se, ts := stuckLead(t, h, st)
		if _, err := ts.PauseSession(context.Background(), "p", se.ID, opActor); err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Duration{16 * time.Minute, 2 * time.Hour, 10 * time.Hour} {
			h.checkinPass(t0.Add(at))
		}
		wantNone(t, st, "a paused mission")
		if len(stalledItems(t, st)) != 0 {
			t.Fatal("a paused mission was reported stalled")
		}
	})
	t.Run("draft", func(t *testing.T) {
		h, _, st := newHost(t)
		leadOf(t, st, false)
		masterTurn(t, st, "person-0", "completed", t0)
		for _, at := range []time.Duration{2 * time.Minute, 16 * time.Minute, 2 * time.Hour, 10 * time.Hour} {
			h.checkinPass(t0.Add(at))
		}
		wantNone(t, st, "a draft mission")
	})
}

// A lead whose check-in turn failed (a rate limit) is retried too: today nothing would wake it again.
func TestALeadIsRewokenAfterAFailedCheckIn(t *testing.T) {
	h, _, st := newHost(t)
	stuckLead(t, h, st)
	h.checkinPass(t0.Add(RewakeBackoff[0]))
	wantRewake(t, st, 1)
	if _, err := st.db.Exec(`UPDATE coder_session_commands SET status = 'done'`); err != nil {
		t.Fatal(err)
	}
	failed := t0.Add(20 * time.Minute)
	masterTurn(t, st, "checkin-f", "failed", failed)
	h.checkinPass(failed.Add(RewakeBackoff[1]))
	wantRewake(t, st, 2)
}
