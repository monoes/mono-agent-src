package coderhost

import "testing"

// A mission whose only open work waits on a blocked task can start nothing: the pursuit waits for the person ("blocked") and
// neither calls the judge nor wakes the lead. Unblocking the task lets it go on.
func TestAPursuitWhoseWorkWaitsOnABlockedTaskWaitsForThePerson(t *testing.T) {
	w := newPursuitWorld(t)
	w.exec(`INSERT INTO tasks (id, profile_id, title, status, position, session_id, kind, blocked, created_at, updated_at) VALUES (500, 'p', 'stuck', 'review', 1, 77, 'task', 1, 'x', 'x')`)
	w.exec(`INSERT INTO task_deps (task_id, depends_on_task_id) SELECT id, 500 FROM tasks WHERE session_id = 77 AND id <> 500`)
	w.rounds(3)
	if w.model.count() != 0 || len(w.wakes()) != 0 || w.waiting() != "blocked" {
		t.Fatalf("judge calls %d, wake-ups %d, waiting %q", w.model.count(), len(w.wakes()), w.waiting())
	}
	w.exec(`UPDATE tasks SET blocked = 0 WHERE id = 500`)
	w.rounds(1)
	if w.waiting() != "" || w.model.count() == 0 {
		t.Fatalf("after unblocking: judge calls %d, waiting %q", w.model.count(), w.waiting())
	}
}
