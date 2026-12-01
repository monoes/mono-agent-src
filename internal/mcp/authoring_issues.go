package mcp

import (
	"context"
	"encoding/json"

	"github.com/monoes/mono-agent/internal/workflow"
)

// The authoring tools report the problems of what they just wrote, so a typo
// shows when it is made, not on a later workflow_validate.

// reportedTools are the authoring tools whose result also lists issues; true: only those of the node
// the call wrote.
var reportedTools = map[string]bool{
	"workflow_save": false, "workflow_connect": false, "workflow_disconnect": false,
	"workflow_node_delete": false, "workflow_template_instantiate": false,
	"workflow_node_add": true, "workflow_node_update": true,
}

// reportingIssues makes each authoring tool answer with `issues`, the
// problems validation finds in what it wrote.
func reportingIssues(tools []tool) []tool {
	for i := range tools {
		nodeOnly, ok := reportedTools[tools[i].name]
		if !ok {
			continue
		}
		write := tools[i].handler
		tools[i].handler = func(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
			result, err := write(ctx, s, args)
			if err != nil {
				return nil, err
			}
			return withIssues(ctx, s, args, result, nodeOnly), nil
		}
	}
	return tools
}

// withIssues adds `issues` to a tool's object result. A result that is not an
// object, or a workflow that cannot be read back, is returned as it is: the
// write has happened.
func withIssues(ctx context.Context, s *Server, args json.RawMessage, result interface{}, nodeOnly bool) interface{} {
	raw, err := json.Marshal(result)
	if err != nil {
		return result
	}
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return result
	}
	var ref struct {
		WorkflowID string `json:"workflow_id"`
		NodeID     string `json:"node_id"`
		ID         string `json:"id"`
	}
	_ = json.Unmarshal(args, &ref)
	workflowID := ref.WorkflowID
	var written struct {
		ID     string `json:"id"`
		NodeID string `json:"node_id"`
	}
	_ = json.Unmarshal(raw, &written)
	if workflowID == "" {
		workflowID = written.ID // a saved or created workflow
	}
	rt, err := s.runtime()
	if err != nil {
		return result
	}
	wf, err := ownedWorkflow(ctx, rt, workflowID)
	if err != nil {
		return result
	}
	node := ref.NodeID
	if node == "" {
		node = written.NodeID
	}
	issues := []workflow.ValidationIssue{}
	for _, is := range validateForProfile(ctx, rt.db.DB, profileOf(ctx), wf).Issues {
		if !nodeOnly || is.NodeID == node {
			issues = append(issues, is)
		}
	}
	if b, err := json.Marshal(issues); err == nil {
		out["issues"] = b
	}
	return out
}
