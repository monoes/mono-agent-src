package chat

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/monoes/mono-agent/internal/orggrant"
	"github.com/monoes/mono-agent/internal/workflow"
)

// beforeWorkflowPublish lets a test save the workflow between the read and
// the publication of an edit.
var beforeWorkflowPublish func()

// editWorkflow changes a workflow's nodes and connections where a run reads
// them: through the workflow store, which writes the file copy and the rows
// together (a row written alone is invisible behind a file). store may be nil
// (no workflow folder): the rows are all there is then.
//
// The change is saved as any agent's save: it records no approval, so the new
// definition needs the user's own. edit may run again when the publication is
// retried; an error from it leaves the workflow as it was.
func editWorkflow(ctx context.Context, db *sql.DB, store *workflow.HybridWorkflowStore, workflowID string, edit func(wf *workflow.Workflow) error) error {
	if store == nil {
		store = workflow.NewHybridWorkflowStore(nil, workflow.NewSQLiteWorkflowStore(db))
	}
	// Reading first takes in a file changed outside the store, so the edit is
	// made to what runs now.
	if _, err := store.GetWorkflow(ctx, workflowID); err != nil {
		return fmt.Errorf("get workflow: %w", err)
	}
	if beforeWorkflowPublish != nil {
		beforeWorkflowPublish()
	}
	_, err := store.Publish(ctx, workflow.Publication{
		WorkflowID:   workflowID,
		Origin:       "chat",
		KeepFileless: true,
		RequireGraph: true,
		Build: func(cur *workflow.Workflow) (*workflow.Workflow, error) {
			if cur == nil {
				return nil, fmt.Errorf("workflow %s: %w", workflowID, workflow.ErrWorkflowNotFound)
			}
			// Only the graph changes: the rest is what is committed now.
			next := *cur
			next.Nodes, next.Connections = slices.Clone(cur.Nodes), slices.Clone(cur.Connections)
			if err := edit(&next); err != nil {
				return nil, err
			}
			return &next, nil
		},
	})
	if err != nil {
		return err
	}
	// A workflow that gained an outbound node makes its org grants
	// irreversible, as every save does (#284). Best effort: the org's next
	// reconcile derives them again.
	grants := orggrant.NewStore(db)
	if held, gerr := grants.GrantsForWorkflow(ctx, workflowID); gerr == nil && len(held) > 0 {
		_, _ = grants.RaiseTiers(ctx, held, store.GetWorkflow)
	}
	return nil
}

// findNode is the node id of wf, or nil.
func findNode(wf *workflow.Workflow, id string) *workflow.WorkflowNode {
	for i := range wf.Nodes {
		if wf.Nodes[i].ID == id {
			return &wf.Nodes[i]
		}
	}
	return nil
}
