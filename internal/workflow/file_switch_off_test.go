package workflow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// activeOnFile is the approved, active workflow "live" with its file, and a way to rewrite that file as
// an editor outside the store does: edit changes the parsed document, indent chooses the layout.
func activeOnFile(t *testing.T) (*HybridWorkflowStore, func(edit func(doc map[string]interface{}), indent string)) {
	t.Helper()
	ctx := context.Background()
	sqlStore, _ := newMigratedStore(t)
	dir := t.TempDir()
	files, err := NewWorkflowFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHybridWorkflowStore(files, sqlStore)
	saveStep(t, h, WithApproval(ctx), "live")
	if err := h.SetWorkflowActive(ctx, "live", true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "live.json")
	return h, func(edit func(map[string]interface{}), indent string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]interface{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		edit(doc)
		out, err := json.MarshalIndent(doc, "", indent)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// node is the i-th node of a workflow file's document.
func fileNode(doc map[string]interface{}, i int) map[string]interface{} {
	return doc["nodes"].([]interface{})[i].(map[string]interface{})
}

// An outside edit of an active workflow's file that changes what would run switches it off, takes its
// approval back and says so; activating it again clears the notice.
func TestOutsideFileEditOfAnActiveWorkflowSwitchesItOff(t *testing.T) {
	ctx := context.Background()
	for name, edit := range map[string]func(doc map[string]interface{}){
		"a node's config": func(d map[string]interface{}) { fileNode(d, 1)["config"] = map[string]interface{}{"value": "two"} },
		"a node's type":   func(d map[string]interface{}) { fileNode(d, 1)["type"] = "system.execute_command" },
		"a node's name":   func(d map[string]interface{}) { fileNode(d, 1)["name"] = "Renamed" },
		"a node disabled": func(d map[string]interface{}) { fileNode(d, 1)["disabled"] = true },
		"a node added": func(d map[string]interface{}) {
			d["nodes"] = append(d["nodes"].([]interface{}), map[string]interface{}{"id": "new", "type": "core.set", "name": "New", "config": map[string]interface{}{}})
		},
		"a connection removed": func(d map[string]interface{}) { d["connections"] = []interface{}{} },
		"a setting":            func(d map[string]interface{}) { d["settings"] = map[string]interface{}{"error_workflow": "other"} },
	} {
		for _, via := range []string{"import", "read"} {
			t.Run(name+"/"+via, func(t *testing.T) {
				h, rewrite := activeOnFile(t)
				rewrite(edit, "  ")
				if via == "import" {
					if res, err := h.ImportFile(ctx, "live", nil); err != nil || !res.Imported {
						t.Fatalf("%+v %v", res, err)
					}
				}
				wf := mustGet(t, h, "live")
				if rows, _ := h.sql.GetWorkflow(ctx, "live"); rows.IsActive || wf.IsActive {
					t.Fatalf("still on (rows %v, served %v)", rows.IsActive, wf.IsActive)
				}
				if ok, _ := IsApproved(ctx, h, wf); ok {
					t.Error("still approved")
				}
				notes, err := h.SwitchedOffNotes(ctx)
				if err != nil || !strings.Contains(notes["live"], "changed outside MonoAgent") || !strings.Contains(notes["live"], "activate") {
					t.Fatalf("notice %q %v", notes["live"], err)
				}
				if err := h.SetWorkflowActive(WithApproval(ctx), "live", true); err != nil {
					t.Fatal(err)
				}
				if notes, _ := h.SwitchedOffNotes(ctx); notes["live"] != "" {
					t.Errorf("the notice stays after the activation: %q", notes["live"])
				}
			})
		}
	}
}

// Nothing else switches it off: a new layout, moved nodes, other order or labels, the user's own
// saves, a re-read of the unchanged file, or a file the database has no record to compare with.
func TestOtherFileChangesLeaveAnActiveWorkflowOn(t *testing.T) {
	ctx := context.Background()
	stillOn := func(t *testing.T, h *HybridWorkflowStore) {
		t.Helper()
		fresh := NewHybridWorkflowStore(h.files, h.sql) // as a process that just started reads it
		if _, err := fresh.ImportFile(ctx, "live", nil); err != nil {
			t.Fatal(err)
		}
		if wf := mustGet(t, fresh, "live"); !wf.IsActive {
			t.Fatal("switched off")
		}
		if notes, _ := fresh.SwitchedOffNotes(ctx); len(notes) != 0 {
			t.Fatalf("notices %v", notes)
		}
	}
	for name, edit := range map[string]func(doc map[string]interface{}){
		"layout only": func(map[string]interface{}) {},
		"nodes moved": func(d map[string]interface{}) { fileNode(d, 1)["position"] = map[string]interface{}{"x": 40, "y": 7} },
		"labels":      func(d map[string]interface{}) { d["name"], d["description"] = "New title", "New words" },
		"node order":  func(d map[string]interface{}) { n := d["nodes"].([]interface{}); n[0], n[1] = n[1], n[0] },
		"empty extras": func(d map[string]interface{}) {
			d["settings"] = map[string]interface{}{}
			delete(fileNode(d, 0), "config")
			delete(fileNode(d, 1), "schema")
		},
		"default handles left out": func(d map[string]interface{}) {
			c := d["connections"].([]interface{})[0].(map[string]interface{})
			delete(c, "source_handle")
			delete(c, "target_handle")
		},
		"bookkeeping": func(d map[string]interface{}) { d["version"], d["updated_at"] = 99, "2030-01-01T00:00:00Z" },
	} {
		t.Run(name, func(t *testing.T) {
			h, rewrite := activeOnFile(t)
			rewrite(edit, "\t")
			stillOn(t, h)
		})
	}
	t.Run("the user's own saves", func(t *testing.T) {
		h, _ := activeOnFile(t)
		wf := mustGet(t, h, "live")
		wf.Nodes[1].Config = map[string]interface{}{"value": "mine", "big": 9007199254740993}
		if err := h.SaveWorkflow(WithApproval(ctx), wf); err != nil {
			t.Fatal(err)
		}
		stillOn(t, h)
	})
	t.Run("the unchanged file", func(t *testing.T) {
		h, _ := activeOnFile(t)
		stillOn(t, h)
	})
	t.Run("no record of the file", func(t *testing.T) {
		h, rewrite := activeOnFile(t)
		if _, err := h.sql.db.Exec(`DEL` + `ETE FROM workflow_file_state WHERE workflow_id = 'live'`); err != nil {
			t.Fatal(err)
		}
		rewrite(func(d map[string]interface{}) { fileNode(d, 1)["name"] = "Renamed" }, "  ")
		stillOn(t, h)
	})
}
