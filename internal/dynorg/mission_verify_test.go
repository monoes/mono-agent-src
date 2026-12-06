package dynorg

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// verifierActorOf is who a verifier's `task` commands act as: the binding of the mission
// token in its environment, exactly as the CLI verifies it.
func verifierActorOf(t *testing.T, db *sql.DB, env map[string]string) tasks.Actor {
	t.Helper()
	return actorFromEnv(t, db, env)
}

// verdictExec makes the rig's verifiers record a verdict through the store as the bound actor.
func (r *missionRig) verdicts(pass func(task int64) (bool, string)) {
	r.ex.verify = func(ctx context.Context, id int64, o monomind.ExecOptions) (*monomind.TurnResult, error) {
		actor := verifierActorOf(r.t, r.db, o.Env)
		ok, note := pass(id)
		// the verifier's binding lets it comment on the task in Review, which no other agent may
		if _, err := r.store.SessionComment(tbg, "default", actor.Session, id, "ran the checks", actor); err != nil {
			r.t.Errorf("a verifier's comment on its task in Review: %v", err)
		}
		if _, err := r.store.VerifySessionTask(tbg, "default", actor.Session, id, ok, note, actor); err != nil {
			return nil, err
		}
		if !ok {
			// the retry's worker attaches its new commit: evidence from before the failure does not count
			art := tasks.ArtifactInput{Kind: "commit", Ref: "retry-commit-of-" + strconv.FormatInt(id, 10)}
			_, _ = r.store.AddArtifact(tbg, "default", actor.Session, id, art, operator)
		}
		return &monomind.TurnResult{SawDone: true, ResultText: "verdict recorded", StopReason: monomind.StopEndTurn, CostUSD: 0.01, HasCostUSD: true}, nil
	}
}

// reviewed runs the rig's task a to Review through a worker.
func (r *missionRig) toReview(ids ...int64) {
	r.t.Helper()
	// mission_next skips a task that still has a worker, and a verifier's run ends a moment
	// after its verdict sent the task back to Ready: wait for it, or the step may start nothing
	for _, id := range ids {
		id := id
		eventually(r.t, "no worker on the task", func() bool { return r.c.taskWorker(id) == nil })
		// A gate left open by an earlier round lets the worker hand the task back while the step is still running, and the
		// step's last part then starts a verifier for that hand-back on its own (#1826): a test that verifies the task
		// itself would find it taken. Held, the worker hands back only after the step, once released below.
		r.ex.hold(id)
	}
	r.next(r.c)
	r.ex.release(ids...)
	for _, id := range ids {
		r.waitStatus(id, tasks.StatusReview)
		eventually(r.t, "the worker to end", func() bool { return r.c.taskWorker(id) == nil })
	}
}

func (r *missionRig) verify(id int64) (VerifyView, error) {
	r.t.Helper()
	out, err := r.c.Handle(tbg, ToolMissionVerify, json.RawMessage(`{"task_id":`+strconv.FormatInt(id, 10)+`}`))
	var v VerifyView
	if err == nil {
		if e := json.Unmarshal([]byte(out), &v); e != nil {
			r.t.Fatal(e)
		}
	}
	return v, err
}

