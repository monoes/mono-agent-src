package tasks

import (
	"errors"
	"testing"
)

// The host's own records of a writer's work (its branch, its commits, a merge) are written by the operator's process,
// under the label "host" and not "you", so the task history does not say the person attached them (#1862). The store's
// rule is unchanged: only the operator's process writes those kinds, and no agent may act under the label.
func TestTheHostActorWritesTheOperatorsKindsUnderItsOwnLabel(t *testing.T) {
	s, db, _ := newTestStore(t)
	host := Actor{Kind: Human, Host: true}
	if got := host.Label(); got != "host" {
		t.Fatalf("the host's label is %q, want host", got)
	}
	if got := (Actor{Kind: Human}).Label(); got != "you" {
		t.Fatalf("the person's label is %q, want you", got)
	}
	se := mustSession(t, s, "default", "m")
	tk := mustTask(t, s, "default", se.ID, "a")
	mustRun(t, s, "default", se)
	a, err := s.AddArtifact(bg, "default", se.ID, tk.ID, ArtifactInput{Kind: ArtifactBranch, Ref: "monoagent/t1/w1"}, host)
	if err != nil || a.Actor != "host" {
		t.Fatalf("the host's branch artifact: %+v %v", a, err)
	}
	var actor string
	if err := db.QueryRow(`SELECT actor FROM task_events WHERE task_id = ? AND kind = 'artifact'`, tk.ID).Scan(&actor); err != nil || actor != "host" {
		t.Fatalf("the history names %q (%v), want host", actor, err)
	}
	for _, kind := range []string{ArtifactBranch, ArtifactAttempt, ArtifactMerge} {
		if _, err := s.AddArtifact(bg, "default", se.ID, tk.ID, ArtifactInput{Kind: kind, Ref: "monoagent/t1/w1"}, bot("w1")); !errors.Is(err, ErrOperatorOnly) {
			t.Errorf("an agent recorded a %s artifact: %v", kind, err)
		}
	}
	for _, name := range []string{"host", "Host", "HOST"} {
		if err := CheckAgentName(name); !errors.Is(err, ErrInvalid) {
			t.Errorf("an agent may be named %q: %v", name, err)
		}
	}
}
