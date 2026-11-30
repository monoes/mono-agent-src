package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/monoes/mono-agent/internal/workflow"
)

// The tool that reads a run whole.

func runTools() []tool {
	return []tool{
		{
			name: "workflow_output",
			description: "Read one item a node of a run put out (or got), whole, a page at a time: for an item workflow_run or workflow_status cut short. " +
				"Redacted as they are. An item holds what the run read, so reading one counts as reading untrusted content: the tools that write refuse afterwards. Returns {node_id, item, items_total, keys, offset, total_bytes, text, next_offset}: text is a page of the item's JSON, or of the value at field; pass next_offset as offset for the rest.",
			schema: objSchema(map[string]interface{}{
				"execution_id": strParam("Execution ID"),
				"node":         strParam("Node id or name"),
				"item":         intParam("Item number, from 0 (default 0)"),
				"field":        strParam("Only the value at this dot path, e.g. body.rows.0 (a string comes as it is)"),
				"offset":       intParam("Byte the page starts at (default 0)"),
				"limit":        intParam(fmt.Sprintf("Page size in bytes (default %d, at most %d)", workflow.DefaultPageBytes, workflow.MaxPageBytes)),
				"input":        map[string]interface{}{"type": "boolean", "description": "Read the node's input item instead of its output"},
				"run":          intParam("Which run of a node that ran more than once, from 0 (default the last)"),
			}, "execution_id", "node"),
			annotations: map[string]bool{"readOnlyHint": true, "idempotentHint": true},
			handler:     toolWorkflowOutput,
		},
	}
}

// profileExecution is the run id of the call's profile; another profile's is
// not found.
func profileExecution(ctx context.Context, rt *runtime, id string) (*workflow.WorkflowExecution, error) {
	if id == "" {
		return nil, fmt.Errorf("execution_id is required")
	}
	exec, err := rt.store.GetExecution(ctx, id)
	if err != nil && !errors.Is(err, workflow.ErrExecutionNotFound) {
		return nil, fmt.Errorf("get execution: %w", err)
	}
	if exec == nil || crossProfile(exec.ProfileID, profileOf(ctx)) {
		return nil, fmt.Errorf("execution %q not found", id)
	}
	return exec, nil
}

// narrowNodes keeps the node records, and the items, that were asked for.
func narrowNodes(exec *workflow.WorkflowExecution, node string, failedOnly, noItems bool) error {
	if node != "" && !slices.ContainsFunc(exec.Nodes, func(n workflow.WorkflowExecutionNode) bool { return n.NodeID == node || n.NodeName == node }) {
		return fmt.Errorf("no node %q ran in execution %s", node, exec.ID)
	}
	if node == "" && !failedOnly && !noItems {
		return nil
	}
	kept := []workflow.WorkflowExecutionNode{}
	for _, n := range exec.Nodes {
		if node != "" && n.NodeID != node && n.NodeName != node {
			continue
		}
		if failedOnly && n.Status != "FAILED" && n.ErrorMessage == "" {
			continue
		}
		if noItems {
			n.InputItems, n.OutputItems = nil, nil
		}
		kept = append(kept, n)
	}
	exec.Nodes = kept
	return nil
}

// firstMatching is the first limit (0: all) of rows that match, never nil.
func firstMatching[T any](rows []T, limit int, match func(T) bool) []T {
	out := []T{}
	for _, r := range rows {
		if limit > 0 && len(out) == limit {
			break
		}
		if match(r) {
			out = append(out, r)
		}
	}
	return out
}

func toolWorkflowOutput(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ExecutionID string `json:"execution_id"`
		Node        string `json:"node"`
		Item        int    `json:"item"`
		Field       string `json:"field"`
		Offset      int    `json:"offset"`
		Limit       int    `json:"limit"`
		Input       bool   `json:"input"`
		Run         *int   `json:"run"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Node == "" {
		return nil, fmt.Errorf("node is required")
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	exec, err := profileExecution(ctx, rt, a.ExecutionID)
	if err != nil {
		return nil, err
	}
	run := -1
	if a.Run != nil {
		run = *a.Run
	}
	n, runs, err := workflow.NodeRun(exec.Nodes, a.Node, run)
	if err != nil {
		return nil, err
	}
	// A run's items hold what it read (mail, web pages), and an error about
	// one names its keys: reading it arms the injection gate, as message_get
	// does, for every profile of this session.
	mt := rt.chatTools(profileOf(ctx))
	mt.MarkUntrusted("workflow run data")
	rt.shareUntrusted(mt)
	items := n.OutputItems
	if a.Input {
		items = n.InputItems
	}
	rr := workflow.NewReplyRedactor(ctx, rt.db.DB, exec.ID)
	page, err := workflow.PageItem(items, rr, a.Item, a.Field, a.Offset, a.Limit)
	if err != nil {
		return nil, errors.New(rr.String(err.Error()))
	}
	return struct {
		ExecutionID string `json:"execution_id"`
		NodeID      string `json:"node_id"`
		NodeName    string `json:"node_name"`
		Status      string `json:"status"`
		Runs        int    `json:"runs"`
		workflow.ItemPage
	}{exec.ID, n.NodeID, n.NodeName, n.Status, runs, page}, nil
}
