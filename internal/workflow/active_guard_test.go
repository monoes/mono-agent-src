package workflow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// activeWrite is one store method that writes a workflow's definition or removes it. run makes it
// change the workflow w (a copy of the committed one).
type activeWrite struct {
	method string
	run    func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error
}

// changed is w with a step added.
func changed(w Workflow) *Workflow {
	w.Nodes = append(append([]WorkflowNode(nil), w.Nodes...), WorkflowNode{ID: "added", Type: "core.set", Name: "Added", Config: map[string]interface{}{}})
	w.Name = "changed"
	return &w
}

var hybridWrites = []activeWrite{
	{"CreateWorkflow", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.CreateWorkflow(ctx, changed(w))
	}},
	{"SaveWorkflow", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflow(ctx, changed(w))
	}},
	{"UpdateWorkflow", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.UpdateWorkflow(ctx, changed(w))
	}},
	{"SaveWorkflowWithNote", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflowWithNote(ctx, changed(w), "note")
	}},
	{"SaveWorkflowRevoking", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflowRevoking(ctx, changed(w), "")
	}},
	{"SaveWorkflowNodes", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflowNodes(ctx, w.ID, changed(w).Nodes)
	}},
	{"SaveWorkflowGraph", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflowGraph(ctx, w.ID, changed(w).Nodes, w.Connections)
	}},
	{"SaveWorkflowConnections", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.SaveWorkflowConnections(ctx, w.ID, nil)
	}},
	{"SaveNodesGuarded", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		hash, err := ReviewHashOf(ctx, h, &w)
		if err != nil {
			return err
		}
		return h.SaveNodesGuarded(ctx, w.ID, changed(w).Nodes, SaveGuard{ExpectHash: hash, RevokeApprovals: true})
	}},
	{"DeleteWorkflow", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		return h.DeleteWorkflow(ctx, w.ID)
	}},
	{"Publish", func(ctx context.Context, h *HybridWorkflowStore, w Workflow) error {
		_, err := h.Publish(ctx, Publication{WorkflowID: w.ID, Origin: "test", Build: func(*Workflow) (*Workflow, error) { return changed(w), nil }})
		return err
	}},
}

