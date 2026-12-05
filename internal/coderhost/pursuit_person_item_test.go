package coderhost

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/missionpursuit"
	"github.com/monoes/mono-agent/internal/missionpursuit/verifier"
)

// #1833: a pursuit that waits for the person tells them with a person item (the app chimes and notifies on a new one), one per
// wait: a new reason is a new item, and the item goes when the wait ends.

func (w *cworld) waitItems() []PersonItem {
	w.t.Helper()
	all, err := w.st.OpenPersonItems("p")
	if err != nil {
		w.t.Fatal(err)
	}
	var out []PersonItem
	for _, it := range all {
		if it.Kind == ItemPursuitWaiting {
			out = append(out, it)
		}
	}
	return out
}

func TestAGoalCheckWaitingForTheAnswersIsAPersonItemUntilTheyAnswer(t *testing.T) {
	w := awake(t)
	id := w.hostCheck(verifier.OutcomePassedMachine, "", false)
	w.pass()
	w.wait()
	if got := w.waiting(); got != pursuitWaitingAnswer {
		t.Fatalf("waiting = %q", got)
	}
	items := w.waitItems()
	if len(items) != 1 || items[0].RefID != 77 || items[0].ConversationID != "m" {
		t.Fatalf("the person is not told the goal check waits for them: %+v", items)
	}
	w.pass() // the same wait is the same item
	w.wait()
	if again := w.waitItems(); len(again) != 1 || again[0].ID != items[0].ID {
		t.Fatalf("the same wait made a new item: %+v then %+v", items, again)
	}
	w.answer(id, true)
	w.pass()
	w.wait()
	if got := w.waitItems(); len(got) != 0 {
		t.Fatalf("after the person answered the item is still open: %+v", got)
	}
	var n int
	if err := w.st.db.QueryRow(`SELECT COUNT(*) FROM coder_session_person_items WHERE kind = ?`, ItemPursuitWaiting).Scan(&n); err != nil || n != 0 {
		t.Errorf("the item of the ended wait is left in the table: %d %v", n, err)
	}
}

func TestANewReasonToWaitIsANewItem(t *testing.T) {
	w := awake(t)
	w.hostCheck(verifier.OutcomePassedMachine, "", false)
	w.pass()
	w.wait()
	first := w.waitItems()
	if len(first) != 1 {
		t.Fatalf("items = %+v", first)
	}
	w.exec(`UPDATE task_sessions SET budget_usd = 0 WHERE id = 77`) // now no share of the budget can be measured
	w.pass()
	w.wait()
	if got := w.waiting(); got != pursuitWaitingBudget {
		t.Fatalf("waiting = %q", got)
	}
	second := w.waitItems()
	if len(second) != 1 || second[0].ID == first[0].ID {
		t.Fatalf("a new reason to wait kept the old item: %+v then %+v", first, second)
	}
}

func TestOnlyWaitsThePersonMustClearAreItems(t *testing.T) {
	for _, c := range []struct {
		waiting string
		item    bool
	}{
		{"", false}, {pursuitWaitingCheck, false}, {pursuitWaitingMeter, false}, {pursuitWaitingBlocked, false},
		{pursuitWaitingAnswer, true}, {pursuitWaitingChecksUsed, true}, {pursuitWaitingParkRounds, true}, {pursuitWaitingJudge, true},
		{pursuitWaitingSpend, true}, {pursuitWaitingWakes, true}, {pursuitWaitingParked, true}, {pursuitWaitingVerifier, true},
	} {
		if got := pursuitWaitRaisesItem(c.waiting); got != c.item {
			t.Errorf("%q raises an item: %v, want %v", c.waiting, got, c.item)
		}
	}
	if missionpursuit.NeedsOf(false, pursuitWaitingBlocked, true, true) != missionpursuit.NeedsYou {
		t.Error("a blocked task no longer needs the person: its own item is then the only word they get, check it")
	}
}

