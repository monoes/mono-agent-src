package workflowmanage

import (
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/workflow"
)

// An agent's `versions prune`, of one workflow or --all, prunes nothing when it would touch a
// workflow the user approved; the user's own goes through.
func TestAgentPruneOfApprovedVersionsIsRefused(t *testing.T) {
	cfg := newTestDB(t, `INSERT INTO workflows (id, name, is_active, version, profile_id) VALUES ('draft','A',0,2,'default'),('mine','B',0,2,'default');
		INSERT INTO workflow_approvals (workflow_id, definition_hash) VALUES ('mine','h1');
		INSERT INTO workflow_versions (workflow_id, version, snapshot, definition_hash, profile_id) VALUES
		  ('draft',1,'{}','d1','default'),('draft',2,'{}','d2','default'),('mine',1,'{}','h1','default'),('mine',2,'{}','h2','default')`)
	versions := func() (n int) {
		db, err := testDeps(cfg).OpenDB()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM workflow_versions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	opgate.SetForTest(t, func(bool) string { return "this process runs inside a coder turn" })
	for _, args := range [][]string{{"versions", "prune", "mine", "--keep", "1"}, {"versions", "prune", "--all", "--keep", "1"}} {
		if _, err := run(t, cfg, args...); !errors.Is(err, workflow.ErrApprovedWorkflow) || versions() != 4 {
			t.Fatalf("%v: %v, %d versions left", args, err, versions())
		}
	}
	opgate.SetForTest(t, func(bool) string { return "" })
	if out, err := run(t, cfg, "versions", "prune", "--all", "--keep", "1"); err != nil || versions() != 2 {
		t.Fatalf("the user's own: %v, %d versions left\n%s", err, versions(), out)
	}
}
