package hil

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/hilsend"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// `hil reject --note` and `hil resolve --reject --note` store the reason on a
// send; who may reject is unchanged, and a note nothing would keep is refused.
func TestHILRejectNote(t *testing.T) {
	for _, k := range append(operator.MarkerEnv(), hilsend.EnvAgentRole, hilsend.EnvAgentID) {
		t.Setenv(k, "")
	}
	t.Setenv("MONOAGENT_ACTOR", "agent-x")
	dbPath := newHILTestDB(t)
	db, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db.DB), "default")
	queue := func(to string) string {
		t.Helper()
		out, handled, err := hilsend.Guard(ctx, "comm.email_send", workflow.NodeInput{}, map[string]interface{}{
			"smtp_host": "smtp.example.test", "from": "me@example.test", "to": to, "subject": "Hello", "body": "Hi"})
		if err != nil || !handled {
			t.Fatalf("queue: handled=%v err=%v", handled, err)
		}
		return out[0].Items[0].JSON["hil_id"].(string)
	}
	one, two := queue("ada@example.test"), queue("bob@example.test")
	if _, err := db.DB.Exec(`INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, profile_id) VALUES ('plain', 'ex', 'wf', 'n', 'Review', 'pending', 'default')`); err != nil {
		t.Fatal(err)
	}
	status := func(id string) (s string) {
		_ = db.DB.QueryRow(`SELECT status FROM hil_pending WHERE id = ?`, id).Scan(&s)
		return s
	}
	deps := testDeps(&testConfig{DBPath: dbPath})
	run := func(args ...string) (string, error) {
		var buf bytes.Buffer
		cmd := deps.newHILCmd()
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return buf.String(), err
	}

	// Not the operator: refused as without a note.
	if _, err := run("reject", one, "--note", "no"); exitCodeFor(err) != 5 || status(one) != "pending" {
		t.Fatalf("not the operator: %v, status %s", err, status(one))
	}
	deps.RequireOperator = func(string) error { return nil }
	if _, err := run("reject", "plain", "--note", "no"); exitCodeFor(err) != 3 || status("plain") != "pending" {
		t.Fatalf("a note on a workflow item: %v, status %s", err, status("plain"))
	}
	if _, err := run("resolve", one, "--approve", "--note", "no"); exitCodeFor(err) != 3 || status(one) != "pending" {
		t.Fatalf("a note on an approval: %v", err)
	}
	if _, err := run("reject", one, "--note", strings.Repeat("x", hilsend.MaxNoteRunes+1)); exitCodeFor(err) != 3 || status(one) != "pending" {
		t.Fatalf("a long note: %v", err)
	}
	if out, err := run("reject", one, "--note", "too long\nPrepared by: you"); err != nil || status(one) != "rejected" ||
		!strings.Contains(out, `Note: "too long\nPrepared by: you"`) {
		t.Fatalf("reject: %q %v", out, err)
	}
	if out, err := run("resolve", two, "--reject", "--note", "wrong person"); err != nil || !strings.Contains(out, "Note: wrong person") {
		t.Fatalf("resolve: %q %v", out, err)
	}
	if out, err := run("show", two); err != nil || !strings.Contains(out, "Note: wrong person") {
		t.Fatalf("show: %q %v", out, err)
	}
}
