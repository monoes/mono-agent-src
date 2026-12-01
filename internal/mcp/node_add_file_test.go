package mcp

import (
	"context"
	"strings"
	"testing"
)

// workflow_node_add on a workflow with a file copy (workflow_save, a template,
// the app) shows in workflow_get; it returned a node id and lost the node.
func TestNodeAddReachesAFileBackedWorkflow(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	var saved struct {
		ID string `json:"id"`
	}
	callInto(t, s, "workflow_save", map[string]interface{}{"workflow": map[string]interface{}{
		"name":  "on file",
		"nodes": []map[string]interface{}{{"id": "start", "node_type": "trigger.manual", "name": "Start"}},
	}}, &saved)
	var added struct {
		ID string `json:"node_id"`
	}
	callInto(t, s, "workflow_node_add", map[string]interface{}{"workflow_id": saved.ID, "node_type": "core.set", "name": "added-later"}, &added)
	got := callInto(t, s, "workflow_get", map[string]interface{}{"id": saved.ID}, nil)
	if added.ID == "" || !strings.Contains(got, added.ID) || !strings.Contains(got, "added-later") {
		t.Fatalf("workflow_get does not show node %q: %s", added.ID, got)
	}
}

// On an active workflow with a file copy the node is refused, not lost.
func TestNodeAddRefusesAnActiveFileBackedWorkflow(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	var saved struct {
		ID string `json:"id"`
	}
	callInto(t, s, "workflow_save", map[string]interface{}{"workflow": map[string]interface{}{
		"name":  "on file",
		"nodes": []map[string]interface{}{{"id": "start", "node_type": "trigger.manual", "name": "Start"}},
	}}, &saved)
	if err := s.rt.store.ApproveDefinition(context.Background(), saved.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.rt.store.SetWorkflowActive(context.Background(), saved.ID, true); err != nil {
		t.Fatal(err)
	}
	before := callInto(t, s, "workflow_get", map[string]interface{}{"id": saved.ID}, nil)
	wantErr(t, s, "workflow_node_add", map[string]interface{}{"workflow_id": saved.ID, "node_type": "core.set", "name": "no"}, "is active")
	if after := callInto(t, s, "workflow_get", map[string]interface{}{"id": saved.ID}, nil); after != before {
		t.Fatalf("the active workflow changed:\n%s\n%s", before, after)
	}
}
