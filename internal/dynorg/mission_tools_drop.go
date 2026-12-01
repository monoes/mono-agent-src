package dynorg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// ToolMissionTaskDropPropose is the lead's proposal to drop a blocked task, or to replace it by one new task. It only asks:
// the person approves or denies it (task session person drop / keep), and nothing changes before.
const ToolMissionTaskDropPropose = "mission_task_drop_propose"

func missionDropToolSpec() monomind.ToolSpec {
	return monomind.ToolSpec{Name: ToolMissionTaskDropPropose,
		Description: "Propose to the person to drop a blocked task of the running mission, or to replace it by one new task. A blocked task never settles, so what depends on it (the integration check too) waits for good. " +
			"Only the person approves: nothing changes until they do, and you are told their answer. On approval the task is archived with your reason, the replacement (if any) takes its place with its dependencies and notes, and what waited for the task waits for the replacement, or for nothing.",
		Schema: obj(map[string]any{
			"task":   map[string]any{"type": "integer", "description": "The blocked task."},
			"reason": str("Why it should be dropped or replaced; the person reads it."),
			"replacement": obj(map[string]any{
				"title":      str("The replacement's outcome."),
				"acceptance": str("How the replacement is checked."),
			}, "title", "acceptance"),
		}, "task", "reason")}
}

func (c *Conductor) missionTaskDropPropose(ctx context.Context, m *MissionConfig, args json.RawMessage) (string, error) {
	var a struct {
		Task        int64  `json:"task"`
		Reason      string `json:"reason"`
		Replacement *struct {
			Title      string `json:"title"`
			Acceptance string `json:"acceptance"`
		} `json:"replacement"`
	}
	if err := json.Unmarshal(orEmpty(args), &a); err != nil {
		return "", fmt.Errorf("bad arguments: %v", err)
	}
	if a.Task <= 0 || strings.TrimSpace(a.Reason) == "" {
		return "", errors.New("name the blocked task (task) and say why (reason)")
	}
	se, err := m.mustActive(ctx)
	if err != nil {
		return "", err
	}
	var repl *tasks.DropReplacement
	if a.Replacement != nil {
		repl = &tasks.DropReplacement{Title: a.Replacement.Title, Acceptance: a.Replacement.Acceptance}
	}
	p, err := m.Store.ProposeTaskDrop(ctx, m.ProfileID, se.ID, a.Task, a.Reason, repl, m.actor(se.ID))
	if err != nil {
		return "", err
	}
	return marshal(map[string]any{"proposed": true, "task": a.Task, "proposal": p.EventID,
		"next": "The person sees the proposal with the blocked task and answers it; nothing changes until then. Do not work around the blocked task meanwhile."})
}