func TestAPausedPursuitsWaitIsNotAnItem(t *testing.T) {
	w := awake(t)
	w.hostCheck(verifier.OutcomePassedMachine, "", false)
	w.pass()
	w.wait()
	if len(w.waitItems()) != 1 {
		t.Fatal("no item")
	}
	w.pause()
	if got := w.waitItems(); len(got) != 0 {
		t.Fatalf("a paused pursuit's wait is still open: %+v", got)
	}
}

// An item is listed only for the reason it was raised for (#1862). When the recorded reason changes and the old item stays
// (its delete failed, or another writer recorded the reason), the old item is not shown under the new reason; the next gate
// drops it and raises the item of the new reason, which tells the person.
func TestAnItemIsListedOnlyForTheReasonItWasRaisedFor(t *testing.T) {
	w := awake(t)
	w.hostCheck(verifier.OutcomePassedMachine, "", false)
	w.pass()
	w.wait()
	first := w.waitItems()
	if len(first) != 1 || w.waiting() != pursuitWaitingAnswer {
		t.Fatalf("items %+v, waiting %q", first, w.waiting())
	}
	// the reason changed, and the old item was not dropped
	w.exec(`UPDATE mission_pursuit_state SET waiting = ? WHERE session_id = 77`, pursuitWaitingChecksUsed)
	if got := w.waitItems(); len(got) != 0 {
		t.Fatalf("the item of the old reason is listed under the new one: %+v", got)
	}
	w.exec(`UPDATE task_sessions SET budget_usd = 0 WHERE id = 77`) // the gate now records a reason of its own
	w.pass()
	w.wait()
	if got := w.waiting(); got != pursuitWaitingBudget {
		t.Fatalf("waiting = %q", got)
	}
	second := w.waitItems()
	if len(second) != 1 || second[0].ID == first[0].ID {
		t.Fatalf("the gate did not replace the item of the old reason: %+v then %+v", first, second)
	}
}

// The reason the person is told is the host loop's (#1862). The run-time recheck of a queued wake-up does not count that
// wake-up against itself, so at the wake limit it reads one wake-up fewer; its answer is its own and replaces neither the
// recorded reason nor the item, so the person is not told again.
func TestTheRecheckOfAQueuedWakeKeepsTheReasonThePersonWasTold(t *testing.T) {
	w := awake(t)
	w.exec(`UPDATE mission_pursuit_state SET wakes_since = ? WHERE session_id = 77`, missionpursuit.DefaultWakesMax)
	w.pass()
	w.wait()
	first := w.waitItems()
	if got := w.waiting(); got != pursuitWaitingWakes || len(first) != 1 {
		t.Fatalf("waiting %q, items %+v", got, first)
	}
	if why := w.h.pursuitWakeStillAllowed(Session{ProfileID: "p", ConversationID: "m"}, PursuitTurnPrefix+"x"); why == missionpursuit.WaitingWhy(pursuitWaitingWakes) {
		t.Fatalf("the recheck counted the wake-up it decides on against itself: %q", why)
	}
	if got := w.waiting(); got != pursuitWaitingWakes {
		t.Fatalf("the recheck replaced the recorded reason with %q", got)
	}
	w.pass()
	w.wait()
	if again := w.waitItems(); len(again) != 1 || again[0].ID != first[0].ID {
		t.Fatalf("the person was told again of the same wait: %+v then %+v", first, again)
	}
}

// A host whose pursuit loop is off runs no gate, so it drops the pursuit's items when it starts: they do not outlive it.
// The loop makes them again when it runs (#1862).
func TestAHostWithThePursuitLoopOffDropsThePursuitsItems(t *testing.T) {
	w := awake(t)
	w.hostCheck(verifier.OutcomePassedMachine, "", false)
	w.pass()
	w.wait()
	if len(w.waitItems()) != 1 {
		t.Fatal("no item")
	}
	loop := w.h.Pursuit
	w.h.Pursuit = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.h.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.waitItems(); len(got) != 0 {
		t.Fatalf("the items of a pursuit outlive a host whose loop is off: %+v", got)
	}
	w.h.Pursuit = loop
	w.pass()
	w.wait()
	if len(w.waitItems()) != 1 {
		t.Fatal("the loop did not raise the item again")
	}
}
