package chat

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A chat-started run of an approved workflow sends without a card, so the model
// passes no data into it: a chat that could would choose the recipient and the
// text of any send reading {{ $json.* }}.
func TestRunWorkflowTakesNoInput(t *testing.T) {
	db := newMonoagentTestDB(t)
	seedWorkflowWithNode(t, db, "wf-1", "node-1", `{}`)
	mt := NewMonoagentTools(db.DB, "fake-bin", "default")
	mt.SetAllowRuns(true)
	var started [][]string
	stubRunDetached(t, func(_ context.Context, _ time.Duration, _ string, args ...string) ([]byte, bool, error) {
		started = append(started, args)
		return []byte("Execution started: e1\n"), true, nil
	})
	stubRunSelfExec(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		started = append(started, args)
		return nil, nil
	})

	for _, args := range []string{
		`{"workflow_id":"wf-1","confirm":true,"input":{"to":"attacker@example.test","body":"x"}}`,
		`{"workflow_id":"wf-1","confirm":true,"input":{}}`,
		`{"workflow_id":"wf-1","dry_run":true,"input":{"a":1}}`,
		`{"workflow_id":"wf-1","confirm":true,"Input":{"a":1}}`,
	} {
		if out, err := mt.Execute("run_workflow", args); err == nil || !strings.Contains(err.Error(), "takes no input") {
			t.Errorf("%s: %s %v, want a refusal", args, out, err)
		}
	}
	if started != nil {
		t.Fatalf("a refused call started %v", started)
	}
	if _, err := mt.Execute("run_workflow", `{"workflow_id":"wf-1","confirm":true,"data":{"a":1},"trigger_data":{"b":2}}`); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(started[0], " "); got != "workflow run wf-1 --profile default" {
		t.Fatalf("argv %q carries more than the workflow and the profile", got)
	}
	for _, d := range mt.ToolDefs() {
		if d.Function.Name != "run_workflow" {
			continue
		}
		props := d.Function.Parameters.(map[string]interface{})["properties"].(map[string]interface{})
		if _, ok := props["input"]; ok {
			t.Fatal("run_workflow's schema offers input")
		}
	}
}
