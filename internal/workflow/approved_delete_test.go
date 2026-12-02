package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A workflow the user approved is theirs to delete, active or not, also after its approval was taken
// back by a later change: nobody else deletes it. One nobody approved goes.
func TestApprovedWorkflowIsDeletedOnlyByTheUser(t *testing.T) {
	ctx := context.Background()
	for name, history := range map[string]func(t *testing.T, h *HybridWorkflowStore, dir string){
		"approved, never active": func(t *testing.T, h *HybridWorkflowStore, _ string) {},
		"switched off": func(t *testing.T, h *HybridWorkflowStore, _ string) {
			if err := h.SetWorkflowActive(ctx, "live", true); err != nil {
				t.Fatal(err)
			}
			if err := h.SetWorkflowActive(ctx, "live", false); err != nil {
				t.Fatal(err)
			}
		},
		"changed by an agent since": func(t *testing.T, h *HybridWorkflowStore, _ string) {
			wf := mustGet(t, h, "live")
			wf.Name = "changed"
			if err := h.SaveWorkflow(ctx, wf); err != nil {
				t.Fatal(err)
			}
		},
		"its file edited outside": func(t *testing.T, h *HybridWorkflowStore, dir string) {
			path := filepath.Join(dir, "live.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `"name": "Step"`, `"name": "Other"`, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			if res, err := h.ImportFile(ctx, "live", nil); err != nil || !res.Imported {
				t.Fatalf("%+v %v", res, err)
			}
		},
		"approval revoked by a change": func(t *testing.T, h *HybridWorkflowStore, _ string) {
			wf := mustGet(t, h, "live")
			wf.Name = "fixed"
			if err := h.SaveWorkflowRevoking(ctx, wf, ""); err != nil {
				t.Fatal(err)
			}
		},
		"approvals removed": func(t *testing.T, h *HybridWorkflowStore, _ string) {
			if err := h.RevokeApprovals(ctx, "live"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			sqlStore, _ := newMigratedStore(t)
			dir := t.TempDir()
			files, err := NewWorkflowFileStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			h := NewHybridWorkflowStore(files, sqlStore)
			saveStep(t, h, WithApproval(ctx), "live")
			history(t, h, dir)
			for _, del := range []func() error{
				func() error { return h.DeleteWorkflow(ctx, "live") },
				func() error { return h.DeleteWorkflow(WithAIAuthored(ctx), "live") },
				func() error { return h.sql.DeleteWorkflow(ctx, "live") },
				func() error { return RefuseDelete(ctx, h.RawDB(), "live") },
			} {
				err := del()
				if !errors.Is(err, ErrApprovedWorkflow) || !strings.Contains(err.Error(), "monoagentcli workflow delete live") {
					t.Fatalf("%v, want the refusal naming the next step", err)
				}
				if wf := mustGet(t, h, "live"); wf == nil {
					t.Fatal("deleted")
				}
				if _, err := os.Stat(filepath.Join(dir, "live.json")); err != nil {
					t.Fatalf("the file is gone: %v", err)
				}
			}
			if err := h.DeleteWorkflow(WithApproval(ctx), "live"); err != nil {
				t.Fatalf("the user's own delete: %v", err)
			}
			// Nothing of it is left to hold a new workflow of the same id.
			saveStep(t, h, ctx, "live")
			if err := h.DeleteWorkflow(ctx, "live"); err != nil {
				t.Fatalf("a workflow nobody approved: %v", err)
			}
		})
	}
}

// saveStep saves the workflow id: a manual trigger wired to one step.
func saveStep(t *testing.T, h *HybridWorkflowStore, ctx context.Context, id string) {
	t.Helper()
	wf := &Workflow{ID: id, Name: id, ProfileID: "default",
		Nodes: []WorkflowNode{
			{ID: id + "-t", Type: "trigger.manual", Name: "Start", Config: map[string]interface{}{}},
			{ID: id + "-s", Type: "core.set", Name: "Step", Config: map[string]interface{}{"value": "one"}},
		},
		Connections: []WorkflowConnection{{ID: id + "-c", SourceNodeID: id + "-t", SourceHandle: "main", TargetNodeID: id + "-s", TargetHandle: "main"}}}
	if err := h.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
}
