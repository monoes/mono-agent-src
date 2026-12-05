package doomsday

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/tasks"
)

// checkRig is a finish rig with a running run, its boss recorded and the subject named.
func checkRig(t *testing.T, charter string) (*finRig, int64) {
	t.Helper()
	r := newFinRig(t, charter)
	top := r.topLead(t, "conv-boss")
	r.start(t)
	if err := r.boss(t, top); err != nil {
		t.Fatal(err)
	}
	if _, err := r.fe.subjectRoot(1, r.subject); err != nil {
		t.Fatal(err)
	}
	return r, top
}

const failingCharterJSON = `{"goal":"ship it","limits":{"budget_micro":5000000},
"criteria":[{"kind":"command","command":"echo nope","expected":"hello"},{"kind":"rubric","text":"the docs read well"}],
"pins":{"boss":{"provider":"p","model":"m","version":"1"},"verifier":{"provider":"p","model":"v","version":"2"},"judging_policy":"j1"}}`

// The boss's finish holds the run, checks the criteria on a snapshot, and only on a pass stops the run and starts the
// finish itself (#1816): the person no longer has to run a terminal command for anything to be verified.
func TestTheBossFinishIsCheckedBeforeTheRunStopsAndThenDrivenByTheHost(t *testing.T) {
	r, top := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if r.w.FinishHeld(ctx) {
		t.Fatal("held before any request")
	}
	res, err := r.w.BossFinishBegin(ctx, top)
	if err != nil || !res.Accepted || res.State != "checking" {
		t.Fatalf("%+v %v", res, err)
	}
	if !r.w.FinishHeld(ctx) {
		t.Fatal("the run is not held while its finish waits to be checked")
	}
	if again, err := r.w.BossFinishBegin(ctx, top); err != nil || !again.Accepted || count2(t, r, `SELECT COUNT(*) FROM doomsday_audit WHERE kind = '`+KindFinishRequest+`'`) != 1 {
		t.Fatalf("a repeated request: %+v %v", again, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("stopped before the check: %+v", run)
	}
	line, err := r.fe.DriveFinish(ctx)
	if err != nil || !strings.Contains(line, "passed") {
		t.Fatalf("%q %v", line, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateQuiescent || run.Cause != store.FinishCause {
		t.Fatalf("a passed check did not stop the run for the finish: %+v", run)
	}
	// the host took the finish on: frozen and verified, and waiting for the person on the rubric
	f, err := r.w.Chained().FinishLedger("p1", 1).Facts(ctx)
	if err != nil || f.Round.N != 1 || f.State != "verifying" {
		t.Fatalf("the finish was not driven: %+v %v", f, err)
	}
	if r.placed < 2 {
		t.Fatalf("the criterion ran %d time(s): once in the check and once in the finish", r.placed)
	}
	// nothing more for the host: the rubric is the person's
	if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
		t.Fatalf("a second step: %q %v", line, err)
	}
}

// A failed check does not stop the run: the hold is lifted, the boss is told what failed, and after MaxFinishChecks failed
// checks the boss's finish is refused and the person decides.
func TestAFailedFinishCheckGoesBackToTheBossUpToThreeTimes(t *testing.T) {
	r, top := checkRig(t, failingCharterJSON)
	ctx := context.Background()
	host := coderhost.NewStore(r.w.DB)
	for round := 1; round <= MaxFinishChecks; round++ {
		res, err := r.w.BossFinishBegin(ctx, top)
		if err != nil || !res.Accepted {
			t.Fatalf("round %d: %+v %v", round, res, err)
		}
		line, err := r.fe.DriveFinish(ctx)
		if err != nil || !strings.Contains(line, "failed") || !strings.Contains(line, "c0") {
			t.Fatalf("round %d: %q %v", round, line, err)
		}
		if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
			t.Fatalf("round %d: a failed check stopped the run: %+v", round, run)
		}
		if r.w.FinishHeld(ctx) {
			t.Fatalf("round %d: the run is still held after its check", round)
		}
	}
	cmds, err := host.Pending()
	if err != nil {
		t.Fatal(err)
	}
	var told int
	for _, c := range cmds {
		if c.ConversationID == "conv-boss" && strings.HasPrefix(c.TurnID, coderhost.CheckinTurnPrefix) && strings.Contains(c.Message, "did not pass") && strings.Contains(c.Message, "c0") {
			told++
		}
	}
	if told != MaxFinishChecks {
		t.Fatalf("the boss was told %d time(s), want %d", told, MaxFinishChecks)
	}
	res, err := r.w.BossFinishBegin(ctx, top)
	if err != nil || res.Accepted || !strings.Contains(res.Refused, "person decides") {
		t.Fatalf("a fourth request: %+v %v", res, err)
	}
	if run, _ := r.w.Store.GetRun(ctx, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("the run: %+v", run)
	}
}

// While the finish is checked a turn start of the held conversation waits (deferred, not failed), and starts once the check
// is done; the hold is asked per conversation, so a turn the hold does not name starts at once.
func TestATurnWaitsWhileTheFinishIsChecked(t *testing.T) {
	r := newGovRig(t, "")
	r.start(t)
	held := true
	r.gw.Hold = func(_ context.Context, conv string) bool { return held && conv == "conv-a" }
	if _, err := r.startTurn("a"); !errors.Is(err, coderhost.ErrDeferred) {
		t.Fatalf("a start while the finish is checked: %v, want deferred", err)
	}
	if r.l.count() != 0 || r.liveSlots(t) != 0 {
		t.Fatalf("a held start started %d turn(s), %d slot(s)", r.l.count(), r.liveSlots(t))
	}
	if _, err := r.startTurn("b"); err != nil || r.l.count() != 1 {
		t.Fatalf("a turn the hold does not name: %v (%d started)", err, r.l.count())
	}
	held = false
	if _, err := r.startTurn("a"); err != nil {
		t.Fatalf("after the check: %v", err)
	}
}

// With no subject named, the boss's finish checks the boss's own working folder, and records it as the finish's subject once
// the check passed (#1861: not at the request, so a check that fails leaves the person free to name another).
func TestTheBossFinishChecksTheBossFolderWhenNoSubjectIsNamed(t *testing.T) {
	r := newFinRig(t, finishCharterJSON)
	if _, err := r.w.DB.Exec(`INSERT OR IGNORE INTO profiles (id, name) VALUES ('p1', 'P1')`); err != nil {
		t.Fatal(err)
	}
	a, err := ai.NewAIStore(r.w.DB)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := a.CreateConversationAccess("p1", "agent", "", "claude", "", "m1", "workspace", r.subject, "")
	if err != nil {
		t.Fatal(err)
	}
	top := r.topLead(t, conv.ID)
	r.start(t)
	if err := r.boss(t, top); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if got, err := r.fe.subjectRoot(1, ""); err == nil {
		t.Fatalf("the subject %q was recorded before the check", got)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || !strings.Contains(line, "passed") {
		t.Fatalf("%q %v", line, err)
	}
	if got, err := r.fe.subjectRoot(1, ""); err != nil || got != abs(r.subject) {
		t.Fatalf("the recorded subject is %q (%v), want the boss's folder %q", got, err, r.subject)
	}
}

// Once the finish's stop is proven the run's sessions are stopped (not closed) and the chat gets one message, as after a
// Stop: the boss's session and its directions no longer read as running.
func TestAFinishStopsTheRunsSessionsAndTellsTheChat(t *testing.T) {
	for _, path := range []string{"boss", "operator"} {
		t.Run(path, func(t *testing.T) {
			r, top := checkRig(t, finishCharterJSON)
			ctx := context.Background()
			dir, err := tasks.NewStore(r.w.DB).CreateSession(ctx, "p1", tasks.SessionInput{Title: "dir", Goal: "g", ConversationID: "conv-dir", ParentSessionID: top,
				Kind: tasks.SessionKindDirection, MaxTasks: 1}, tasks.Actor{Kind: tasks.Human, Name: "operator"})
			if err != nil {
				t.Fatal(err)
			}
			var notes []string
			r.fe.W.ChatNote = func(_ context.Context, conv, msg string) error { notes = append(notes, conv+": "+msg); return nil }
			if path == "boss" {
				if res, err := r.fe.BossFinishRequest(ctx); err != nil || !res.Accepted {
					t.Fatalf("%+v %v", res, err)
				}
				if _, err := r.fe.DriveFinish(ctx); err != nil {
					t.Fatal(err)
				}
			} else if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
				t.Fatalf("%+v %v", res, err)
			}
			for _, id := range []int64{top, dir.ID} {
				se, err := tasks.NewStore(r.w.DB).GetSession(ctx, "p1", id, tasks.Actor{Kind: tasks.Human, Name: "operator"})
				if err != nil || se.State != tasks.SessionStopped {
					t.Fatalf("session %d after the finish: %s %v", id, se.State, err)
				}
			}
			if len(notes) != 1 || !strings.HasPrefix(notes[0], "conv-boss: ") || !strings.Contains(notes[0], "finish") {
				t.Fatalf("chat messages: %q", notes)
			}
		})
	}
}

// The finish hold is the run's tree's (#1861): while the boss's request waits for its check, the turns of the boss's chat and
// of the sessions below it wait, and another chat of the same profile does not. Once the check is done nothing is held.
func TestTheFinishHoldsOnlyTheRunsTree(t *testing.T) {
	r, top := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	operator := tasks.Actor{Kind: tasks.Human, Name: "operator"}
	ts := tasks.NewStore(r.w.DB)
	if _, err := ts.CreateSession(ctx, "p1", tasks.SessionInput{Title: "dir", Goal: "g", ConversationID: "conv-dir", ParentSessionID: top,
		Kind: tasks.SessionKindDirection, MaxTasks: 1}, operator); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.CreateSession(ctx, "p1", tasks.SessionInput{Title: "other", Goal: "g", ConversationID: "conv-other", Kind: tasks.SessionKindMission}, operator); err != nil {
		t.Fatal(err)
	}
	holds := func() map[string]bool {
		out := map[string]bool{}
		for _, c := range []string{"conv-boss", "conv-dir", "conv-other", "conv-none", ""} {
			out[c] = r.w.FinishHolds(ctx, c)
		}
		return out
	}
	if got := holds(); got["conv-boss"] || got["conv-dir"] || got["conv-other"] || got["conv-none"] || got[""] {
		t.Fatalf("held before any request: %v", got)
	}
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if got := holds(); !got["conv-boss"] || !got["conv-dir"] || got["conv-other"] || got["conv-none"] || !got[""] {
		t.Fatalf("while the check waits: %v, want the run's tree (and a turn with no chat) held, the other chats not", got)
	}
	if _, err := r.fe.DriveFinish(ctx); err != nil {
		t.Fatal(err)
	}
	if got := holds(); got["conv-boss"] || got["conv-dir"] || got[""] {
		t.Fatalf("after the check: %v", got)
	}
}

// The overview tells a finish the host carries from one the person drives (#1863), so the app words the next step for it:
// the boss's checked finish is the host's, a finish begun with `doomsday finish --begin` is the person's.
func TestTheOverviewSaysWhetherTheHostCarriesTheFinish(t *testing.T) {
	for _, byHost := range []bool{true, false} {
		r, top := checkRig(t, finishCharterJSON)
		ctx := context.Background()
		if byHost {
			if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
				t.Fatalf("%+v %v", res, err)
			}
			if _, err := r.fe.DriveFinish(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
				t.Fatalf("%+v %v", res, err)
			}
			if _, err := r.fe.FinishAdvance(ctx, FinishOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		run, err := r.w.Store.GetRun(ctx, "p1", 1)
		if err != nil {
			t.Fatal(err)
		}
		fi, err := r.w.ReadEngine().FinishOf(ctx, run) // the engine of `doomsday overview`, which the app reads
		if err != nil || fi == nil || fi.Next != FinishNextRubrics || fi.ByHost != byHost {
			t.Fatalf("by host %v: %+v %v", byHost, fi, err)
		}
	}
}

// A verifying finish the host leaves alone (here its evidence is missing, as after a crash before it was recorded) is not said
// to be carried by the host, so the app shows the person the terminal step instead of "nothing to do" (FinishOf sets ByHost from
// hostCarries and the passed check). A finish that waits only for the rubric answers is. Revert proof: hostCarries true for every
// finish turns the first check red.
func TestAFinishTheHostLeavesAloneIsNotCarriedByTheHost(t *testing.T) {
	pins := finish.Charter{Verifier: finish.Pin{Provider: "p", Model: "v", Version: "2", PolicyHash: "j"}, Boss: finish.Pin{Provider: "p", Model: "m", Version: "1", PolicyHash: "j"}}
	stuck := finish.Facts{State: finish.StateVerifying, Charter: pins, Round: finish.Round{N: 1}}
	stuck.Charter.Criteria = []finish.Criterion{{ID: "c1", Hash: "h"}}
	if v := finish.Evaluate(stuck); v.Outcome != finish.Wait || v.Reason != finish.WaitEvidence {
		t.Fatalf("setup: the finish is not one whose evidence is missing: %+v", v)
	}
	if hostAdvances(stuck) || hostCarries(stuck) {
		t.Fatalf("a finish with its evidence missing is carried by the host: %+v", finish.Evaluate(stuck))
	}
	waiting := finish.Facts{State: finish.StateVerifying, Charter: pins, Round: finish.Round{N: 1}}
	waiting.Charter.Criteria = []finish.Criterion{{ID: "r1", Hash: "h", Rubric: true}}
	if len(waiting.WaitingRubrics()) == 0 || !hostCarries(waiting) {
		t.Fatalf("a finish that waits only for the rubric answers is not carried by the host: waiting %v", waiting.WaitingRubrics())
	}
}

// approveRubrics approves every rubric that waits, on the dossier shown, as the app does through `doomsday rubric`.
func approveRubrics(t *testing.T, r *finRig) {
	t.Helper()
	ctx := context.Background()
	items, err := r.fe.RubricList(ctx)
	if err != nil || len(items) == 0 {
		t.Fatalf("no rubric waits: %+v %v", items, err)
	}
	for _, it := range items {
		if err := r.fe.RubricDecide(ctx, it.ID, true, it.Hash, "ok"); err != nil {
			t.Fatal(err)
		}
	}
}

// A finish the host checked and drove to the person's rubrics is taken on by the host once every rubric is answered
// (#1861): the person does not have to run `doomsday finish` after answering in the app. The host advances it once; the
// operator's own `doomsday finish` afterwards finds it finished and commits nothing more.
func TestTheHostFinishesACheckedFinishOnceTheRubricsAreAnswered(t *testing.T) {
	r, top := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || !strings.Contains(line, "passed") {
		t.Fatalf("%q %v", line, err)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
		t.Fatalf("a step while the rubric waits: %q %v", line, err)
	}
	approveRubrics(t, r)
	line, err := r.fe.DriveFinish(ctx)
	if err != nil || !strings.Contains(line, "is finished") {
		t.Fatalf("the step after the answers: %q %v", line, err)
	}
	if f, err := r.w.Chained().FinishLedger("p1", 1).Facts(ctx); err != nil || f.State != "finished" {
		t.Fatalf("the finish: %+v %v", f, err)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
		t.Fatalf("a step after the finish: %q %v", line, err)
	}
	if rep, err := r.fe.FinishAdvance(ctx, FinishOptions{}); err != nil || !rep.Done {
		t.Fatalf("the operator's finish after the host's: %+v %v", rep, err)
	}
	if n := count2(t, r, `SELECT COUNT(*) FROM doomsday_audit WHERE kind = 'finish.commit'`); n != 1 {
		t.Fatalf("%d commits, want 1", n)
	}
}

// When the operator finishes first after the answers, the host's next step finds nothing to do.
func TestTheHostLeavesAFinishTheOperatorAlreadyFinished(t *testing.T) {
	r, top := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if res, err := r.w.BossFinishBegin(ctx, top); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.fe.DriveFinish(ctx); err != nil {
		t.Fatal(err)
	}
	approveRubrics(t, r)
	if rep, err := r.fe.FinishAdvance(ctx, FinishOptions{}); err != nil || !rep.Done {
		t.Fatalf("the operator's finish: %+v %v", rep, err)
	}
	if line, err := r.fe.DriveFinish(ctx); err != nil || line != "" {
		t.Fatalf("the host's step after the operator's finish: %q %v", line, err)
	}
	if n := count2(t, r, `SELECT COUNT(*) FROM doomsday_audit WHERE kind = 'finish.commit'`); n != 1 {
		t.Fatalf("%d commits, want 1", n)
	}
}

// A finish the operator began is the person's to drive, also once its rubrics are answered: the host does not take it on.
func TestTheHostLeavesAnOperatorFinishAfterTheAnswers(t *testing.T) {
	r, _ := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.fe.FinishAdvance(ctx, FinishOptions{}); err != nil {
		t.Fatal(err)
	}
	approveRubrics(t, r)
	if line, err := r.fe.advanceStoppedFinish(ctx); err != nil || line != "" {
		t.Fatalf("the host drove a finish the operator began: %q %v", line, err)
	}
	if f, err := r.w.Chained().FinishLedger("p1", 1).Facts(ctx); err != nil || f.State != "verifying" {
		t.Fatalf("the finish: %+v %v", f, err)
	}
}
