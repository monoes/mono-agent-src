package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/monoes/mono-agent/internal/noderegistry"
	"github.com/monoes/mono-agent/internal/workflow"
)

// ---------------------------------------------------------------------------
// What the chat needs to build a workflow that runs: a node type's schema,
// the wiring between nodes, and a check before the run.
// ---------------------------------------------------------------------------

func (mt *MonoagentTools) getNodeSchema(args string) (string, error) {
	var a struct {
		NodeType string `json:"node_type"`
	}
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if !noderegistry.Build(mt.db).Has(a.NodeType) && !slices.Contains(workflow.ListEmbeddedSchemas(), a.NodeType) {
		return "", fmt.Errorf("unknown node_type %q — call list_node_types (MCP: node_list) to see what's available", a.NodeType)
	}
	schema, err := workflow.LoadDefaultSchema(a.NodeType)
	if err != nil {
		return "", fmt.Errorf("load schema: %w", err)
	}
	return marshalJSON(map[string]interface{}{"node_type": a.NodeType, "schema": schema})
}

func (mt *MonoagentTools) connectWorkflowNodes(args string) (string, error) {
	var a connectNodesArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	if a.SourceHandle == "" {
		a.SourceHandle = "main"
	}
	if a.TargetHandle == "" {
		a.TargetHandle = "main"
	}
	if a.SourceNodeID == a.TargetNodeID {
		return "", fmt.Errorf("cannot connect node %s to itself", a.SourceNodeID)
	}
	id, already := uuid.NewString(), false
	// A tool newer than edits of running workflows: inactive ones only.
	err := editWorkflow(context.Background(), mt.db, mt.definitionStore(), a.WorkflowID, true, func(wf *workflow.Workflow) error {
		for _, nodeID := range []string{a.SourceNodeID, a.TargetNodeID} {
			if findNode(wf, nodeID) == nil {
				return fmt.Errorf("cannot connect: node %s not found in workflow %s", nodeID, a.WorkflowID)
			}
		}
		for _, c := range wf.Connections {
			if c.SourceNodeID == a.SourceNodeID && c.SourceHandle == a.SourceHandle && c.TargetNodeID == a.TargetNodeID && c.TargetHandle == a.TargetHandle {
				id, already = c.ID, true
				return errAlreadyConnected
			}
		}
		already = false
		wf.Connections = append(wf.Connections, workflow.WorkflowConnection{ID: id,
			SourceNodeID: a.SourceNodeID, SourceHandle: a.SourceHandle, TargetNodeID: a.TargetNodeID, TargetHandle: a.TargetHandle})
		return nil
	})
	switch {
	case already:
		// Nothing was written.
		return marshalJSON(map[string]interface{}{"connection_id": id, "already_connected": true})
	case err != nil:
		return "", fmt.Errorf("connect nodes: %w", err)
	}
	return marshalJSON(map[string]interface{}{"connection_id": id})
}

// errAlreadyConnected ends an edit that has nothing to change.
var errAlreadyConnected = errors.New("already connected")

// definitionStore is the store a run reads workflows from, or nil.
func (mt *MonoagentTools) definitionStore() *workflow.HybridWorkflowStore {
	mt.mu.RLock()
	defer mt.mu.RUnlock()
	return mt.hybridStore
}

// validateWorkflow is `workflow validate` for one saved workflow of the
// profile, as a run would read it.
func (mt *MonoagentTools) validateWorkflow(args string) (string, error) {
	var a workflowIDArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	var store interface {
		GetWorkflow(context.Context, string) (*workflow.Workflow, error)
	} = workflow.NewSQLiteWorkflowStore(mt.db)
	if hybrid := mt.definitionStore(); hybrid != nil {
		store = hybrid
	}
	wf, err := store.GetWorkflow(context.Background(), a.WorkflowID)
	if err != nil {
		return "", fmt.Errorf("get workflow: %w", err)
	}
	if wf == nil {
		return "", fmt.Errorf("workflow %s not found", a.WorkflowID)
	}
	rep := mt.validate(wf)
	return marshalJSON(map[string]interface{}{
		"valid": rep.Valid, "errors": rep.Errors, "warnings": rep.Warnings, "issues": rep.Issues,
	})
}

// validate runs the workflow checks with the values of credential-named
// config keys taken out of the messages.
func (mt *MonoagentTools) validate(wf *workflow.Workflow) workflow.ValidationReport {
	rep := workflow.ValidateWorkflow(wf, workflow.ValidateOptions{KnownNodeType: noderegistry.Build(mt.db).Has})
	var pairs []string
	for _, n := range wf.Nodes {
		if n.Config == nil && n.ConfigRaw != "" {
			_ = n.ParseConfig()
		}
		redacted, _ := redactConfigSecrets(n.Config).(map[string]interface{})
		for k, v := range n.Config {
			if s := fmt.Sprint(v); s != "" && s != fmt.Sprint(redacted[k]) {
				pairs = append(pairs, s, "[redacted]")
			}
		}
	}
	if len(pairs) == 0 {
		return rep
	}
	r := strings.NewReplacer(pairs...)
	for _, list := range [][]string{rep.Errors, rep.Warnings} {
		for i := range list {
			list[i] = r.Replace(list[i])
		}
	}
	for i := range rep.Issues {
		rep.Issues[i].Message, rep.Issues[i].Hint = r.Replace(rep.Issues[i].Message), r.Replace(rep.Issues[i].Hint)
	}
	return rep
}

// nodeIssues are the findings about one node, for the tool that just wrote
// it. A workflow that cannot be read yields none: the node is stored either
// way.
func (mt *MonoagentTools) nodeIssues(workflowID, nodeID string) []workflow.ValidationIssue {
	wf, err := workflow.NewSQLiteWorkflowStore(mt.db).GetWorkflow(context.Background(), workflowID)
	if err != nil || wf == nil {
		return nil
	}
	var out []workflow.ValidationIssue
	for _, is := range mt.validate(wf).Issues {
		if is.NodeID == nodeID {
			out = append(out, is)
		}
	}
	return out
}