// activeStore is a hybrid store holding the approved, active workflow "live", with or without a file
// copy, and a snapshot of everything a write could change.
func activeStore(t *testing.T, withFile bool) (*HybridWorkflowStore, Workflow, func() string) {
	t.Helper()
	sqlStore, db := newMigratedStore(t)
	dir := t.TempDir()
	var files *WorkflowFileStore
	if withFile {
		var err error
		if files, err = NewWorkflowFileStore(dir); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHybridWorkflowStore(files, sqlStore)
	ctx := context.Background()
	wf := &Workflow{ID: "live", Name: "live", ProfileID: "default",
		Nodes: []WorkflowNode{
			{ID: "start", Type: "trigger.manual", Name: "Start", Config: map[string]interface{}{}},
			{ID: "step", Type: "core.set", Name: "Step", Config: map[string]interface{}{}},
		},
		Connections: []WorkflowConnection{{ID: "c1", SourceNodeID: "start", SourceHandle: "main", TargetNodeID: "step", TargetHandle: "main"}}}
	if err := h.SaveWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if err := h.SetWorkflowActive(WithApproval(ctx), wf.ID, true); err != nil {
		t.Fatal(err)
	}
	cur, err := h.GetWorkflow(ctx, wf.ID)
	if err != nil || cur == nil || !cur.IsActive {
		t.Fatalf("setup: %+v %v", cur, err)
	}
	snapshot := func() string {
		t.Helper()
		var out string
		if withFile {
			raw, _ := os.ReadFile(filepath.Join(dir, "live.json"))
			out = string(raw)
		}
		for _, q := range []string{
			`SELECT group_concat(id||name||is_active||version||updated_at||COALESCE(settings,'')) FROM workflows`,
			`SELECT group_concat(id||name||config||updated_at) FROM workflow_nodes`,
			`SELECT group_concat(id||source_node_id||target_node_id) FROM workflow_connections`,
			`SELECT COUNT(*) FROM workflow_versions`,
			`SELECT group_concat(definition_hash) FROM workflow_approvals`,
			`SELECT COUNT(*) FROM workflow_publications`,
		} {
			var v interface{}
			if err := db.QueryRow(q).Scan(&v); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			out += fmt.Sprintf("|%s", v)
		}
		return out
	}
	return h, *cur, snapshot
}

// Every store write of an active workflow is refused without the user's approval and changes nothing;
// with it, it goes through. Switching off needs none.
func TestActiveWorkflowTakesOnlyTheUsersChanges(t *testing.T) {
	ctx := context.Background()
	for _, withFile := range []bool{true, false} {
		for _, w := range hybridWrites {
			t.Run(fmt.Sprintf("%s/file=%v", w.method, withFile), func(t *testing.T) {
				h, cur, snapshot := activeStore(t, withFile)
				before := snapshot()
				for name, c := range map[string]context.Context{"agent": ctx, "agent run": WithAIAuthored(ctx)} {
					err := w.run(c, h, cur)
					if !errors.Is(err, ErrActiveWorkflow) || !strings.Contains(err.Error(), "deactivate") {
						t.Fatalf("%s: %v, want ErrActiveWorkflow naming the next step", name, err)
					}
					if after := snapshot(); after != before {
						t.Fatalf("%s changed the active workflow:\n%s\n%s", name, before, after)
					}
				}
				if w.method == "CreateWorkflow" || w.method == "UpdateWorkflow" {
					return // an approved save is covered by SaveWorkflow
				}
				if err := w.run(WithApproval(ctx), h, cur); err != nil {
					t.Fatalf("the user's own: %v", err)
				}
			})
		}
		t.Run(fmt.Sprintf("switch/file=%v", withFile), func(t *testing.T) {
			h, cur, _ := activeStore(t, withFile)
			if err := h.SetWorkflowActive(ctx, cur.ID, true); err != nil {
				t.Fatalf("activating the approved, active workflow: %v", err)
			}
			if err := h.SetWorkflowActive(ctx, cur.ID, false); err != nil {
				t.Fatalf("switching off: %v", err)
			}
			if err := h.SaveWorkflowNodes(ctx, cur.ID, changed(cur).Nodes); err != nil {
				t.Fatalf("an inactive workflow: %v", err)
			}
		})
	}
}

// The row writes refuse too, for code that holds the SQLite store alone.
func TestActiveWorkflowRefusesRowWrites(t *testing.T) {
	ctx := context.Background()
	h, cur, snapshot := activeStore(t, false)
	s := h.sql
	before := snapshot()
	for name, run := range map[string]func() error{
		"UpdateWorkflow":          func() error { return s.UpdateWorkflow(ctx, changed(cur)) },
		"DeleteWorkflow":          func() error { return s.DeleteWorkflow(ctx, cur.ID) },
		"SaveWorkflow":            func() error { return s.SaveWorkflow(ctx, changed(cur)) },
		"SaveWorkflowNodes":       func() error { return s.SaveWorkflowNodes(ctx, cur.ID, nil) },
		"SaveWorkflowConnections": func() error { return s.SaveWorkflowConnections(ctx, cur.ID, nil) },
	} {
		if err := run(); !errors.Is(err, ErrActiveWorkflow) {
			t.Errorf("%s: %v", name, err)
		}
		if after := snapshot(); after != before {
			t.Fatalf("%s changed the active workflow:\n%s\n%s", name, before, after)
		}
	}
}

// A store method that writes workflows must be in the table above, so a new one cannot skip the check
// unnoticed.
func TestEveryWorkflowStoreWriteIsCovered(t *testing.T) {
	covered := map[string]bool{
		// Switching on or off: judged by its own rules (activation needs an approved definition).
		"SetWorkflowActive": true, "SetWorkflowActiveNoted": true,
		// Writes no definition of a workflow.
		"CreateExecution": true, "CreateExecutionNode": true, "UpdateExecutionNode": true, "UpdateExecutionStatus": true,
		"RevokeApprovals": true, "SaveNodeState": true, "DeleteNodeState": true,
	}
	for _, w := range hybridWrites {
		covered[w.method] = true
	}
	writes := regexp.MustCompile(`^(Save|Update|Delete|Create|Publish|Set|Restore|Revoke|Replace|Remove|Rename|Move|Patch|Apply)`)
	typ := reflect.TypeOf(&HybridWorkflowStore{})
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if !writes.MatchString(name) || covered[name] || strings.HasPrefix(name, "SetExecution") || name == "SetOnSaved" || name == "SetReadOnly" {
			continue
		}
		t.Errorf("HybridWorkflowStore.%s: if it changes or removes a workflow, refuse it for an active one (refuseActive) and add it to hybridWrites", name)
	}
}

