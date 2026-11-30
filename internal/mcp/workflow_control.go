package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/monoes/mono-agent/internal/cli/workflowvalidate"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/noderegistry"
	"github.com/monoes/mono-agent/internal/workflow"
)

// What workflow_run does besides running a workflow in this process, and what
// controls a run afterwards.

// draftNextStep says what can be done with a workflow a tool just made.
const draftNextStep = "It is inactive, and an inactive workflow does not run: check it with workflow_run dry_run: true, " +
	"then switch it on with workflow_set_active (a definition the user has not approved is the user's to activate)."

// inactiveHint adds to the engine's refusal of an inactive workflow what the
// caller can do about it.
func inactiveHint(err error, profileID, workflowID string) error {
	if !errors.Is(err, workflow.ErrWorkflowInactive) {
		return err
	}
	return fmt.Errorf("%w. An inactive workflow does not run. dry_run: true checks it and shows the plan without running anything. "+
		"workflow_set_active switches it on only if the user already approved this definition; otherwise ask the user to %s",
		err, workflow.ActivateHint(profileID, workflowID))
}

// dryRunResult checks a saved workflow and lists the order its nodes would
// run in, as `workflow run --dry-run` does: nothing is started, and an
// inactive draft is checked like any other.
func dryRunResult(ctx context.Context, rt *runtime, workflowID string) (interface{}, error) {
	wf, err := rt.store.GetWorkflow(ctx, workflowID)
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	if wf == nil || !workflowOwned(wf, profileOf(ctx)) {
		return nil, fmt.Errorf("workflow %q not found", workflowID)
	}
	rep := workflow.ValidateWorkflow(wf, workflow.ValidateOptions{KnownNodeType: noderegistry.Build(nil).Has})
	valid, problems := rep.Valid, rep.Errors
	plan, perr := workflowvalidate.DryRunSteps(wf)
	if perr != nil {
		if valid {
			problems = append(problems, perr.Error())
		}
		valid = false
	}
	if plan == nil {
		plan = []workflowvalidate.PlanStep{}
	}
	return map[string]interface{}{
		"dry_run": true, "execution_id": "", "status": "DRY_RUN", "nodes": []interface{}{},
		"workflow_id": wf.ID, "active": wf.IsActive,
		"valid": valid, "errors": problems, "issues": rep.Issues, "plan": plan,
	}, nil
}

// runDetached hands the run to the daemon (workflow.TriggerWorkflowDetached)
// and returns at once.
func runDetached(ctx context.Context, s *Server, engine *workflow.WorkflowEngine, workflowID string, input map[string]interface{}) (interface{}, error) {
	execID, err := engine.TriggerWorkflowDetached(ctx, workflowID, input)
	if errors.Is(err, workflow.ErrDetachedBrowser) {
		return nil, fmt.Errorf("%w (this server hands no browser run to the daemon; the user runs it with `monoagentcli workflow run`)", err)
	}
	if err != nil {
		return nil, fmt.Errorf("trigger workflow: %w", inactiveHint(err, profileOf(ctx), workflowID))
	}
	s.noteStartedRun(execID)
	_, live := daemonhb.Read()
	hint := "The daemon runs it. Follow it with workflow_status (wait_seconds waits for the end)."
	if !live {
		hint = "No daemon is running, so the run stays QUEUED until one is: the user starts it with `monoagentcli daemon`."
	}
	return map[string]interface{}{
		"execution_id": execID, "status": "QUEUED", "nodes": []interface{}{},
		"detached": true, "daemon_running": live, "hint": hint,
	}, nil
}
