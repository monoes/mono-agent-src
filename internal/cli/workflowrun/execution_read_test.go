//go:build !windows

package workflowrun

import (
	"encoding/json"
	"strings"
	"testing"
)

// `workflow execution` narrows to some nodes, and reads one item whole,
// masked like the rest of the run.
func TestWorkflowExecutionFiltersAndPages(t *testing.T) {
	cfg, db := seedExecutionDB(t)
	big := strings.Repeat("a", 9000) + "THE-END"
	items, _ := json.Marshal([]map[string]interface{}{{"json": map[string]interface{}{"body": big, "password": "pw-secret"}}})
	if _, err := db.DB.Exec(`INSERT INTO workflow_execution_nodes
		(id, execution_id, node_id, node_name, status, input_items, output_items, error_message, started_at) VALUES
		('en1','e-done','n1','Fetch','SUCCESS','[]',?,'','2026-09-26 10:00:01'),
		('en2','e-done','n2','Send','FAILED','[]','[]','boom','2026-09-26 10:00:02')`, string(items)); err != nil {
		t.Fatal(err)
	}
	out, err := runWorkflowCmdIn(t, cfg, "", "execution", "e-done")
	if err != nil || !strings.Contains(out, `"head"`) || strings.Contains(out, "pw-secret") {
		t.Fatalf("the command line shows the head of a cut item: %v\n%s", err, out)
	}
	out, err = runWorkflowCmdIn(t, cfg, "", "execution", "e-done", "--failed", "--no-items")
	if err != nil || strings.Contains(out, "Fetch") || !strings.Contains(out, "boom") || strings.Contains(out, "output_items") {
		t.Fatalf("--failed --no-items: %v\n%s", err, out)
	}
	out, err = runWorkflowCmdIn(t, cfg, "", "execution", "e-done", "--node", "Fetch", "--item", "0", "--field", "body", "--offset", "8990")
	var page nodePage
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || !strings.HasSuffix(page.Text, "THE-END") || page.TotalBytes != 9007 || page.NextOffset != 0 {
		t.Fatalf("page: %v\n%s", err, out)
	}
	out, err = runWorkflowCmdIn(t, cfg, "", "execution", "e-done", "--node", "n1", "--item", "0", "--limit", "65536")
	if err != nil || !strings.Contains(out, "THE-END") || strings.Contains(out, "pw-secret") {
		t.Fatalf("whole item: %v\n%s", err, out)
	}
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"execution", "e-done", "--item", "0"}, 3},
		{[]string{"execution", "e-done", "--node", "nope"}, 2},
		{[]string{"execution", "e-theirs", "--node", "n1", "--item", "0"}, 2},
	} {
		if _, err := runWorkflowCmdIn(t, cfg, "", c.args...); exitCode(err) != c.code {
			t.Errorf("%v: exit %d (%v), want %d", c.args, exitCode(err), err, c.code)
		}
	}
}
