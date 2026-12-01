package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/workflow"
)

// fileBackedWorkflow saves a workflow with one trigger through a store that
// keeps a file copy, as `workflow save`, a template and the app do, and
// records the user's approval of it.
func fileBackedWorkflow(t *testing.T, db *storage.Database) (*workflow.HybridWorkflowStore, string) {
	t.Helper()
	files, err := workflow.NewWorkflowFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := workflow.NewHybridWorkflowStore(files, workflow.NewSQLiteWorkflowStore(db.DB))
	wf := &workflow.Workflow{ID: "wf-file", Name: "on file", ProfileID: "default",
		Nodes: []workflow.WorkflowNode{{ID: "start", Type: "trigger.manual", Name: "Start", Config: map[string]interface{}{}}}}
	ctx := context.Background()
	if err := store.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if err := store.ApproveDefinition(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	return store, wf.ID
}

// served is the definition a run reads.
func served(t *testing.T, store *workflow.HybridWorkflowStore, id string) *workflow.Workflow {
	t.Helper()
	wf, err := store.GetWorkflow(context.Background(), id)
	if err != nil || wf == nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return wf
}

// approvedNow reports whether the definition a run reads is one the user
// approved.
func approvedNow(t *testing.T, store *workflow.HybridWorkflowStore, id string) bool {
	t.Helper()
	hash, err := workflow.DefinitionHash(served(t, store, id))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := store.DefinitionApproved(context.Background(), id, hash)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// A node the chat adds or wires on a workflow with a file copy is part of what
// runs, and the changed definition is not approved.
func TestChatEditsReachAFileBackedWorkflow(t *testing.T) {
	db := newMonoagentTestDB(t)
	store, id := fileBackedWorkflow(t, db)
	mt := NewMonoagentTools(db.DB, "", "default")
	mt.SetWorkflowStore(store)
	if !approvedNow(t, store, id) {
		t.Fatal("the saved workflow is not approved to start with")
	}

	out, err := mt.Execute("add_workflow_node", `{"workflow_id":"`+id+`","node_type":"http.request","name":"get","config":{"url":"https://example.test/"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var added struct {
		ID string `json:"node_id"`
	}
	mustJSON(t, out, &added)
	wf := served(t, store, id)
	if len(wf.Nodes) != 2 || wf.Nodes[1].ID != added.ID || wf.Nodes[1].Config["url"] != "https://example.test/" {
		t.Fatalf("the added node is not in the workflow that runs: %+v", wf.Nodes)
	}
	if approvedNow(t, store, id) {
		t.Fatal("a changed definition kept or got an approval")
	}

	if _, err := mt.Execute("connect_workflow_nodes", `{"workflow_id":"`+id+`","source_node_id":"start","target_node_id":"`+added.ID+`"}`); err != nil {
		t.Fatal(err)
	}
	if wf = served(t, store, id); len(wf.Connections) != 1 || wf.Connections[0].TargetNodeID != added.ID || wf.Connections[0].SourceHandle != "main" {
		t.Fatalf("the connection is not in the workflow that runs: %+v", wf.Connections)
	}
	if report, err := mt.Execute("validate_workflow", `{"workflow_id":"`+id+`"}`); err != nil || !strings.Contains(report, `"valid":true`) {
		t.Fatalf("validate: %s %v", report, err)
	}
	if approvedNow(t, store, id) {
		t.Fatal("a changed definition kept or got an approval")
	}
}

// The workflow builder's node tools change what runs too: add, configure,
// wire, unwire and delete.
func TestCanvasEditsReachAFileBackedWorkflow(t *testing.T) {
	backups := t.TempDir()
	old := aiBackupDir
	aiBackupDir = func() (string, error) { return backups, nil }
	t.Cleanup(func() { aiBackupDir = old })

	db := newMonoagentTestDB(t)
	store, id := fileBackedWorkflow(t, db)
	ct := NewCanvasTools(db.DB, "default")
	ct.SetWorkflowStore(store)
	call := func(name, args string) string {
		t.Helper()
		out, err := ct.Execute(name, `{"workflow_id":"`+id+`",`+args+`}`)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}

	var created struct {
		IDs []string `json:"created_node_ids"`
	}
	mustJSON(t, call("create_nodes", `"nodes":[{"node_type":"core.set","name":"set","config":{"a":"1"}}]`), &created)
	node := created.IDs[0]
	call("update_node_config", `"node_id":"`+node+`","config":{"b":"2"}`)
	call("connect_nodes", `"source_node_id":"start","target_node_id":"`+node+`"`)
	wf := served(t, store, id)
	if len(wf.Nodes) != 2 || wf.Nodes[1].Config["a"] != "1" || wf.Nodes[1].Config["b"] != "2" || len(wf.Connections) != 1 {
		t.Fatalf("after create, update and connect: %+v %+v", wf.Nodes, wf.Connections)
	}
	if approvedNow(t, store, id) {
		t.Fatal("a changed definition kept or got an approval")
	}
	if out := call("disconnect_nodes", `"source_node_id":"start","target_node_id":"`+node+`"`); !strings.Contains(out, `"deleted_count":1`) {
		t.Fatalf("disconnect: %s", out)
	}
	if out := call("disconnect_nodes", `"source_node_id":"start","target_node_id":"`+node+`"`); !strings.Contains(out, `"deleted_count":0`) {
		t.Fatalf("disconnect again: %s", out)
	}
	call("connect_nodes", `"source_node_id":"start","target_node_id":"`+node+`"`)
	call("delete_nodes", `"node_ids":["`+node+`"]`)
	if wf = served(t, store, id); len(wf.Nodes) != 1 || len(wf.Connections) != 0 {
		t.Fatalf("after delete: %+v %+v", wf.Nodes, wf.Connections)
	}
	// Back to the approved definition: the approval the user gave it holds, as
	// after any save that restores it.
	if !approvedNow(t, store, id) {
		t.Fatal("the user's approval of the restored definition is gone")
	}
}

// An edit changes the graph only: a name or description saved meanwhile stays.
func TestChatEditKeepsAConcurrentSave(t *testing.T) {
	db := newMonoagentTestDB(t)
	store, id := fileBackedWorkflow(t, db)
	mt := NewMonoagentTools(db.DB, "", "default")
	mt.SetWorkflowStore(store)
	t.Cleanup(func() { beforeWorkflowPublish = nil })
	beforeWorkflowPublish = func() {
		beforeWorkflowPublish = nil
		wf := served(t, store, id)
		next := *wf
		next.Name, next.Description = "renamed meanwhile", "described meanwhile"
		next.Settings = map[string]interface{}{"parallel_branches": true}
		if err := store.SaveWorkflow(context.Background(), &next); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mt.Execute("add_workflow_node", `{"workflow_id":"`+id+`","node_type":"core.set","name":"set"}`); err != nil {
		t.Fatal(err)
	}
	wf := served(t, store, id)
	if wf.Name != "renamed meanwhile" || wf.Description != "described meanwhile" || wf.Settings["parallel_branches"] != true || len(wf.Nodes) != 2 {
		t.Fatalf("after the edit: %q %q %v, %d nodes", wf.Name, wf.Description, wf.Settings, len(wf.Nodes))
	}
}
