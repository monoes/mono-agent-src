package mcp

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
)

// No MCP tool changes or deletes an active workflow: the definition the user approved keeps running,
// and the refusal names the next step.
func TestNoToolChangesAnActiveWorkflow(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	nodes := []map[string]interface{}{
		{"id": "t", "node_type": "trigger.manual", "name": "Trigger", "config": map[string]interface{}{}},
		{"id": "a", "node_type": "core.set", "name": "A", "config": map[string]interface{}{}},
	}
	conns := []map[string]interface{}{{"id": "c-active", "source_node_id": "t", "source_handle": "main", "target_node_id": "a", "target_handle": "main"}}
	doc := map[string]interface{}{"name": "live", "nodes": nodes, "connections": conns}
	var saved savedWorkflow
	callInto(t, s, "workflow_save", map[string]interface{}{"workflow": doc}, &saved)
	activateForTest(t, s, saved.ID)
	before := callInto(t, s, "workflow_get", map[string]interface{}{"id": saved.ID}, nil)

	edited := map[string]interface{}{"id": saved.ID, "name": "changed", "nodes": nodes[:1]}
	for _, c := range []struct {
		tool string
		args map[string]interface{}
	}{
		{"workflow_save", map[string]interface{}{"workflow": edited}},
		{"workflow_connect", map[string]interface{}{"workflow_id": saved.ID, "from": "a", "to": "t"}},
		{"workflow_disconnect", map[string]interface{}{"workflow_id": saved.ID, "connection_id": "c-active"}},
		{"workflow_node_add", map[string]interface{}{"workflow_id": saved.ID, "node_type": "core.set", "name": "B"}},
		{"workflow_node_update", map[string]interface{}{"workflow_id": saved.ID, "node_id": "a", "name": "renamed"}},
		{"workflow_node_delete", map[string]interface{}{"workflow_id": saved.ID, "node_id": "a"}},
		{"workflow_delete", map[string]interface{}{"workflow_id": saved.ID}},
	} {
		wantErr(t, s, c.tool, c.args, "is active, so it cannot be changed or deleted from here")
		if after := callInto(t, s, "workflow_get", map[string]interface{}{"id": saved.ID}, nil); after != before {
			t.Fatalf("%s changed the active workflow:\n%s\n%s", c.tool, before, after)
		}
	}
}

// Switching an approved workflow off does not let a tool delete it.
func TestNoToolDeletesAnApprovedWorkflow(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	var saved savedWorkflow
	callInto(t, s, "workflow_save", map[string]interface{}{"workflow": map[string]interface{}{"name": "mine", "nodes": []map[string]interface{}{
		{"id": "t", "node_type": "trigger.manual", "name": "Trigger", "config": map[string]interface{}{}}}}}, &saved)
	activateForTest(t, s, saved.ID)
	callInto(t, s, "workflow_set_active", map[string]interface{}{"workflow_id": saved.ID, "active": false}, nil)
	wantErr(t, s, "workflow_delete", map[string]interface{}{"workflow_id": saved.ID}, "the user approved")
	if list := callInto(t, s, "workflow_list", map[string]interface{}{}, nil); !strings.Contains(list, saved.ID) {
		t.Fatalf("the workflow is gone: %s", list)
	}
}
