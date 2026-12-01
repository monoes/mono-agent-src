package chat

import (
	"strings"
	"testing"
)

// The chat can look a node type up, see what is wrong with a node it added,
// wire two nodes and validate the workflow; a credential in a config stays
// out of the findings.
func TestWorkflowBuildingTools(t *testing.T) {
	db := newMonoagentTestDB(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	call := func(name, args string) string {
		t.Helper()
		out, err := mt.Execute(name, args)
		if err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
		return out
	}

	schema := call("get_node_schema", `{"node_type":"http.request"}`)
	if !strings.Contains(schema, `"url"`) {
		t.Fatalf("schema of http.request: %s", schema)
	}
	if _, err := mt.Execute("get_node_schema", `{"node_type":"nope.nothing"}`); err == nil {
		t.Fatal("a schema for an unknown node type")
	}

	var wf struct {
		ID string `json:"workflow_id"`
	}
	mustJSON(t, call("create_workflow", `{"name":"w"}`), &wf)
	add := func(args string) (string, string) {
		t.Helper()
		out := call("add_workflow_node", `{"workflow_id":"`+wf.ID+`",`+args+`}`)
		var n struct {
			ID string `json:"node_id"`
		}
		mustJSON(t, out, &n)
		return n.ID, out
	}
	trigger, _ := add(`"node_type":"trigger.manual","name":"start"`)
	request, added := add(`"node_type":"http.request","name":"get","config":{"api_key":"hunter2-value"}`)
	if !strings.Contains(added, `"missing_required"`) {
		t.Fatalf("an http.request without a url reports nothing: %s", added)
	}

	connect := `{"workflow_id":"` + wf.ID + `","source_node_id":"` + trigger + `","target_node_id":"` + request + `"}`
	call("connect_workflow_nodes", connect)
	if again := call("connect_workflow_nodes", connect); !strings.Contains(again, "already_connected") {
		t.Fatalf("a second identical connection: %s", again)
	}
	var edges int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM workflow_connections WHERE workflow_id = ? AND source_handle = 'main' AND target_handle = 'main'`, wf.ID).Scan(&edges); err != nil || edges != 1 {
		t.Fatalf("%d connections (%v)", edges, err)
	}
	if _, err := mt.Execute("connect_workflow_nodes", `{"workflow_id":"`+wf.ID+`","source_node_id":"`+trigger+`","target_node_id":"node-nope"}`); err == nil {
		t.Fatal("connected a node that does not exist")
	}

	report := call("validate_workflow", `{"workflow_id":"`+wf.ID+`"}`)
	if !strings.Contains(report, `"valid":false`) || !strings.Contains(report, "url") || strings.Contains(report+added, "hunter2-value") {
		t.Fatalf("validate_workflow: %s", report)
	}

	other := NewMonoagentTools(db.DB, "", "another-profile")
	for _, name := range []string{"validate_workflow", "connect_workflow_nodes"} {
		if _, err := other.Execute(name, connect); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("%s from another profile: %v", name, err)
		}
	}
}
