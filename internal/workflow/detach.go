package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/account"
)

// A detached run is one a short-lived caller (an MCP server) hands to the
// daemon: only the daemon adopts it, so it outlives the caller, and it uses
// no browser, which the caller's own engine would not have had either.

// DetachedKey is the trigger-data field that marks a detached run. The
// engine writes it (StripEngineKeys), and it goes with the runs such a run
// starts: its sub-workflows and its error workflow.
const DetachedKey = "_detached"

// ErrDetachedBrowser is wrapped by the refusal of a browser step in a
// detached run.
var ErrDetachedBrowser = errors.New("a detached run uses no browser")

func detached(data map[string]interface{}) bool {
	_, ok := data[DetachedKey]
	return ok
}

// usesBrowser reports whether a node of this type drives the user's browser:
// a browser automation (the executors that can refuse a run) or a browser.*
// node.
func usesBrowser(nodeType string, executor NodeExecutor) bool {
	if strings.HasPrefix(nodeType, "browser.") {
		return true
	}
	_, ok := executor.(interface{ RunRefusal(context.Context) error })
	return ok
}

// refuseDetachedBrowser refuses node in a detached run that would need the
// browser for it.
func refuseDetachedBrowser(data map[string]interface{}, node WorkflowNode, executor NodeExecutor) error {
	if !detached(data) || !usesBrowser(node.Type, executor) {
		return nil
	}
	return fmt.Errorf("%w: node %s (%s) needs one: run the workflow with `monoagentcli workflow run` or on its trigger", ErrDetachedBrowser, node.Name, node.Type)
}

// TriggerWorkflowDetached is TriggerWorkflowPersistOnly for a detached run:
// the execution waits, QUEUED and unowned, for the daemon. A workflow with a
// browser step is refused here, and a browser step it reaches otherwise (a
// sub-workflow's) fails when the run gets to it.
func (e *WorkflowEngine) TriggerWorkflowDetached(ctx context.Context, workflowID string, data map[string]interface{}) (string, error) {
	if err := account.Require(ctx); err != nil {
		return "", err
	}
	wf, err := e.store.GetWorkflow(ctx, workflowID)
	if err != nil {
		return "", fmt.Errorf("engine: %w", err)
	}
	if wf != nil && e.registry != nil {
		for _, n := range wf.Nodes {
			factory, ok := e.registry.Get(n.Type)
			if n.Disabled || !ok {
				continue
			}
			if err := refuseDetachedBrowser(map[string]interface{}{DetachedKey: true}, n, factory()); err != nil {
				return "", fmt.Errorf("engine: %w", err)
			}
		}
	}
	if data == nil {
		data = make(map[string]interface{})
	}
	data[DetachedKey] = true
	exec, err := e.newManualExecution(ctx, workflowID, data, 0)
	if err != nil {
		return "", err
	}
	e.logger.Info().Str("workflow_id", workflowID).Str("execution_id", exec.ID).Msg("engine: detached run queued for the daemon")
	return exec.ID, nil
}
