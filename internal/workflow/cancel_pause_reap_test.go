package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func openCancelPauseTestStore(t *testing.T) (*SQLiteWorkflowStore, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stmts := []string{
		`CREATE TABLE workflows (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT DEFAULT '',
			is_active INTEGER DEFAULT 0,
			version INTEGER DEFAULT 1,
			profile_id TEXT DEFAULT 'default',
			settings_json TEXT DEFAULT '{}',
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE workflow_executions (
			id TEXT PRIMARY KEY,
			workflow_id TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'QUEUED',
			trigger_type TEXT DEFAULT 'manual',
			trigger_data TEXT DEFAULT '{}',
			started_at TIMESTAMP,
			finished_at TIMESTAMP,
			error_message TEXT DEFAULT '',
			profile_id TEXT DEFAULT 'default',
			pid INTEGER DEFAULT 0,
			resume_state TEXT DEFAULT '',
			resume_after TIMESTAMP,
			workflow_version INTEGER DEFAULT 0,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE hil_pending (
			id TEXT PRIMARY KEY,
			execution_id TEXT NOT NULL,
			status TEXT DEFAULT 'pending',
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("schema %s: %v", q, err)
		}
	}
	return NewSQLiteWorkflowStore(db), db
}

func TestSetExecutionWaitingDoesNotOverwriteCancelled(t *testing.T) {
	s, db := openCancelPauseTestStore(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO workflows (id, name) VALUES ('wf-1', 'W')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO workflow_executions (id, workflow_id, status) VALUES ('ex-1', 'wf-1', 'CANCELLED')`); err != nil {
		t.Fatal(err)
	}

	err := s.SetExecutionWaiting(ctx, "ex-1", `{"completed_nodes":{}}`)
	if !errors.Is(err, ErrExecutionCancelled) {
		t.Fatalf("SetExecutionWaiting on CANCELLED = %v, want ErrExecutionCancelled", err)
	}
	st, err := s.GetExecutionStatus(ctx, "ex-1")
	if err != nil || st != "CANCELLED" {
		t.Fatalf("status = %q (err=%v), want CANCELLED", st, err)
	}
	ids, err := s.ListResumableExecutions(ctx)
	if err != nil || len(ids) != 0 {
		t.Fatalf("ListResumableExecutions = %v (err=%v), want empty", ids, err)
	}
}

func TestFinishChecksContextCancelledBeforePause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := &stubStore{}
	r := &runner{
		ctx:       ctx,
		exec:      &WorkflowExecution{ID: "ex-cancel-pause"},
		store:     store,
		logger:    zerolog.Nop(),
		nodeState: map[string]json.RawMessage{},
	}
	task := &nodeTask{
		ctx:      ctx,
		node:     WorkflowNode{ID: "n1", Name: "HIL"},
		execNode: &WorkflowExecutionNode{ID: "en1"},
		execErr:  ErrNodePaused,
	}
	paused, err := r.finish(task)
	if paused {
		t.Fatal("finish returned paused=true on cancelled context, want false")
	}
	if !errors.Is(err, ErrExecutionCancelled) && !errors.Is(err, context.Canceled) {
		t.Fatalf("finish err = %v, want ErrExecutionCancelled or context.Canceled", err)
	}
}

func TestReapStaleRunningExecutionsSparesActiveIDs(t *testing.T) {
	s, db := openCancelPauseTestStore(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO workflows (id, name) VALUES ('wf-1', 'W')`); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-25 * time.Hour)
	self := os.Getpid()
	for _, id := range []string{"live-long", "zombie-self"} {
		if _, err := db.Exec(
			`INSERT INTO workflow_executions (id, workflow_id, status, started_at, pid) VALUES (?, 'wf-1', 'RUNNING', ?, ?)`,
			id, old, self,
		); err != nil {
			t.Fatal(err)
		}
	}

	reaped, err := s.ReapStaleRunningExecutions(ctx, time.Now().UTC().Add(-24*time.Hour), "live-long")
	if err != nil {
		t.Fatalf("ReapStaleRunningExecutions: %v", err)
	}
	if len(reaped) != 1 || reaped[0] != "zombie-self" {
		t.Fatalf("reaped = %v, want [zombie-self]", reaped)
	}
	if st, err := s.GetExecutionStatus(ctx, "live-long"); err != nil || st != "RUNNING" {
		t.Fatalf("live-long status = %q (err=%v), want RUNNING", st, err)
	}
	if st, err := s.GetExecutionStatus(ctx, "zombie-self"); err != nil || st != "FAILED" {
		t.Fatalf("zombie-self status = %q (err=%v), want FAILED", st, err)
	}
}
