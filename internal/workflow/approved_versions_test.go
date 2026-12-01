package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hasVersion reports whether a recorded version of workflow id has the definition hash.
func hasVersion(t *testing.T, h *HybridWorkflowStore, id, hash string) bool {
	t.Helper()
	versions, err := h.ListWorkflowVersions(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if v.Hash == hash {
			return true
		}
	}
	return false
}

// Saving an approved workflow empty and then pruning to one version must not destroy what the user
// approved: only the user prunes the versions of a workflow they approved.
func TestOnlyTheUserPrunesAnApprovedWorkflowsVersions(t *testing.T) {
	ctx := context.Background()
	h, _ := newHybridForTest(t)
	saveStep(t, h, WithApproval(ctx), "mine")
	approved, err := definitionHash(mustGet(t, h, "mine"))
	if err != nil {
		t.Fatal(err)
	}
	empty := mustGet(t, h, "mine")
	empty.Nodes, empty.Connections = nil, nil
	if err := h.SaveWorkflow(ctx, empty); err != nil {
		t.Fatal(err)
	}
	check := func(state string) {
		t.Helper()
		for _, prune := range []func() (int64, error){
			func() (int64, error) { return h.PruneWorkflowVersions(ctx, "mine", 1) },
			func() (int64, error) { return h.sql.PruneWorkflowVersions(WithAIAuthored(ctx), "mine", 1) },
		} {
			n, err := prune()
			if !errors.Is(err, ErrApprovedWorkflow) || n != 0 || !strings.Contains(err.Error(), "monoagentcli workflow versions prune mine") {
				t.Fatalf("%s: pruned %d, %v, want the refusal naming the next step", state, n, err)
			}
			if !hasVersion(t, h, "mine", approved) {
				t.Fatalf("%s: the approved definition is gone", state)
			}
		}
	}
	check("approved")
	if err := h.RevokeApprovals(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	check("approval taken back")
	if n, err := h.PruneWorkflowVersions(WithApproval(ctx), "mine", 1); err != nil || n != 1 {
		t.Fatalf("the user's own prune: %d %v", n, err)
	}

	saveStep(t, h, ctx, "draft")
	draft := mustGet(t, h, "draft")
	draft.Name = "again"
	if err := h.SaveWorkflow(ctx, draft); err != nil {
		t.Fatal(err)
	}
	if n, err := h.PruneWorkflowVersions(ctx, "draft", 1); err != nil || n != 1 {
		t.Fatalf("a workflow nobody approved: %d %v", n, err)
	}
}

// An approved definition that was never recorded as a version (stored before versions existed) is
// recorded before a save or an outside file edit replaces it.
func TestAnApprovedDefinitionIsRecordedBeforeItIsReplaced(t *testing.T) {
	ctx := context.Background()
	for name, replace := range map[string]func(t *testing.T, h *HybridWorkflowStore, dir string){
		"an agent's save": func(t *testing.T, h *HybridWorkflowStore, _ string) {
			wf := mustGet(t, h, "old")
			wf.Nodes, wf.Connections = nil, nil
			if err := h.SaveWorkflow(ctx, wf); err != nil {
				t.Fatal(err)
			}
		},
		"an outside file edit": func(t *testing.T, h *HybridWorkflowStore, dir string) {
			path := filepath.Join(dir, "old.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `"name": "Step"`, `"name": "Other"`, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			if res, err := h.ImportFile(ctx, "old", nil); err != nil || !res.Imported {
				t.Fatalf("%+v %v", res, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			sqlStore, db := newMigratedStore(t)
			dir := t.TempDir()
			files, err := NewWorkflowFileStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			h := NewHybridWorkflowStore(files, sqlStore)
			saveStep(t, h, WithApproval(ctx), "old")
			approved, err := definitionHash(mustGet(t, h, "old"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`DELETE FROM workflow_versions WHERE workflow_id = 'old'`); err != nil {
				t.Fatal(err)
			}
			replace(t, h, dir)
			if !hasVersion(t, h, "old", approved) {
				t.Fatal("the approved definition is gone")
			}
		})
	}
}
