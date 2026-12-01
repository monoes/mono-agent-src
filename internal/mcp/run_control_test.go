package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
)

// Another profile's run is not found by the tools that control one.
func TestRunControlIsProfileScoped(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.set", `{}`, true)
	if _, err := s.rt.db.DB.Exec(`INSERT INTO profiles (id, name, created_at) VALUES ('other','Other','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	seedRun(t, s.rt.db.DB, "ex-theirs", id, "FAILED", "other")
	for _, tool := range []string{"workflow_cancel", "workflow_retry"} {
		if text, err := callNamed(t, s, tool, map[string]interface{}{"execution_id": "ex-theirs"}); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s of another profile's run: %v\n%s", tool, err, text)
		}
	}
}

// workflow_cancel cancels a run, but never as a way to reject a review the
// caller could not reject: a send stays pending and its run waiting.
func TestWorkflowCancelDecidesOnlyTheCallersReviews(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.set", `{}`, true)
	db := s.rt.db.DB
	seedRun(t, db, "ex-send", id, "WAITING", testProfile)
	seedRun(t, db, "ex-plain", id, "WAITING", testProfile)
	seedRun(t, db, "ex-parent", id, "WAITING", testProfile)
	if _, err := db.Exec(`INSERT INTO subworkflow_runs (parent_execution_id, parent_node_id, child_execution_id, item_index, wait) VALUES ('ex-parent','n','ex-send',0,1)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range [][3]string{{"send-1", "ex-send", `{"kind":"send"}`}, {"node-s", "ex-send", `{"outbound":false}`}, {"node-p", "ex-plain", `{"outbound":false}`}} {
		if _, err := db.Exec(`INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, node_config, profile_id)
			VALUES (?, ?, ?, 'n', 'Review', 'pending', ?, ?)`, row[0], row[1], id, row[2], testProfile); err != nil {
			t.Fatal(err)
		}
	}
	status := func(exec string) (st string) {
		if err := db.QueryRowContext(context.Background(), `SELECT status FROM workflow_executions WHERE id=?`, exec).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	for _, exec := range []string{"ex-send", "ex-parent"} {
		_, err := callNamed(t, s, "workflow_cancel", map[string]interface{}{"execution_id": exec})
		if err == nil || !strings.Contains(err.Error(), "send-1") {
			t.Errorf("cancel %s: %v, want the send's refusal", exec, err)
		}
		if status(exec) != "WAITING" || hilStatus(t, db, "send-1") != "pending" || hilStatus(t, db, "node-s") != "pending" {
			t.Errorf("cancel %s changed something: %s, send %s", exec, status(exec), hilStatus(t, db, "send-1"))
		}
	}
	text, err := callNamed(t, s, "workflow_cancel", map[string]interface{}{"execution_id": "ex-plain"})
	if err != nil || status("ex-plain") != "CANCELLED" || hilStatus(t, db, "node-p") != "rejected" || hilStatus(t, db, "send-1") != "pending" {
		t.Fatalf("cancel: %v\n%s (%s)", err, text, status("ex-plain"))
	}
}

// workflow_retry runs a finished execution again, as an agent's run this
// server started, and only for an active workflow.
func TestWorkflowRetry(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.set", `{}`, true)
	db := s.rt.db.DB
	seedRun(t, db, "ex-bad", id, "FAILED", testProfile)
	seedRun(t, db, "ex-live", id, "RUNNING", testProfile)
	if _, err := callNamed(t, s, "workflow_retry", map[string]interface{}{"execution_id": "ex-live"}); err == nil || !strings.Contains(err.Error(), "still RUNNING") {
		t.Errorf("retry of a running run: %v", err)
	}
	text, err := callNamed(t, s, "workflow_retry", map[string]interface{}{"execution_id": "ex-bad", "timeout_seconds": 20})
	if err != nil || !strings.Contains(text, `"retry_of": "ex-bad"`) || !strings.Contains(text, `"SUCCESS"`) {
		t.Fatalf("retry: %v\n%s", err, text)
	}
	var out struct {
		ID string `json:"execution_id"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || !s.startedRun(out.ID) {
		t.Fatalf("the retry is not recorded as this session's run: %v %q", err, out.ID)
	}
	var data string
	if err := db.QueryRow(`SELECT trigger_data FROM workflow_executions WHERE id=?`, out.ID).Scan(&data); err != nil || !strings.Contains(data, `"_ai_caller"`) {
		t.Fatalf("the retry carries no agent mark: %v %s", err, data)
	}
	if err := s.rt.store.SetWorkflowActive(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := callNamed(t, s, "workflow_retry", map[string]interface{}{"execution_id": "ex-bad"}); err == nil || !strings.Contains(err.Error(), "inactive") {
		t.Errorf("retry of an inactive workflow: %v", err)
	}
}

// A run of this server that is cancelled stops: it does not go on and end SUCCESS.
func TestWorkflowCancelStopsARunInFlight(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.wait", `{"duration":40}`, true)
	text, err := callNamed(t, s, "workflow_run", map[string]interface{}{"id": id, "timeout_seconds": 1})
	var run struct {
		ID string `json:"execution_id"`
	}
	if err != nil || json.Unmarshal([]byte(text), &run) != nil || run.ID == "" || !strings.Contains(text, `"timed_out": true`) {
		t.Fatalf("run: %v\n%s", err, text)
	}
	if _, err := callNamed(t, s, "workflow_cancel", map[string]interface{}{"execution_id": run.ID}); err != nil {
		t.Fatal(err)
	}
	text, err = callNamed(t, s, "workflow_status", map[string]interface{}{"execution_id": run.ID, "wait_seconds": 10, "no_items": true})
	if err != nil || !strings.Contains(text, `"status": "CANCELLED"`) {
		t.Fatalf("status: %v\n%s", err, text)
	}
}
