package task

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

// #1861: a finish the host's check did not settle is an item of the person inbox while its run runs, and it says what the
// person can do instead of "answer it where it was raised".
func TestPersonInboxShowsAFinishThePersonDecides(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	s, _ := goalMission(t, db, "mission")
	d, err := storage.NewDatabase(db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE task_sessions SET conversation_id = 'conv-boss', doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, s)
	exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', 'running', x'00')`)
	exec(`INSERT INTO coder_session_person_items (profile_id, conversation_id, kind, ref_id, created_at) VALUES ('default', 'conv-boss', 'finish_decide', ?, '2026-12-01T00:00:00Z')`, s)

	var l personList
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 1 || l.Items[0].Kind != "finish_decide" || l.Items[0].RefID != s {
		t.Fatalf("items = %+v", l.Items)
	}
	out, _, err := runTask(t, db, "default", false, "", "session", "person", "inbox")
	if err != nil || !strings.Contains(out, "finish_decide  item ") || !strings.Contains(out, "doomsday finish --begin") || strings.Contains(out, "where it was raised") {
		t.Fatalf("text inbox: %v\n%s", err, out)
	}

	// the run is stopping: nothing is left to decide (a run's state moves one step at a time, so not straight to quiescent)
	exec(`UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'default' AND generation = 1`)
	l = personList{}
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 0 {
		t.Fatalf("the item of a stopped run is still open: %+v", l.Items)
	}
}
