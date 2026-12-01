//go:build !windows

package workflowrun

import (
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// `workflow templates run` by the user removes the temporary workflow it switched on.
func TestTemplatesRunRemovesItsTemporaryWorkflow(t *testing.T) {
	cfg, db := seedExecutionDB(t)
	opgate.SetForTest(t, func(bool) string { return "" })
	count := func() (n int) {
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM workflows`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	if out, err := runWorkflowCmdIn(t, cfg, "", "templates", "run", "hello"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if after := count(); after != before {
		t.Fatalf("%d workflows, want %d: the temporary one was left behind", after, before)
	}
}
