package workflowmanage

import (
	"strings"
	"testing"
)

// `workflow list` and `get` say why a workflow is off when a change of its file switched it off.
func TestListAndGetSayWhyAWorkflowWasSwitchedOff(t *testing.T) {
	cfg := newTestDB(t, `INSERT INTO workflows (id, name, is_active, profile_id) VALUES ('off','A',0,'default');
		INSERT INTO settings (key, value) VALUES ('workflow.switched_off:off', '2026-12-01T10:00:00Z')`)
	for _, args := range [][]string{{"list"}, {"get", "off"}} {
		out, err := run(t, cfg, args...)
		if err != nil || !strings.Contains(out, `"notice"`) || !strings.Contains(out, "changed outside MonoAgent") {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
}
