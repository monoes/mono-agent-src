package dynorg

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/monomind"
)

// A verifier runs read only: its runtime's read gate refuses `monoagentcli`, so it records its
// verdict through a caller tool the Conductor holds. The tool is given to the bound verifier of
// a task only (workerTools); the lead's and every other worker's tool calls do not know it. The
// verdict is written under the verifier's binding (tasks.Actor with Verifier set) through the
// same store call `task verify` uses, so the store's rules hold unchanged: one verdict, a fail
// needs a note, the executor cannot judge its own work.

// ToolMissionVerdict is the verifier's verdict tool.
const ToolMissionVerdict = "mission_verdict"

func verdictSpec() monomind.ToolSpec {
	return monomind.ToolSpec{
		Name: ToolMissionVerdict,
		Description: "Record your verdict on the task you verify, once, as your last call. pass true: every acceptance criterion is met. " +
			"pass false: say in note exactly which criterion is not met and how you saw it (required for a fail; the next worker reads it).",
		Schema: obj(map[string]any{
			"pass": map[string]any{"type": "boolean", "description": "true when every criterion is met, false otherwise."},
			"note": str("What you checked and found; for a fail, the criterion not met and the evidence."),
		}, "pass", "note"),
	}
}

// VerdictView is mission_verdict's result.
type VerdictView struct {
	TaskID   int64  `json:"task_id"`
	Pass     bool   `json:"pass"`
	Status   string `json:"status"`
	Verified bool   `json:"verified"`
	Blocked  bool   `json:"blocked,omitempty"`
	Note     string `json:"note"`
}

// recordVerdict runs a verifier's mission_verdict call: the verdict of w, the bound verifier of
// its task, on that task and no other.
func (c *Conductor) recordVerdict(ctx context.Context, w *worker, args json.RawMessage) (string, error) {
	b := w.task
	if b == nil || !b.verifier {
		return "", fmt.Errorf("unknown tool %q", ToolMissionVerdict)
	}
	var a struct {
		Pass *bool  `json:"pass"`
		Note string `json:"note"`
	}
	if err := json.Unmarshal(orEmpty(args), &a); err != nil {
		return "", fmt.Errorf("bad arguments: %v", err)
	}
	if a.Pass == nil {
		return "", fmt.Errorf("pass is required: true or false")
	}
	if !*a.Pass && strings.TrimSpace(a.Note) == "" {
		return "", fmt.Errorf("a fail needs a note: say which criterion is not met and how you saw it")
	}
	mc, err := c.missions()
	if err != nil {
		return "", err
	}
	t, err := mc.Store.VerifySessionTask(ctx, mc.ProfileID, b.session, b.task.ID, *a.Pass, a.Note, b.actor)
	if err != nil {
		return "", err
	}
	v := VerdictView{TaskID: t.ID, Pass: *a.Pass, Status: string(t.Status), Verified: t.Verified, Blocked: t.Blocked,
		Note: "Your verdict is recorded. End now with one line saying PASS or FAIL."}
	return marshal(v)
}
