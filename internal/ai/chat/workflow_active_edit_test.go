package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/workflow"
)

// activeFileWorkflow is an approved, active workflow with a file copy: a
// trigger wired to one step. It returns the store, the file's path and a
// snapshot of everything an edit could change.
func activeFileWorkflow(t *testing.T, db *storage.Database) (*workflow.HybridWorkflowStore, string, func() string) {
	t.Helper()
	dir := t.TempDir()
	files, err := workflow.NewWorkflowFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := workflow.NewHybridWorkflowStore(files, workflow.NewSQLiteWorkflowStore(db.DB))
	ctx := context.Background()
	wf := &workflow.Workflow{ID: "wf-live", Name: "live", ProfileID: "default",
		Nodes: []workflow.WorkflowNode{
			{ID: "start", Type: "trigger.manual", Name: "Start", Config: map[string]interface{}{}},
			{ID: "step", Type: "core.set", Name: "Step", Config: map[string]interface{}{}},
		},
		Connections: []workflow.WorkflowConnection{{ID: "c1", SourceNodeID: "start", SourceHandle: "main", TargetNodeID: "step", TargetHandle: "main"}}}
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if err := store.ApproveDefinition(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkflowActive(ctx, wf.ID, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, wf.ID+".json")
	snapshot := func() string {
		t.Helper()
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out := string(file)
		for _, q := range []string{
			`SELECT group_concat(id||name||is_active||version||updated_at) FROM workflows`,
			`SELECT group_concat(id||config||updated_at) FROM workflow_nodes`,
			`SELECT group_concat(id||source_node_id||target_node_id) FROM workflow_connections`,
			`SELECT COUNT(*) FROM workflow_versions`,
			`SELECT group_concat(definition_hash) FROM workflow_approvals`,
			`SELECT group_concat(file_sha) FROM workflow_file_state`,
		} {
			var v interface{}
			if err := db.DB.QueryRow(q).Scan(&v); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			out += fmt.Sprintf("|%s", v)
		}
		return out
	}
	return store, path, snapshot
}

// An agent edit of an active workflow with a file copy is refused and changes
// nothing: the approved definition keeps running.
func TestAgentEditsOfAnActiveFileWorkflowAreRefused(t *testing.T) {
	backups := t.TempDir()
	old := aiBackupDir
	aiBackupDir = func() (string, error) { return backups, nil }
	t.Cleanup(func() { aiBackupDir = old })

	db := newMonoagentTestDB(t)
	store, _, snapshot := activeFileWorkflow(t, db)
	mt := NewMonoagentTools(db.DB, "", "default")
	mt.SetWorkflowStore(store)
	ct := NewCanvasTools(db.DB, "default")
	ct.SetWorkflowStore(store)
	bare := NewCanvasTools(db.DB, "default") // no store wired
	before := snapshot()

	for _, c := range []struct {
		run        func(string, string) (string, error)
		tool, args string
	}{
		{mt.Execute, "add_workflow_node", `"node_type":"core.set","name":"x"`},
		{mt.Execute, "connect_workflow_nodes", `"source_node_id":"step","target_node_id":"start"`},
		{mt.Execute, "connect_workflow_nodes", `"source_node_id":"start","target_node_id":"step"`},
		{ct.Execute, "create_nodes", `"nodes":[{"node_type":"core.set"}]`},
		{ct.Execute, "update_node_config", `"node_id":"step","config":{"a":"1"}`},
		{ct.Execute, "connect_nodes", `"source_node_id":"step","target_node_id":"start"`},
		{ct.Execute, "disconnect_nodes", `"source_node_id":"start","target_node_id":"step"`},
		{ct.Execute, "delete_nodes", `"node_ids":["step"]`},
		{bare.Execute, "create_nodes", `"nodes":[{"node_type":"core.set"}]`},
	} {
		out, err := c.run(c.tool, `{"workflow_id":"wf-live",`+c.args+`}`)
		if err == nil || !strings.Contains(err.Error(), "is active") || !strings.Contains(err.Error(), "deactivate") {
			t.Errorf("%s: %s %v, want a refusal naming the next step", c.tool, out, err)
		}
		if after := snapshot(); after != before {
			t.Fatalf("%s changed the active workflow:\n%s\n%s", c.tool, before, after)
		}
	}
	if left, _ := os.ReadDir(backups); len(left) != 0 {
		t.Errorf("a refused delete wrote %d backup file(s)", len(left))
	}
	// The person switches it off: the edit goes through.
	if err := store.SetWorkflowActive(context.Background(), "wf-live", false); err != nil {
		t.Fatal(err)
	}
	if _, err := mt.Execute("add_workflow_node", `{"workflow_id":"wf-live","node_type":"core.set","name":"x"}`); err != nil {
		t.Fatalf("an inactive workflow: %v", err)
	}
}

// A workflow without a file copy took agent edits while active before, and
// still does through the tools that existed then; the new connect tool does
// not.
func TestActiveFilelessWorkflowKeepsItsEarlierEdits(t *testing.T) {
	db := newMonoagentTestDB(t)
	seedWorkflowWithNode(t, db, "wf-rows", "node-1", `{}`)
	if _, err := db.DB.Exec(`UPDATE workflows SET is_active = 1 WHERE id = 'wf-rows'`); err != nil {
		t.Fatal(err)
	}
	mt := NewMonoagentTools(db.DB, "", "default")
	ct := NewCanvasTools(db.DB, "default")
	out, err := mt.Execute("add_workflow_node", `{"workflow_id":"wf-rows","node_type":"core.set","name":"x"}`)
	if err != nil {
		t.Fatal(err)
	}
	var added struct {
		ID string `json:"node_id"`
	}
	mustJSON(t, out, &added)
	if _, err := ct.Execute("update_node_config", `{"workflow_id":"wf-rows","node_id":"node-1","config":{"a":"1"}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := mt.Execute("connect_workflow_nodes", `{"workflow_id":"wf-rows","source_node_id":"node-1","target_node_id":"`+added.ID+`"}`); err == nil || !strings.Contains(err.Error(), "is active") {
		t.Fatalf("the new connect tool on an active workflow: %v", err)
	}
	var edges, active int
	if err := db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM workflow_connections WHERE workflow_id = 'wf-rows'), is_active FROM workflows WHERE id = 'wf-rows'`).Scan(&edges, &active); err != nil || edges != 0 || active != 1 {
		t.Fatalf("%d connections, active %d (%v)", edges, active, err)
	}
}
