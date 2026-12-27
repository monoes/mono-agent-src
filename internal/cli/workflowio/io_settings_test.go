package workflowio

import (
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestWorkflowFileFromWorkflowPreservesSettingsAndHash(t *testing.T) {
	base := &workflow.Workflow{
		ID:          "wf-1",
		Name:        "Test",
		Description: "desc",
		Nodes: []workflow.WorkflowNode{
			{ID: "n1", Type: "trigger.manual", Name: "Start"},
		},
	}
	withSettings := *base
	withSettings.Settings = map[string]interface{}{
		"timezone":       "UTC",
		"error_workflow": "wf-err",
		"variables":      map[string]interface{}{"env": "prod"},
	}

	file := WorkflowFileFromWorkflow(&withSettings)
	if file.Settings == nil || file.Settings["timezone"] != "UTC" || file.Settings["error_workflow"] != "wf-err" {
		t.Fatalf("WorkflowFileFromWorkflow dropped Settings: %+v", file.Settings)
	}

	// Empty settings map must hash identically to nil settings so existing import-index hashes stay valid.
	emptySettings := *base
	emptySettings.Settings = map[string]interface{}{}
	if workflowContentHash(base) != workflowContentHash(&emptySettings) {
		t.Fatal("nil and empty Settings should produce identical content hash")
	}

	// Non-empty settings change must change the content hash.
	if workflowContentHash(base) == workflowContentHash(&withSettings) {
		t.Fatal("adding Settings did not change workflowContentHash")
	}
	changed := *base
	changed.Settings = map[string]interface{}{
		"timezone":       "America/New_York",
		"error_workflow": "wf-err",
		"variables":      map[string]interface{}{"env": "prod"},
	}
	if workflowContentHash(&withSettings) == workflowContentHash(&changed) {
		t.Fatal("changing Settings did not change workflowContentHash")
	}
}
