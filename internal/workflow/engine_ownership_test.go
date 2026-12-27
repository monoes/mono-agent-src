package workflow

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// TestOneShotEngine_DoesNotResumeOrAdoptOtherRuns is the workflow-engine-1
// regression test: a short-lived engine without AllowAllProfiles must not
// resume WAITING runs started by other engines (same profile or another
// profile) and must not adopt unowned QUEUED (--no-wait) rows. It must still
// resume WAITING runs that it started itself, and ResumeExecution must enforce
// checkWorkflowProfile.
func TestOneShotEngine_DoesNotResumeOrAdoptOtherRuns(t *testing.T) {
	store := newFullEngineStore(t)
	if _, err := store.RawDB().Exec(`ALTER TABLE workflow_executions ADD COLUMN resume_after TIMESTAMP`); err != nil {
		t.Fatalf("add resume_after column: %v", err)
	}
	var runs int32
	reg := NewNodeTypeRegistry()
	reg.Register("test.count.atomic", func() NodeExecutor { return atomicCountNode{runs: &runs} })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Create two active workflows on different profiles.
	daemon := NewWorkflowEngineWithStore(store, store.RawDB(), nil, reg, EngineConfig{AllowAllProfiles: true}, zerolog.Nop())
	t.Cleanup(func() { _ = daemon.Stop() })

	wfA := &Workflow{
		ID: "wf-prof-a", Name: "wf-prof-a", ProfileID: "profile-a",
		Nodes: []WorkflowNode{
			{ID: "t-a", WorkflowID: "wf-prof-a", Type: "trigger.manual", Name: "T"},
			{ID: "n-a", WorkflowID: "wf-prof-a", Type: "test.count.atomic", Name: "N"},
		},
		Connections: []WorkflowConnection{
			{SourceNodeID: "t-a", SourceHandle: "main", TargetNodeID: "n-a", TargetHandle: "main"},
		},
	}
	wfB := &Workflow{
		ID: "wf-prof-b", Name: "wf-prof-b", ProfileID: "profile-b",
		Nodes: []WorkflowNode{
			{ID: "t-b", WorkflowID: "wf-prof-b", Type: "trigger.manual", Name: "T"},
			{ID: "n-b", WorkflowID: "wf-prof-b", Type: "test.count.atomic", Name: "N"},
		},
		Connections: []WorkflowConnection{
			{SourceNodeID: "t-b", SourceHandle: "main", TargetNodeID: "n-b", TargetHandle: "main"},
		},
	}
	for _, wf := range []*Workflow{wfA, wfB} {
		if err := daemon.CreateWorkflow(ctx, wf); err != nil {
			t.Fatal(err)
		}
		if err := store.SetWorkflowActive(ctx, wf.ID, true); err != nil {
			t.Fatal(err)
		}
	}

	// Seed a WAITING run on profile-a, a WAITING run on profile-b, and an
	// unowned QUEUED (--no-wait) run on profile-a — none started by oneShot.
	waitingA := &WorkflowExecution{ProfileID: "profile-a", WorkflowID: wfA.ID, Status: "WAITING", TriggerType: "trigger.manual", ResumeState: `{}`}
	waitingB := &WorkflowExecution{ProfileID: "profile-b", WorkflowID: wfB.ID, Status: "WAITING", TriggerType: "trigger.manual", ResumeState: `{}`}
	queuedA := &WorkflowExecution{ProfileID: "profile-a", WorkflowID: wfA.ID, Status: "QUEUED", TriggerType: "trigger.manual"}
	for _, ex := range []*WorkflowExecution{waitingA, waitingB, queuedA} {
		if err := store.CreateExecution(ctx, ex); err != nil {
			t.Fatal(err)
		}
		if ex.Status == "WAITING" {
			if err := store.SetExecutionWaiting(ctx, ex.ID, ex.ResumeState); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Start a one-shot engine scoped to profile-a.
	oneShot := NewWorkflowEngineWithStore(store, store.RawDB(), nil, reg, EngineConfig{ProfileID: "profile-a"}, zerolog.Nop())
	oneShot.queue.Start(ctx)

	// Run resumeTick and adoptQueuedExecutions on the one-shot engine.
	oneShot.resumeTick(ctx)
	oneShot.adoptQueuedExecutions(ctx)
	time.Sleep(150 * time.Millisecond)

	// Stop the one-shot engine — must not have touched or cancelled any of them.
	_ = oneShot.Stop()

	if st, _ := store.GetExecutionStatus(ctx, waitingA.ID); st != "WAITING" {
		t.Fatalf("same-profile WAITING run taken by one-shot engine: status = %s, want WAITING", st)
	}
	if st, _ := store.GetExecutionStatus(ctx, waitingB.ID); st != "WAITING" {
		t.Fatalf("other-profile WAITING run taken by one-shot engine: status = %s, want WAITING", st)
	}
	if st, _ := store.GetExecutionStatus(ctx, queuedA.ID); st != "QUEUED" {
		t.Fatalf("unowned QUEUED run adopted by one-shot engine: status = %s, want QUEUED", st)
	}
	if got := atomic.LoadInt32(&runs); got != 0 {
		t.Fatalf("one-shot engine ran %d nodes for runs it did not own", got)
	}

	// Direct ResumeExecution must enforce checkWorkflowProfile.
	oneShotCheck := NewWorkflowEngineWithStore(store, store.RawDB(), nil, reg, EngineConfig{ProfileID: "profile-a"}, zerolog.Nop())
	t.Cleanup(func() { _ = oneShotCheck.Stop() })
	if err := oneShotCheck.ResumeExecution(waitingB.ID); err == nil || !strings.Contains(err.Error(), "different profile") {
		t.Fatalf("ResumeExecution on other profile: err = %v, want different profile error", err)
	}

	// A one-shot engine DOES resume a WAITING run that it owns itself.
	ownedA := &WorkflowExecution{ProfileID: "profile-a", WorkflowID: wfA.ID, Status: "WAITING", TriggerType: "trigger.manual", ResumeState: `{}`}
	if err := store.CreateExecution(ctx, ownedA); err != nil {
		t.Fatal(err)
	}
	if err := store.SetExecutionWaiting(ctx, ownedA.ID, ownedA.ResumeState); err != nil {
		t.Fatal(err)
	}
	oneShotCheck.queue.Start(ctx)
	oneShotCheck.ownExecution(ownedA.ID)
	oneShotCheck.resumeTick(ctx)
	if st := waitForTerminalStatus(t, store, ownedA.ID, 10*time.Second); st != "SUCCESS" {
		ex, _ := store.GetExecution(ctx, ownedA.ID)
		t.Fatalf("owned WAITING run status = %s (err=%q), want SUCCESS", st, ex.ErrorMessage)
	}

	// The daemon (AllowAllProfiles) still resumes the remaining WAITING runs
	// and adopts the unowned QUEUED run.
	daemon.queue.Start(ctx)
	daemon.resumeTick(ctx)
	for _, id := range []string{waitingA.ID, waitingB.ID, queuedA.ID} {
		if st := waitForTerminalStatus(t, store, id, 10*time.Second); st != "SUCCESS" {
			t.Fatalf("daemon run %s status = %s, want SUCCESS", id, st)
		}
	}
}
