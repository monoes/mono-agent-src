package workflow

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestRecovery_SamePIDOrphanedRowsRecovered verifies workflow-engine-3: when a
// restarted container (e.g. Docker PID 1) starts with the same PID as the
// previous daemon, RUNNING and QUEUED rows stamped with os.Getpid() that are
// not owned by any live engine in this process are recovered and adoptable.
func TestRecovery_SamePIDOrphanedRowsRecovered(t *testing.T) {
	store := newFullEngineStore(t)
	ctx := context.Background()
	self := os.Getpid()

	if _, err := store.db.Exec(`
		INSERT INTO workflow_executions (id, workflow_id, status, trigger_type, resume_state, pid) VALUES
			('run-1',    'wf', 'RUNNING', 'trigger.manual', '',     ?),
			('queued-1', 'wf', 'QUEUED',  'trigger.manual', '',     ?),
			('resume-1', 'wf', 'QUEUED',  'trigger.manual', '{"completedNodes":{}}', ?);
		INSERT INTO workflow_execution_nodes (id, execution_id, node_id, node_name, status, error_message) VALUES
			('n-1', 'run-1', 'step1', 'Step 1', 'RUNNING', '');`, self, self, self); err != nil {
		t.Fatal(err)
	}

	failedIDs, err := store.RecoverStaleExecutions(ctx)
	if err != nil {
		t.Fatalf("RecoverStaleExecutions: %v", err)
	}
	if len(failedIDs) != 1 || failedIDs[0] != "run-1" {
		t.Fatalf("failedIDs = %v, want [run-1]", failedIDs)
	}

	// 1. RUNNING row failed + its RUNNING node failed.
	execRow, err := store.GetExecution(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if execRow.Status != "FAILED" || execRow.ErrorMessage != "recovered: process restart" {
		t.Fatalf("run-1 = %s %q, want FAILED 'recovered: process restart'", execRow.Status, execRow.ErrorMessage)
	}
	if len(execRow.Nodes) != 1 || execRow.Nodes[0].Status != "FAILED" {
		t.Fatalf("run-1 nodes = %+v, want 1 FAILED node", execRow.Nodes)
	}

	// 2. QUEUED row with resume_state flipped back to WAITING.
	var st, rs string
	if err := store.db.QueryRow(`SELECT status, COALESCE(resume_state,'') FROM workflow_executions WHERE id='resume-1'`).Scan(&st, &rs); err != nil {
		t.Fatal(err)
	}
	if st != "WAITING" || rs == "" {
		t.Fatalf("resume-1 = %s resume_state=%q, want WAITING with preserved resume_state", st, rs)
	}

	// 3. Plain QUEUED row released to pid 0 and returned by ListAdoptableExecutions.
	var qPID int
	if err := store.db.QueryRow(`SELECT status, COALESCE(pid,0) FROM workflow_executions WHERE id='queued-1'`).Scan(&st, &qPID); err != nil {
		t.Fatal(err)
	}
	if st != "QUEUED" || qPID != 0 {
		t.Fatalf("queued-1 = %s pid=%d, want QUEUED pid=0", st, qPID)
	}
	ids, err := store.ListAdoptableExecutions(ctx)
	if err != nil {
		t.Fatalf("ListAdoptableExecutions: %v", err)
	}
	if len(ids) != 1 || ids[0] != "queued-1" {
		t.Fatalf("adoptable = %v, want [queued-1]", ids)
	}
}

// TestRecovery_SamePIDLiveInProcessEnginePreserved verifies that a genuinely
// running execution owned by a live engine in this process is NOT touched by
// RecoverStaleExecutions.
func TestRecovery_SamePIDLiveInProcessEnginePreserved(t *testing.T) {
	_, store, liveID := startStopEngine(t, context.Background(), 0, time.Minute)

	if _, err := store.RecoverStaleExecutions(context.Background()); err != nil {
		t.Fatalf("RecoverStaleExecutions: %v", err)
	}
	st, err := store.GetExecutionStatus(context.Background(), liveID)
	if err != nil {
		t.Fatal(err)
	}
	if st != "RUNNING" {
		t.Fatalf("live in-process execution status = %s, want RUNNING", st)
	}
}

// TestPIDReuse_ProcessStartedAfterExecutionRecovered verifies that if a live
// PID belongs to a process started after an execution was created (PID reuse
// after a reboot or PID wrap), RecoverStaleExecutions still recovers the row.
func TestPIDReuse_ProcessStartedAfterExecutionRecovered(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	store := newFullEngineStore(t)
	ctx := context.Background()
	oldCreatedAt := time.Now().UTC().Add(-1 * time.Hour)

	if _, err := store.db.Exec(
		`INSERT INTO workflow_executions (id, workflow_id, status, trigger_type, pid, created_at) VALUES ('reused-1', 'wf', 'RUNNING', 'trigger.manual', ?, ?)`,
		cmd.Process.Pid, oldCreatedAt); err != nil {
		t.Fatal(err)
	}

	if _, err := store.RecoverStaleExecutions(ctx); err != nil {
		t.Fatalf("RecoverStaleExecutions: %v", err)
	}

	st, err := store.GetExecutionStatus(ctx, "reused-1")
	if err != nil {
		t.Fatal(err)
	}
	if st != "FAILED" {
		t.Fatalf("reused-pid execution status = %s, want FAILED", st)
	}
}
