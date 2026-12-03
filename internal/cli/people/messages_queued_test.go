package people

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// A queued send succeeds only with --json outside a workflow step: a step that
// runs compose (system.execute_command) must stop as it did, and so must a
// script that reads the exit status.
func TestQueuedSendSucceedsOnlyWhereTheResultIsRead(t *testing.T) {
	for _, c := range []struct {
		name    string
		json    bool
		env     string
		succeed bool
	}{
		{"--json", true, "", true},
		{"text", false, "", false},
		{"--json in a workflow step", true, workflow.EnvWorkflowRun, false},
		{"--json with a run token", true, workflow.EnvRunToken, false},
		{"text in a workflow step", false, workflow.EnvWorkflowRun, false},
	} {
		for _, args := range [][]string{
			{"messages", "compose", "p1", "--connection", "outlook", "--subject", "Hi", "--body", "Hello"},
			{"messages", "reply", "m-in", "--connection", "outlook", "--body", "Thanks"},
		} {
			t.Run(c.name+" "+args[1], func(t *testing.T) {
				asOperator(t)
				t.Setenv(workflow.EnvRunToken, "")
				if c.env != "" {
					t.Setenv(c.env, "exec-1")
				}
				dbPath := newMessagesCLITestDB(t)
				seedPersonMessage(t, dbPath, "m-in", "EXT-IN", "inbound", "alice@x.com", "read", `{"connection_id":"outlook"}`)
				stubOutlookNode(t, func(*sql.DB, map[string]interface{}) ([]workflow.NodeOutput, error) {
					t.Fatal("a held send ran")
					return nil, nil
				})
				var calls []map[string]interface{}
				stubGuard(t, true, &calls)
				out, err := runPeople(t, &testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: c.json}, args...)
				if c.succeed {
					if err != nil || !strings.Contains(out, `"queued":true`) || !strings.Contains(out, `"sent":false`) {
						t.Fatalf("output %q, err %v", out, err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "NOT sent") || !strings.Contains(err.Error(), "hil-1") || strings.Contains(out, `"queued"`) {
					t.Fatalf("output %q, err %v, want a failure naming the item", out, err)
				}
			})
		}
	}
}