// workflowTableWriters is every non-test file that writes the workflow tables or a workflow file
// directly, with how many such statements it has and why each is no way around the check on active
// workflows.
var workflowTableWriters = map[string]struct {
	count int
	why   string
}{
	"internal/ai/chat/monoagent_tools_workflows.go": {1, "creates a new, inactive workflow under a fresh id"},
	"internal/ai/chat/tools_nodes.go":               {1, "creates a new, inactive workflow under a fresh id"},
	"internal/ai/generate/save.go":                  {2, "tags the profile of the draft the store just saved under a fresh id"},
	"internal/cli/workflowedit/save.go":             {2, "tags the profile of a workflow after the store accepted its save"},
	"internal/mcp/authoring.go":                     {2, "tags the profile of a workflow after the store accepted its save"},
	"internal/cli/workflowio/migrate.go":            {1, "writes the file of a workflow that has none, from its rows, definition unchanged"},
	"internal/storage/actions_migration.go":         {2, "database migration: creates workflows from legacy actions"},
	"internal/workflow/error_workflow_settings.go":  {1, "the settings write of a definition write that was checked"},
	"internal/workflow/storage_workflows.go":        {9, "the row writes: each exported one checks RefuseActiveChange, the rest run inside a checked change"},
	"internal/workflow/versions_save.go":            {1, "the row upsert of a definition write that was checked"},
	"internal/workflow/versions.go":                 {2, "the version number and the write lock; no definition"},
	"internal/workflow/hybrid_store.go":             {2, "switching off (the kill switch), and the one activeSwitch publication: SetWorkflowActive"},
	"internal/workflow/publish.go":                  {1, "the delete statement of Publish, which checked it when it planned the change"},
	"internal/workflow/publish_import.go":           {1, "a file edited outside the store switching a workflow off"},
}

// Every direct write of the workflow tables is listed: a new one fails here until someone has looked
// at whether it can change an active workflow. Go through the store, which checks, where possible.
func TestWorkflowTableWritersAreReviewed(t *testing.T) {
	write := regexp.MustCompile(`(?i)\b(INSERT(\s+OR\s+[A-Z]+)?\s+INTO|REPLACE\s+INTO|UPDATE|DELETE\s+FROM)\s+(workflows|workflow_nodes|workflow_connections)\b` +
		`|\b(fileStore|files)\.(SaveWorkflow|DeleteWorkflow)\(|\bactiveSwitch:\s`)
	root := filepath.Join("..", "..")
	found := map[string]int{}
	for _, top := range []string{"internal", "cmd", "wails-app"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if n := len(write.FindAll(src, -1)); n > 0 {
				rel, _ := filepath.Rel(root, path)
				found[filepath.ToSlash(rel)] = n
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for file, n := range found {
		if want := workflowTableWriters[file]; want.count != n {
			t.Errorf("%s has %d direct workflow writes, %d reviewed: write through the workflow store, or check RefuseActiveChange and update workflowTableWriters", file, n, want.count)
		}
	}
	for file := range workflowTableWriters {
		if found[file] == 0 {
			t.Errorf("%s no longer writes the workflow tables: remove it from workflowTableWriters", file)
		}
	}
}
