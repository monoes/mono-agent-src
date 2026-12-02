package workflowmanage

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/workflow"
)

// An agent's `workflow delete`, forced or not, removes no active workflow, none the user approved and
// none holding a review only the user decides, and is refused before the org grants would be revoked.
func TestAgentDeleteIsRefusedBeforeAnythingIsRevoked(t *testing.T) {
	cfg := newTestDB(t, `INSERT INTO workflows (id, name, is_active, profile_id) VALUES ('live','A',1,'default'),('held','B',0,'default'),('mine','C',0,'default');
		INSERT INTO workflow_approvals (workflow_id, definition_hash) VALUES ('mine','h');
		INSERT INTO workflow_executions (id, workflow_id, status, trigger_type, profile_id) VALUES ('ex','held','WAITING','trigger.manual','default');
		INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, node_config, profile_id)
		  VALUES ('send-1','ex','held','n','Review','pending','{"kind":"send"}','default')`)
	opgate.SetForTest(t, func(bool) string { return "this process runs inside a coder turn" })
	for id, want := range map[string]string{"live": "is active", "held": "send-1", "mine": "the user approved"} {
		revoked := false
		d := testDeps(cfg)
		d.CheckOrgReferences = func(context.Context, string, bool) error { revoked = true; return nil }
		root := &cobra.Command{Use: "workflow", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(d.NewDeleteCmd())
		root.SetOut(io.Discard)
		root.SetArgs([]string{"delete", id, "--force"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), want) || revoked {
			t.Errorf("delete %s: %v (grants checked: %v), want a refusal naming %q", id, err, revoked, want)
		}
		if id == "live" && !errors.Is(err, workflow.ErrActiveWorkflow) {
			t.Errorf("delete %s: %v, want ErrActiveWorkflow", id, err)
		}
	}
}
