package mcp

import (
	"time"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/tasks"
)

// taskArtifactNoteRunes is where task_get cuts an artifact's note: a task may
// hold tasks.MaxArtifactsPerTask of them, each as long as a comment.
const taskArtifactNoteRunes = 2000

// taskArtifactView is a piece of evidence attached to a session's task
// (task_artifact), its words marked as every written text of a task is.
type taskArtifactView struct {
	ID            int64     `json:"id"`
	At            time.Time `json:"at"`
	Actor         string    `json:"actor"`
	Kind          string    `json:"kind"`
	RefUntrusted  string    `json:"ref_untrusted"`
	NoteUntrusted string    `json:"note_untrusted"`
}

// taskGetDocument is task_get's result: the shared one, and the artifacts of a
// session's task (left out for a task of the personal board, which has none).
type taskGetDocument struct {
	taskGetResult
	Artifacts []taskArtifactView `json:"artifacts,omitempty"`
}

func artifactViews(as []tasks.Artifact) []taskArtifactView {
	out := make([]taskArtifactView, 0, len(as))
	for _, a := range as {
		note := a.Note
		if utf8.RuneCountInString(note) > taskArtifactNoteRunes {
			note = string([]rune(note)[:taskArtifactNoteRunes]) + "\n[cut at 2000 characters: monoagentcli task show has all of it]"
		}
		out = append(out, taskArtifactView{ID: a.ID, At: a.At, Actor: a.Actor, Kind: a.Kind, RefUntrusted: a.Ref, NoteUntrusted: note})
	}
	return out
}