func TestMissionVerifyStartsADifferentAgentReadOnlyAndBound(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	r.verdicts(func(int64) (bool, string) { return true, "every criterion met" })
	r.toReview(a.ID)
	exMeta := r.ex.models[a.ID]
	v, err := r.verify(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verdict", func() bool { return r.task(a.ID).Verified })
	runs := r.ex.vruns[a.ID]
	if len(runs) != 1 {
		t.Fatalf("verifier runs %d", len(runs))
	}
	o := runs[0]
	if o.Runtime+"/"+o.Model == exMeta || v.SameModel {
		t.Errorf("verifier on %s/%s, executor on %s: want another model", o.Runtime, o.Model, exMeta)
	}
	if o.Access == "full" || o.Access == "" {
		t.Errorf("a verifier is read only, got access %q", o.Access)
	}
	if o.Env["MONOAGENT_TASK_ROLE"] != "verifier" || o.Env["MONOAGENT_TASK_ID"] != strconv.FormatInt(a.ID, 10) || o.Env["MONOAGENT_ACTOR"] != "v1-t1" {
		t.Errorf("verifier env %v", o.Env)
	}
	if !strings.Contains(o.Prompt, "criteria of a") || !strings.Contains(o.Prompt, "report for task") || !strings.Contains(o.Prompt, ToolMissionVerdict) {
		t.Errorf("brief lacks acceptance, the executor's report or the verify command:\n%s", o.Prompt)
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	var by string
	for _, e := range d.Events {
		if e.Kind == "verified" {
			by = e.Actor
		}
	}
	if by != "v1-t1" || r.task(a.ID).Status != tasks.StatusReview {
		t.Fatalf("verified by %q, status %s: a pass marks verified and the operator closes", by, r.task(a.ID).Status)
	}
}

func TestMissionVerifyFailRetriesThenBlocksAndReportsNotes(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	r.verdicts(func(int64) (bool, string) { return false, "criterion 2 not met: the flag is not parsed" })
	r.toReview(a.ID)
	for round := 1; round <= 3; round++ {
		if _, err := r.verify(a.ID); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if round < 3 {
			r.waitStatus(a.ID, tasks.StatusReady)
			if tk := r.task(a.ID); tk.Retries != round || tk.Blocked {
				t.Fatalf("round %d: %+v", round, tk)
			}
			r.toReview(a.ID) // the executor reworks it (its gate is open for good)
			continue
		}
		eventually(t, "blocked", func() bool { return r.task(a.ID).Blocked })
	}
	if tk := r.task(a.ID); tk.Status != tasks.StatusReview || !tk.Blocked || tk.Verified {
		t.Fatalf("after the retry cap: %+v", tk)
	}
	if _, err := r.verify(a.ID); err == nil {
		t.Fatal("a blocked task started another verifier")
	}
	// the lead sees the failure notes in status and in the report
	var rep ReportView
	if err := json.Unmarshal([]byte(r.call(r.c, ToolMissionReport, `{}`)), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Tasks) != 1 || !rep.Tasks[0].Blocked || rep.Tasks[0].Retries != 3 || len(rep.Tasks[0].FailureNotes) == 0 || !strings.Contains(strings.Join(rep.Tasks[0].FailureNotes, "|"), "flag is not parsed") {
		t.Fatalf("report: %+v", rep.Tasks)
	}
}

func TestMissionVerifierBindingCannotTouchOtherTasks(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	other := r.add(spec{title: "other", files: "o.go", exec: ExecLead})
	r.approve()
	var errsMu sync.Mutex
	var errs []error
	r.ex.verify = func(ctx context.Context, id int64, o monomind.ExecOptions) (*monomind.TurnResult, error) {
		act := verifierActorOf(t, r.db, o.Env)
		_, e1 := r.store.SessionClaim(tbg, "default", act.Session, other.ID, act, 0)
		_, e2 := r.store.SessionFinish(tbg, "default", act.Session, id, tasks.Outcome{Result: "x"}, act)
		_, e3 := r.store.VerifySessionTask(tbg, "default", act.Session, other.ID, true, "", act)
		_, e4 := r.store.SessionClaim(tbg, "default", act.Session, id, act, 0)
		errsMu.Lock()
		errs = []error{e1, e2, e3, e4}
		errsMu.Unlock()
		return &monomind.TurnResult{SawDone: true, ResultText: "tried", StopReason: monomind.StopEndTurn}, nil
	}
	r.next(r.c)
	r.ex.release(a.ID)
	r.waitStatus(a.ID, tasks.StatusReview)
	eventually(t, "the worker to end", func() bool { return r.c.taskWorker(a.ID) == nil })
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verifier", func() bool { errsMu.Lock(); defer errsMu.Unlock(); return len(errs) == 4 })
	errsMu.Lock()
	got := errs
	errsMu.Unlock()
	for i, e := range got {
		if e == nil {
			t.Errorf("verifier action %d was allowed", i)
		}
	}
	if tk := r.task(other.ID); tk.Claim == nil || tk.Claim.By != "lead" || tk.Verified {
		t.Fatalf("the other task was touched: %+v", tk)
	}
	if tk := r.task(a.ID); tk.Status != tasks.StatusReview || tk.Claim != nil || tk.Verified {
		t.Fatalf("its own task moved without a verdict: %+v", tk)
	}
	// ended with no verdict: a comment says so and another verifier may start
	eventually(t, "the no-verdict comment", func() bool {
		d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
		for _, e := range d.Events {
			if e.Kind == "comment" && e.Actor == "v1-t1" && strings.Contains(e.Note, "without a verdict") {
				return true
			}
		}
		return false
	})
}

func TestMissionVerifyRefusals(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	b := r.add(spec{title: "b", files: "b.go"})
	r.approve()
	if _, err := r.verify(a.ID); err == nil {
		t.Error("a Ready task was verified")
	}
	if r.ex.vruns[a.ID] != nil {
		t.Error("a verifier ran for a task not in review")
	}
	r.verdicts(func(int64) (bool, string) { return true, "ok" })
	r.toReview(a.ID, b.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "verified", func() bool { return r.task(a.ID).Verified })
	if _, err := r.verify(a.ID); err == nil {
		t.Error("a verified task started another verifier")
	}
	if _, err := r.verify(9999); err == nil {
		t.Error("a task that does not exist")
	}
	if n := len(r.ex.vruns[b.ID]); n != 0 {
		t.Errorf("b was never verified but %d verifiers ran", n)
	}
}

func TestMissionAutoCloseVerifiedThroughTheTool(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	on := true
	if _, err := r.store.UpdateSession(tbg, "default", r.sid, tasks.SessionUpdate{AutoCloseVerified: &on}, operator); err != nil {
		t.Fatal(err)
	}
	r.verdicts(func(int64) (bool, string) { return true, "ok" })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	r.waitStatus(a.ID, tasks.StatusDone)
}

func TestMissionCodeTaskWithoutEvidenceIsGivenBack(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go", noEvidence: true})
	r.approve()
	r.next(r.c)
	r.ex.release(a.ID)
	eventually(t, "the worker to end", func() bool { return r.ex.runCount(a.ID) == 1 && r.c.taskWorker(a.ID) == nil })
	eventually(t, "the task given back", func() bool { tk := r.task(a.ID); return tk.Status == tasks.StatusReady && tk.Claim == nil })
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	var said bool
	for _, e := range d.Events {
		said = said || e.Kind == "comment" && strings.Contains(e.Note, "without evidence")
	}
	if !said || countNotices(r.em, "mission.evidence") != 1 {
		t.Fatalf("no comment/notice about the missing evidence: %+v", d.Events)
	}
	for _, e := range d.Events {
		if e.Kind == "result" {
			t.Fatalf("the task was handed to review: %+v", e)
		}
	}
}

func TestVerifierForPrefersAnotherReadyModel(t *testing.T) {
	s := &Staffer{Roster: []Model{opus, haiku}, Lead: opus}
	if m, same, _ := verifierOf(s, haiku); m.Model != "opus" || same {
		t.Errorf("executor haiku: %+v %v", m, same)
	}
	if m, same, _ := verifierOf(s, opus); m.Model != "haiku" || same {
		t.Errorf("executor opus: %+v %v", m, same)
	}
	if m, same, _ := verifierOf(s, Model{}); m.Model != "haiku" || same {
		t.Errorf("unknown executor counts as the lead: %+v %v", m, same)
	}
	stale := haiku
	stale.Stale = true
	if m, same, _ := verifierOf(&Staffer{Roster: []Model{opus, stale}, Lead: opus}, opus); m.Model != "opus" || !same {
		t.Errorf("only the executor's model is ready: %+v %v", m, same)
	}
}

// The verifier is the ready model nearest the executor's price, at or above it (#1837): a cheap worker's
// task is checked on the next model up, not on the lead's priciest one that comes first in the roster.
func TestVerifierForPicksTheModelNearestTheExecutorsPrice(t *testing.T) {
	lead := Model{Runtime: opus.Runtime, Model: opus.Model, FullAccess: true, Read: true} // the lead's Model carries no price
	s := &Staffer{Roster: []Model{opus, haiku, gpt}, Lead: lead}
	if m, same, _ := verifierOf(s, haiku); m.Key() != gpt.Key() || same {
		t.Errorf("executor haiku: %s %v, want %s (the next model up, not the lead's)", m.Key(), same, gpt.Key())
	}
	if m, _, _ := verifierOf(s, opus); m.Key() != gpt.Key() {
		t.Errorf("executor opus: %s, want %s (the priciest below it, nothing is above)", m.Key(), gpt.Key())
	}
	if m, _, _ := verifierOf(s, Model{}); m.Key() != gpt.Key() {
		t.Errorf("an unknown executor counts as the lead, priced from its roster entry: %s, want %s", m.Key(), gpt.Key())
	}
	unpriced := Model{Runtime: "pi", Model: "x", FullAccess: true, Read: true}
	if m, _, _ := verifierOf(s, unpriced); m.Key() != opus.Key() {
		t.Errorf("an executor with no known price keeps roster order: %s, want %s", m.Key(), opus.Key())
	}
}

// tooled is m taking caller tools at read and full access.
func tooled(m Model) Model { m.CallerTools, m.CallerToolsFull = true, true; return m }

// verifierOf is VerifierFor over the same staffer with every model taking caller tools (the shared
// fixtures take none), so a test looks at the choice of model alone.
func verifierOf(s *Staffer, executor Model) (Model, bool, error) {
	c := *s
	c.Roster = nil
	for _, m := range s.Roster {
		c.Roster = append(c.Roster, tooled(m))
	}
	c.Lead = tooled(s.Lead)
	if executor.Runtime != "" {
		executor = tooled(executor)
	}
	return VerifierFor(&c, executor, true)
}

// Only a model that takes caller tools where the verifier runs can record its verdict, so only such
// a model is picked; with none the choice is refused.
func TestVerifierForPicksOnlyAModelThatTakesTheVerdictTool(t *testing.T) {
	readOnly := opus // takes caller tools at --access read only
	readOnly.CallerTools = true
	fullOnly := haiku // takes caller tools under full access only
	fullOnly.CallerToolsFull = true
	s := &Staffer{Roster: []Model{fullOnly, readOnly}, Lead: gpt}
	if m, _, err := VerifierFor(s, gpt, true); err != nil || m.Key() != readOnly.Key() {
		t.Errorf("with --access read: %s %v, want %s", m.Key(), err, readOnly.Key())
	}
	if m, _, err := VerifierFor(s, gpt, false); err != nil || m.Key() != fullOnly.Key() {
		t.Errorf("without --access read (full access, confined otherwise): %s %v, want %s", m.Key(), err, fullOnly.Key())
	}
	_, _, err := VerifierFor(&Staffer{Roster: []Model{opus, haiku}, Lead: opus}, opus, true)
	if !errors.Is(err, errNoVerdictModel) || !strings.Contains(err.Error(), "caller tools") {
		t.Errorf("no model takes caller tools: %v", err)
	}
	// the executor's own model is the fallback only when it takes them
	if m, same, err := VerifierFor(&Staffer{Roster: []Model{readOnly}, Lead: readOnly}, readOnly, true); err != nil || !same || m.Key() != readOnly.Key() {
		t.Errorf("a lone executor that takes tools: %s %v %v", m.Key(), same, err)
	}
}

// With no model that can record a verdict, mission_verify starts no verifier and spends no attempt:
// the task is blocked for the person with the reason.
func TestMissionVerifyWithNoVerdictModelBlocksForThePerson(t *testing.T) {
	r := newRig(t, rigOpts{noTools: true})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	r.toReview(a.ID)
	_, err := r.verify(a.ID)
	if err == nil || !strings.Contains(err.Error(), "blocked for the person") || !strings.Contains(err.Error(), "caller tools") {
		t.Fatalf("verify: %v", err)
	}
	if tk := r.task(a.ID); !tk.Blocked || tk.Verified || tk.Status != tasks.StatusReview {
		t.Fatalf("task %+v: want blocked in Review", tk)
	}
	if n := r.verifierRuns(a.ID); n != 0 || r.noVerdictComments(a.ID) != 0 {
		t.Fatalf("verifier runs %d, attempts %d: want none", n, r.noVerdictComments(a.ID))
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	for _, e := range d.Events {
		if e.Kind == "comment" && strings.Contains(e.Note, verifierStartedMarker) {
			t.Fatalf("a verifier start was recorded: %+v", e)
		}
	}
}
