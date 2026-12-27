package workflowedit

import (
	"encoding/json"
	"github.com/monoes/mono-agent/internal/operator"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

const editorDoc = `{"id":"wf-e","name":"from-editor","description":"d","is_active":true,
  "nodes":[
    {"id":"n1","node_type":"trigger.manual","name":"Start","config":{},"position_x":1.5,"position_y":2.5},
    {"id":"n2","node_type":"core.set","name":"Set","config":{"field":"x"}}],
  "connections":[{"id":"c1","source_node_id":"n1","source_handle":"main","target_node_id":"n2","target_handle":"main"}]}`

func TestParseNodeHandle(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{"a": {"a", "main"}, "a:": {"a", "main"}, "a:true": {"a", "true"}, "a:b:c": {"a", "b:c"}} {
		id, h, err := parseNodeHandle(in)
		if err != nil || id != want[0] || h != want[1] {
			t.Errorf("parseNodeHandle(%q) = %q, %q, %v; want %v", in, id, h, err, want)
		}
	}
	if _, _, err := parseNodeHandle(""); err == nil {
		t.Error("an empty handle was accepted")
	}
}

// save creates the workflow (tagged with the profile, default schemas filled in), and an edit
// keeps the stored activation, version and creation time.
func TestSaveCreatesAndEdits(t *testing.T) {
	for _, k := range operator.MarkerEnv() { // the operator's own terminal: its create keeps its flag
		t.Setenv(k, "")
	}
	cfg := newTestDB(t, "")
	out, err := run(t, cfg, editorDoc, "save")
	var saved workflow.Workflow
	if err != nil || json.Unmarshal([]byte(out), &saved) != nil || saved.ID != "wf-e" || !saved.IsActive || len(saved.Nodes) != 0 {
		t.Fatalf("save = %q, %v", out, err)
	}
	got := load(t, cfg, "wf-e")
	if len(got.Nodes) != 2 || len(got.Connections) != 1 || got.Nodes[0].PositionX != 1.5 {
		t.Fatalf("saved %+v", got)
	}
	out, err = run(t, cfg, `{"id":"wf-e","name":"renamed","is_active":false}`, "save")
	var edited workflow.Workflow
	if err != nil || json.Unmarshal([]byte(out), &edited) != nil || edited.Name != "renamed" || !edited.IsActive || !edited.CreatedAt.Equal(saved.CreatedAt) {
		t.Fatalf("edit = %q, %v", out, err)
	}
	cfg.JSONOutput = false
	if out, err = run(t, cfg, editorDoc, "save"); err != nil || out != "Saved workflow: from-editor  (id: wf-e)\n" {
		t.Fatalf("save (text) = %q, %v", out, err)
	}
}

// save refuses a structurally invalid document (duplicate node ids, an empty
// node type, a dangling edge) instead of persisting it.
func TestSaveRejectsInvalidStructure(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	cfg := newTestDB(t, "")
	for name, doc := range map[string]string{
		"empty type":    `{"id":"wf-bad","name":"b","nodes":[{"id":"n1","node_type":"","config":{}}]}`,
		"duplicate ids": `{"id":"wf-bad","name":"b","nodes":[{"id":"n1","node_type":"trigger.manual","config":{}},{"id":"n1","node_type":"core.set","config":{}}]}`,
		"dangling edge": `{"id":"wf-bad","name":"b","nodes":[{"id":"n1","node_type":"trigger.manual","config":{}}],"connections":[{"id":"c1","source_node_id":"n1","target_node_id":"gone"}]}`,
	} {
		if out, err := run(t, cfg, doc, "save"); err == nil {
			t.Errorf("%s: save accepted the document: %q", name, out)
		}
	}
}

// save takes the workflow-file shape `workflow import` and examples/ use
// (type, position {x,y}, source/target) as well as the `workflow get` one.
func TestSaveAcceptsWorkflowFileShape(t *testing.T) {
	cfg := newTestDB(t, "")
	const fileDoc = `{"id":"wf-f","name":"from-file",
	  "nodes":[
	    {"id":"t","type":"trigger.manual","name":"Start","position":{"x":3,"y":4}},
	    {"id":"s","type":"core.set","name":"Set","config":{"field":"x"}}],
	  "connections":[{"source":"t","target":"s"}]}`
	if _, err := run(t, cfg, fileDoc, "save"); err != nil {
		t.Fatalf("save: %v", err)
	}
	got := load(t, cfg, "wf-f")
	if len(got.Nodes) != 2 || got.Nodes[0].Type != "trigger.manual" || got.Nodes[0].PositionX != 3 ||
		len(got.Connections) != 1 || got.Connections[0].SourceNodeID != "t" || got.Connections[0].TargetNodeID != "s" ||
		got.Connections[0].SourceHandle != "main" {
		t.Fatalf("saved %+v", got)
	}
}

func TestSaveRejects(t *testing.T) {
	t.Parallel()
	cfg := newTestDB(t, `INSERT INTO workflows (id, name, is_active, profile_id) VALUES ('theirs','T',0,'other')`)
	for _, tc := range []struct {
		stdin string
		args  []string
		code  int
	}{
		{"not json", []string{"save"}, 3},
		{`{"id":"theirs","name":"stolen"}`, []string{"save"}, 2},
		{"", []string{"save", "--file", "/nonexistent/doc.json"}, 2},
	} {
		if err := execute(cfg, tc.stdin, tc.args...); exitCode(err) != tc.code {
			t.Errorf("%v: exit %d (%v), want %d", tc.args, exitCode(err), err, tc.code)
		}
	}
}

// node add/set/remove and connect/disconnect edit the stored definition; removing a node drops
// its connections.
func TestNodeAndConnectionEdits(t *testing.T) {
	cfg := newTestDB(t, "")
	if err := execute(cfg, editorDoc, "save"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, cfg, "", "node", "add", "wf-e", "--type", "core.set", "--name", "Third", "--config", `{"v":1}`, "--x", "5")
	var added workflow.WorkflowNode
	if err != nil || json.Unmarshal([]byte(out), &added) != nil || added.Name != "Third" || added.PositionX != 5 || added.Config["v"] != float64(1) {
		t.Fatalf("node add = %q, %v", out, err)
	}
	out, err = run(t, cfg, "", "connect", "wf-e", "--from", "n2", "--to", added.ID+":main")
	var conn workflow.WorkflowConnection
	if err != nil || json.Unmarshal([]byte(out), &conn) != nil || conn.SourceHandle != "main" || conn.Position != 1 {
		t.Fatalf("connect = %q, %v", out, err)
	}
	out, err = run(t, cfg, "", "node", "set", "wf-e", "n2", "--name", "Set2", "--y", "7")
	if err != nil || !strings.Contains(out, `"name":"Set2"`) || !strings.Contains(out, `"position_y":7`) {
		t.Fatalf("node set = %q, %v", out, err)
	}
	if wf := load(t, cfg, "wf-e"); len(wf.Nodes) != 3 || len(wf.Connections) != 2 {
		t.Fatalf("after add/connect/set: %d nodes, %d connections", len(wf.Nodes), len(wf.Connections))
	}
	out, err = run(t, cfg, "", "node", "list", "wf-e")
	if err != nil || strings.Count(out, `"node_type"`) != 3 {
		t.Fatalf("node list = %q, %v", out, err)
	}
	if out, err = run(t, cfg, "", "node", "remove", "wf-e", "n2"); err != nil || !strings.Contains(out, `"id":"n2"`) {
		t.Fatalf("node remove = %q, %v", out, err)
	}
	if wf := load(t, cfg, "wf-e"); len(wf.Nodes) != 2 || len(wf.Connections) != 0 {
		t.Fatalf("after remove: %d nodes, %d connections", len(wf.Nodes), len(wf.Connections))
	}
	out, err = run(t, cfg, "", "connect", "wf-e", "--from", "n1", "--to", added.ID)
	if err != nil || json.Unmarshal([]byte(out), &conn) != nil {
		t.Fatalf("connect = %q, %v", out, err)
	}
	if out, err = run(t, cfg, "", "disconnect", "wf-e", conn.ID); err != nil || !strings.Contains(out, `"removed":true`) || !strings.Contains(out, conn.ID) {
		t.Fatalf("disconnect = %q, %v", out, err)
	}
}

func TestEditErrors(t *testing.T) {
	t.Parallel()
	cfg := newTestDB(t, "")
	if err := execute(cfg, editorDoc, "save"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"node", "add", "nope", "--type", "core.set", "--name", "x"}, 2},
		{[]string{"node", "list", "nope"}, 2},
		{[]string{"node", "set", "nope", "n1"}, 2},
		{[]string{"node", "set", "wf-e", "nope"}, 2},
		{[]string{"node", "set", "wf-e", "n1", "--config", "{"}, 3},
		{[]string{"node", "remove", "wf-e", "nope"}, 2},
		{[]string{"connect", "nope", "--from", "a", "--to", "b"}, 2},
		{[]string{"disconnect", "nope", "c1"}, 2},
		{[]string{"node", "add", "wf-e", "--type", "core.set", "--name", "x", "--config", "{"}, 3},
		{[]string{"disconnect", "wf-e", "nope"}, 2},
		// connect names nodes that exist in the workflow.
		{[]string{"connect", "wf-e", "--from", "n1", "--to", "ghost"}, 2},
		{[]string{"connect", "wf-e", "--from", "ghost", "--to", "n1"}, 2},
	} {
		if err := execute(cfg, "", tc.args...); exitCode(err) != tc.code {
			t.Errorf("%v: exit %d (%v), want %d", tc.args, exitCode(err), err, tc.code)
		}
	}
}

