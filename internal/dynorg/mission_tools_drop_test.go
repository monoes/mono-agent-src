package dynorg

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/tasks"
)

// dropRig is a running mission a, b and an integration check on both; a is done and b is blocked.
func dropRig(t *testing.T) (*missionRig, tasks.Task, tasks.Task, tasks.Task) {
	t.Helper()
	r := newRig(t, rigOpts{conv: "conv-drop"})
	a := r.add(spec{title: "a", files: "a.go"})
	b := r.add(spec{title: "b", files: "b.go"})
	it, err := r.store.AddSessionTask(tbg, "default", r.sid, tasks.SessionTaskInput{Title: integrationTitle, Kind: tasks.KindCheck,
		Acceptance: "`go test ./...` exits 0", DependsOn: []int64{a.ID, b.ID}, SuggestedExecutor: ExecLead}, operator)
	if err != nil {
		t.Fatal(err)
	}
	r.approve()
	r.autoClose()
	r.verdicts(func(int64) (bool, string) { return true, "ok" })
	r.work(a.ID) // its mission_next started b's worker too: let it hand b back
	r.ex.release(b.ID)
	r.waitStatus(b.ID, tasks.StatusReview)
	eventually(t, "the worker of b to end", func() bool { return r.c.taskWorker(b.ID) == nil })
	if _, err := r.store.BlockSessionTask(tbg, "default", r.sid, b.ID, "nothing can judge it", operator); err != nil {
		t.Fatal(err)
	}
	return r, a, b, it
}

func (r *missionRig) proposeDrop(args string) (int64, error) {
	r.t.Helper()
	lead := r.conductorFor(Limits{MaxAgents: 20, MaxConcurrent: 5}, r.leadOf("conv-drop"))
	out, err := lead.Handle(tbg, ToolMissionTaskDropPropose, json.RawMessage(args))
	if err != nil {
		return 0, err
	}
	var v struct {
		Proposal int64 `json:"proposal"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Proposal == 0 {
		r.t.Fatalf("result %s: %v", out, err)
	}
	return v.Proposal, nil
}

func (r *missionRig) settleIntegration(id int64) {
	r.t.Helper()
	r.next(r.c)
	lead := tasks.Actor{Kind: tasks.Agent, Name: missionLeadName, Session: r.sid, Task: id}
	if _, err := r.store.SessionFinish(tbg, "default", r.sid, id, tasks.Outcome{Result: "all pass"}, lead); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.verify(id); err != nil {
		r.t.Fatal(err)
	}
	r.waitStatus(id, tasks.StatusDone)
}

func TestDropProposalApprovedByThePersonLetsTheMissionClose(t *testing.T) {
	r, a, b, it := dropRig(t)
	if err := r.tryClose(); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("close over a blocked task: %v", err)
	}
	p, err := r.proposeDrop(`{"task":` + itoa(b.ID) + `,"reason":"the flag is not needed after all"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.task(b.ID); !got.Blocked || got.Status != tasks.StatusReview {
		t.Fatalf("the proposal changed b: %+v", got)
	}
	if err := r.tryClose(); err == nil {
		t.Fatal("the mission closed on a proposal alone")
	}
	if _, _, err := r.store.DropTaskAsPerson(tbg, "default", r.sid, b.ID, p, tasks.Actor{Kind: tasks.Agent, Name: tasks.MissionPlannerName, Session: r.sid, MissionPlanner: true}); !errors.Is(err, tasks.ErrOperatorOnly) {
		t.Fatalf("the lead approved its own proposal: %v", err)
	}
	if _, _, err := r.store.DropTaskAsPerson(tbg, "default", r.sid, b.ID, p, operator); err != nil {
		t.Fatal(err)
	}
	if got := r.withDeps(it.ID); !slices.Equal(got.DependsOn, []int64{a.ID}) {
		t.Fatalf("the integration check waits for %v, want only #%d", got.DependsOn, a.ID)
	}
	r.settleIntegration(it.ID)
	if err := r.tryClose(); err != nil {
		t.Fatalf("the mission cannot close after the drop: %v", err)
	}
}

func TestDropProposalWithAReplacementRewiresTheIntegrationCheck(t *testing.T) {
	r, a, b, it := dropRig(t)
	p, err := r.proposeDrop(`{"task":` + itoa(b.ID) + `,"reason":"b needs another way","replacement":{"title":"b, the other way","acceptance":"` + "`go test ./b`" + ` passes"}}`)
	if err != nil {
		t.Fatal(err)
	}
	_, repl, err := r.store.DropTaskAsPerson(tbg, "default", r.sid, b.ID, p, operator)
	if err != nil || repl == nil {
		t.Fatalf("approve: %v %v", repl, err)
	}
	if got := r.withDeps(it.ID); !slices.Equal(got.DependsOn, []int64{a.ID, repl.ID}) {
		t.Fatalf("the integration check waits for %v, want #%d and the replacement #%d", got.DependsOn, a.ID, repl.ID)
	}
	if repl.Notes != b.Notes || !strings.Contains(repl.Notes, "b.go") {
		t.Fatalf("the replacement lost b's files: %q", repl.Notes)
	}
	if err := r.tryClose(); err == nil {
		t.Fatal("the mission closed before the replacement was done")
	}
}

func TestDropProposalDeniedChangesNothing(t *testing.T) {
	r, a, b, it := dropRig(t)
	if _, err := r.proposeDrop(`{"task":` + itoa(b.ID) + `,"reason":"drop it"}`); err != nil {
		t.Fatal(err)
	}
	if err := r.store.DenyTaskDrop(tbg, "default", r.sid, b.ID, "no, I will fix it", operator); err != nil {
		t.Fatal(err)
	}
	if got := r.task(b.ID); !got.Blocked || got.Status != tasks.StatusReview {
		t.Fatalf("a deny changed b: %+v", got)
	}
	if got := r.withDeps(it.ID); !slices.Equal(got.DependsOn, []int64{a.ID, b.ID}) {
		t.Fatalf("a deny rewired the integration check: %v", got.DependsOn)
	}
	if _, err := r.proposeDrop(`{"task":` + itoa(a.ID) + `,"reason":"done tasks are not dropped"}`); err == nil {
		t.Fatal("a task that is not blocked was proposed for a drop")
	}
}

// withDeps is the task as the plan reads it, with its dependencies.
func (r *missionRig) withDeps(id int64) tasks.Task {
	r.t.Helper()
	plan, err := r.store.PlanOfSession(tbg, "default", r.sid, operator)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, tk := range plan.Tasks {
		if tk.ID == id {
			return tk
		}
	}
	r.t.Fatalf("task #%d is not in the plan", id)
	return tasks.Task{}
}
