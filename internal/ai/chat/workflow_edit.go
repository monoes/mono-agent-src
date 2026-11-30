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
// An active workflow is changed only where an agent's edit changed it before
// edits reached file copies: one without a file copy, by a tool that is not
// inactiveOnly. Any other edit of an active workflow is refused and changes
// nothing, so the definition the user approved keeps running.
//
// The change is saved as any agent's save: it records no approval, so the new
// definition needs the user's own. edit may run again when the publication is
// retried; an error from it leaves the workflow as it was.
func editWorkflow(ctx context.Context, db *sql.DB, store *workflow.HybridWorkflowStore, workflowID string, inactiveOnly bool, edit func(wf *workflow.Workflow) error) error {
	// Reading first takes in a file changed outside the store, so the edit is
	// made to what runs now.
	if store != nil {
		if _, err := store.GetWorkflow(ctx, workflowID); err != nil {
			return fmt.Errorf("get workflow: %w", err)
		}
	}
	var profile string
	var active, fileCopies int
	if err := db.QueryRowContext(ctx,
		`SELECT profile_id, is_active, (SELECT COUNT(*) FROM workflow_file_state WHERE workflow_id = workflows.id) FROM workflows WHERE id = ?`,
		workflowID).Scan(&profile, &active, &fileCopies); err != nil {
		return fmt.Errorf("get workflow: %w", err)
	}
	if active != 0 && (inactiveOnly || fileCopies > 0) {
		return activeWorkflowRefusal(profile, workflowID)
	}
	// The rows alone for an active workflow without a file copy: no file is
	// ever written for a running one.
	if store == nil || active != 0 {
		store = workflow.NewHybridWorkflowStore(nil, workflow.NewSQLiteWorkflowStore(db))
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
			// Switched on since the check above: refused like one found on.
			if cur.IsActive && (active == 0 || inactiveOnly) {
				return nil, activeWorkflowRefusal(profile, workflowID)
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

// activeWorkflowRefusal refuses an agent's edit of a running workflow.
func activeWorkflowRefusal(profile, id string) error {
	return fmt.Errorf("workflow %s is active, so it cannot be edited from here and nothing was changed: ask the user to deactivate it "+
		"(in the app, or `monoagentcli workflow deactivate %s --profile %s`) and then edit it, or to make the change and activate it themselves",
		id, id, profile)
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
