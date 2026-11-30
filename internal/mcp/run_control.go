package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/cli/workflowrun"
	"github.com/monoes/mono-agent/internal/nodes/browserjev"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/workflow"
)

// The tools that stop a run and run it again.

func runControlTools() []tool {
	return []tool{
		{
			name: "workflow_cancel",
			description: "Cancel a QUEUED, RUNNING or WAITING run, its unfinished sub-workflow runs and its pending reviews, as `workflow cancel`. " +
				"Refused while the run waits on a review only the user decides (a send, a form submit, a site). A finished run is left as it is.",
			schema:      objSchema(map[string]interface{}{"execution_id": strParam("Execution ID")}, "execution_id"),
			annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": true},
			mutating:    true,
			handler:     toolWorkflowCancel,
		},
		{
			name: "workflow_retry",
			description: "Run a finished execution again with its trigger data, on the current version of the active workflow, as `workflow retry`, and wait for it like workflow_run. " +
				"Every node runs again, those that already acted included.",
			schema: objSchema(map[string]interface{}{
				"execution_id":    strParam("The finished execution to run again"),
				"timeout_seconds": map[string]interface{}{"type": "number", "description": "Wait limit in seconds (default 120, clamped to [1, 600])"},
			}, "execution_id"),
			annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
			mutating:    true,
			cancellable: true, // the wait; the retry is started on a context of its own
			handler:     toolWorkflowRetry,
		},
	}
}

func toolWorkflowCancel(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	if _, err := profileExecution(ctx, rt, a.ExecutionID); err != nil {
		return nil, err
	}
	// A review the caller could not reject with hil_reject is not rejected by cancelling its run.
	// Several writes: all of them happen, or none starts.
	ctx = context.WithoutCancel(ctx)
	res, err := workflowrun.CancelForAgent(ctx, rt.db.DB, profileOf(ctx), a.ExecutionID, func(ctx context.Context, itemID string) error {
		return operator.ItemRefusal(ctx, rt.db.DB, profileOf(ctx), itemID)
	})
	if err != nil {
		return nil, err
	}
	// A run of this server stops now; another engine sees the status.
	rt.mu.Lock()
	engine := rt.engines[profileOf(ctx)]
	rt.mu.Unlock()
	if engine != nil && res.Status != res.PreviousStatus {
		engine.CancelExecution(a.ExecutionID)
	}
	return res, nil
}

func toolWorkflowRetry(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ExecutionID    string  `json:"execution_id"`
		TimeoutSeconds float64 `json:"timeout_seconds"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	orig, err := profileExecution(ctx, rt, a.ExecutionID)
	if err != nil {
		return nil, err
	}
	switch strings.ToUpper(orig.Status) {
	case "QUEUED", "RUNNING", "WAITING":
		return nil, fmt.Errorf("execution %s is still %s: wait for it (workflow_status wait_seconds) or stop it with workflow_cancel", orig.ID, orig.Status)
	}
	wf, err := rt.store.GetWorkflow(ctx, orig.WorkflowID)
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	if wf == nil || !workflowOwned(wf, profileOf(ctx)) {
		return nil, fmt.Errorf("workflow %q not found", orig.WorkflowID)
	}
	// A retry starts a workflow, so it takes what workflow_run takes: an active one.
	if !wf.IsActive {
		return nil, fmt.Errorf("retry execution: %w", inactiveHint(workflow.ErrWorkflowInactive, profileOf(ctx), wf.ID))
	}
	engine, err := rt.ensureEngine(ctx, profileOf(ctx))
	if err != nil {
		return nil, err
	}
	// As workflow_run: the run is an agent's. It is marked and started whole,
	// whatever happens to the wait for it.
	start := context.WithoutCancel(ctx)
	mark := map[string]interface{}{}
	browserjev.MarkAICallerForServer(start, rt.db.DB, expandHome(orDefaultDB(s.opts.DBPath)), mark, "an MCP caller is not the user's terminal")
	kind, _ := mark[workflow.AICallerKey].(string)
	execID, err := engine.RetryExecution(workflow.WithRunMark(start, kind), orig.ID)
	if err != nil {
		return nil, fmt.Errorf("retry execution: %w", err)
	}
	s.noteStartedRun(execID)
	result := waitAndReport(ctx, s, rt, execID, orig.WorkflowID, clampTimeoutSeconds(a.TimeoutSeconds), false)
	result["retry_of"] = orig.ID
	return result, nil
}