// SaveDocument preserves stored workflow-level settings when a saved document
// omits "settings" (e.g. desktop editor save), updates them when provided, and
// clears them when explicitly set to {}.
func TestSavePreservesAndUpdatesSettings(t *testing.T) {
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	cfg := newTestDB(t, "")
	const withSettings = `{"id":"wf-s","name":"with-settings","description":"keep me",
	  "settings":{"error_workflow":"err-1","timezone":"Europe/Berlin","executionTimeout":300,"variables":{"env":"prod"}},
	  "nodes":[{"id":"n1","node_type":"trigger.manual","name":"Start","config":{}}],
	  "connections":[]}`
	if _, err := run(t, cfg, withSettings, "save"); err != nil {
		t.Fatalf("initial save: %v", err)
	}
	got := load(t, cfg, "wf-s")
	if got.Settings["error_workflow"] != "err-1" || got.Settings["timezone"] != "Europe/Berlin" {
		t.Fatalf("initial settings = %#v", got.Settings)
	}

	// Re-save without "settings" key (like desktop editor): settings must survive.
	const withoutSettings = `{"id":"wf-s","name":"moved-node","description":"keep me",
	  "nodes":[{"id":"n1","node_type":"trigger.manual","name":"Start","config":{},"position_x":42}],
	  "connections":[]}`
	if _, err := run(t, cfg, withoutSettings, "save"); err != nil {
		t.Fatalf("save without settings: %v", err)
	}
	got = load(t, cfg, "wf-s")
	if got.Settings["error_workflow"] != "err-1" || got.Settings["timezone"] != "Europe/Berlin" || got.Settings["executionTimeout"] != float64(300) {
		t.Fatalf("settings lost after save without settings key: %#v", got.Settings)
	}
	vars, _ := got.Settings["variables"].(map[string]interface{})
	if vars["env"] != "prod" {
		t.Fatalf("variables lost after save without settings key: %#v", got.Settings)
	}

	// Explicit "settings" replaces them; explicit "{}" clears them.
	const updatedSettings = `{"id":"wf-s","name":"updated","settings":{"timezone":"UTC"}}`
	if _, err := run(t, cfg, updatedSettings, "save"); err != nil {
		t.Fatalf("save with updated settings: %v", err)
	}
	got = load(t, cfg, "wf-s")
	if len(got.Settings) != 1 || got.Settings["timezone"] != "UTC" {
		t.Fatalf("updated settings = %#v", got.Settings)
	}

	const clearedSettings = `{"id":"wf-s","name":"cleared","settings":{}}`
	if _, err := run(t, cfg, clearedSettings, "save"); err != nil {
		t.Fatalf("save with empty settings: %v", err)
	}
	got = load(t, cfg, "wf-s")
	if len(got.Settings) != 0 {
		t.Fatalf("expected cleared settings, got %#v", got.Settings)
	}
}
