package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// A detached run waits for the daemon: no other engine adopts it, it runs the
// browser nowhere, and its mark never reaches the trigger's item.
func TestDetachedRunIsTheDaemonsAndUsesNoBrowser(t *testing.T) {
	store := newFullEngineStore(t)
	var runs int32
	reg := NewNodeTypeRegistry()
	reg.Register("test.count.atomic", func() NodeExecutor { return atomicCountNode{runs: &runs} })
	reg.Register("browser.test", func() NodeExecutor { return atomicCountNode{runs: &runs} })
	oneShot := newTestEngine(t, store, reg)
	daemon := NewWorkflowEngineWithStore(store, store.RawDB(), nil, reg, EngineConfig{AllowAllProfiles: true}, zerolog.Nop())
	t.Cleanup(func() { _ = daemon.Stop() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	daemon.queue.Start(ctx)

	browserWf := createActiveManualWorkflow(t, ctx, oneShot, "browser.test")
	if _, err := oneShot.TriggerWorkflowDetached(ctx, browserWf, nil); !errors.Is(err, ErrDetachedBrowser) {
		t.Fatalf("detaching a workflow with a browser step: %v", err)
	}

	wfID := createActiveManualWorkflow(t, ctx, oneShot, "test.count.atomic")
	execID, err := oneShot.TriggerWorkflowDetached(ctx, wfID, map[string]interface{}{"k": "v"})
	if err != nil {
		t.Fatal(err)
	}
	oneShot.queue.Start(ctx)
	oneShot.adoptQueuedExecutions(ctx)
	time.Sleep(200 * time.Millisecond)
	if st, _ := store.GetExecutionStatus(ctx, execID); st != "QUEUED" {
		t.Fatalf("a short-lived engine took the detached run: %s", st)
	}
	daemon.adoptQueuedExecutions(ctx)
	if st := waitForTerminalStatus(t, store, execID, 15*time.Second); st != "SUCCESS" {
		t.Fatalf("status = %s", st)
	}
	exec, err := store.GetExecution(ctx, execID)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range exec.Nodes {
		for _, it := range n.OutputItems {
			if _, ok := it.JSON[DetachedKey]; ok {
				t.Errorf("node %s hands the engine's mark on: %v", n.NodeID, it.JSON)
			}
		}
	}

	// A browser step the run reaches anyway (a definition read at run time) fails there.
	later, err := oneShot.TriggerWorkflowDetached(ctx, wfID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RawDB().Exec(`UPDATE workflow_nodes SET node_type='browser.test' WHERE workflow_id=? AND node_type='test.count.atomic'`, wfID); err != nil {
		t.Fatal(err)
	}
	before := runs
	daemon.adoptQueuedExecutions(ctx)
	if st := waitForTerminalStatus(t, store, later, 15*time.Second); st != "FAILED" {
		t.Fatalf("status = %s, want FAILED", st)
	}
	exec, _ = store.GetExecution(ctx, later)
	if !strings.Contains(exec.ErrorMessage, "a detached run uses no browser") || runs != before {
		t.Fatalf("error %q, node ran %d more times", exec.ErrorMessage, runs-before)
	}
}
