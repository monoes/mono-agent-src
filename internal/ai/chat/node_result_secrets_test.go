package chat

import (
	"os"
	"strings"
	"testing"
)

// No builder or chat tool result carries a node config's credential: not
// delete_nodes', which echoes what it removed (the backup on disk keeps it, so
// the delete can be undone), and not a read of a config that cannot be parsed.
func TestNodeResultsHideConfigSecrets(t *testing.T) {
	backups := t.TempDir()
	old := aiBackupDir
	aiBackupDir = func() (string, error) { return backups, nil }
	t.Cleanup(func() { aiBackupDir = old })

	db := setupTestDB(t)
	ct := NewCanvasTools(db, "default")
	mt := NewMonoagentTools(db, "", "default")
	if _, err := db.Exec(`INSERT INTO workflow_nodes (id, workflow_id, node_type, name, config) VALUES
		('n1', 'wf-1', 'ai.chat', 'Chat', '{"model":"m","api_key":"sk-live-SUPERSECRET","nested":{"token":"tok-123"}}')`); err != nil {
		t.Fatal(err)
	}

	out, err := ct.Execute("delete_nodes", `{"workflow_id":"wf-1","node_ids":["n1"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "SUPERSECRET") || strings.Contains(out, "tok-123") || !strings.Contains(out, `"model":"m"`) {
		t.Fatalf("delete_nodes result: %s", out)
	}
	var res struct {
		Backup string `json:"backup_path"`
	}
	mustJSON(t, out, &res)
	if kept, err := os.ReadFile(res.Backup); err != nil || !strings.Contains(string(kept), "sk-live-SUPERSECRET") {
		t.Fatalf("the backup no longer restores the node: %v", err)
	}

	if _, err := db.Exec(`INSERT INTO workflow_nodes (id, workflow_id, node_type, name, config) VALUES
		('n2', 'wf-1', 'ai.chat', 'Broken', '{"api_key":"sk-live-BROKEN"')`); err != nil {
		t.Fatal(err)
	}
	state, err := ct.Execute("get_workflow_state", `{"workflow_id":"wf-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := mt.Execute("get_workflow", `{"workflow_id":"wf-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(state+got, "sk-live-BROKEN") {
		t.Fatalf("an unparsable config is shown as it is: %s %s", state, got)
	}
}
