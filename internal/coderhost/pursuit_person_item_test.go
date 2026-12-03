package coderhost

import (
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
