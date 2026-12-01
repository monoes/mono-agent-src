package mcp

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/tasks"
)

// What a worker attached with task_artifact, a verifier reads back with
// task_get; the words are marked untrusted and a long note is cut.
func TestTaskGetShowsASessionTasksArtifacts(t *testing.T) {
	f := newTaskFixture(t, taskSetup{readOnly: true})
	se, ts := f.sessionWith(false, false, "parse")
	if _, err := f.Store.AddArtifact(opCtx, "default", se.ID, ts[0].ID,
		tasks.ArtifactInput{Kind: "test", Ref: "go test ./parse", Note: strings.Repeat("é", 3000)}, sessOperator); err != nil {
		t.Fatal(err)
	}
	got := f.doc("task_get", map[string]any{"id": ts[0].ID, "session": se.ID})
	list, _ := got["artifacts"].([]any)
	if len(list) != 1 {
		t.Fatalf("task_get artifacts: %v", got["artifacts"])
	}
	a := list[0].(map[string]any)
	note, _ := a["note_untrusted"].(string)
	if a["kind"] != "test" || a["ref_untrusted"] != "go test ./parse" || a["ref"] != nil || !strings.Contains(note, "[cut at 2000 characters") || len([]rune(note)) > 2100 {
		t.Fatalf("an artifact: %v", a)
	}

	personal := f.add("default", "on the board", true)
	if d := f.doc("task_get", map[string]any{"id": personal.ID}); d["artifacts"] != nil {
		t.Fatalf("a personal task has artifacts: %v", d)
	}
}
