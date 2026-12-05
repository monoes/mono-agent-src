package task

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

// #1833: a pursuit that waits for the person is an item of the person inbox, with the reason and the next step in the host's
// words, and for a goal check that waits for their answers the check to read.
func TestPersonInboxShowsAPursuitThatWaitsForThePerson(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	s, _ := confirmedGoalMission(t, db)
	mustTaskJSON(t, db, "default", &pursuitDoc{}, "", "session", "pursuit", "start", id(s))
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
	exec(`UPDATE task_sessions SET state = 'running' WHERE id = ?`, s)
	exec(`INSERT INTO mission_pursuit_state (session_id, waiting, updated_at) VALUES (?, 'checks-used', '2026-12-01T00:00:00Z')`, s)
	// raised for the reason recorded now, as the host raises it (#1862: an item is listed only for the reason it was raised for)
	exec(`INSERT INTO coder_session_person_items (profile_id, conversation_id, kind, ref_id, created_at, reason) VALUES ('default', 'conv-lead', 'pursuit_waiting', ?, '2026-12-01T00:00:00Z', 'checks-used')`, s)

	var l personList
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 1 {
		t.Fatalf("items = %+v", l.Items)
	}
	it := l.Items[0]
	if it.Kind != "pursuit_waiting" || it.SessionID != s || it.Waiting != "checks-used" || !strings.Contains(it.WaitingWhy, "goal checks are used up") ||
		!strings.Contains(it.Next, "task session goal check") || it.NextAction != "act_on_mission" || it.CheckID != 0 {
		t.Fatalf("item = %+v", it)
	}
	out, _, err := runTask(t, db, "default", false, "", "session", "person", "inbox")
	if err != nil || !strings.Contains(out, "pursuit_waiting  session #"+id(s)) || !strings.Contains(out, "next: ") {
		t.Fatalf("text inbox: %v\n%s", err, out)
	}

	// paused by the person: nothing waits for them that they have not chosen
	exec(`UPDATE mission_pursuit SET paused_by = 'you' WHERE session_id = ?`, s)
	l = personList{}
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 0 {
		t.Fatalf("a paused pursuit's wait is still an item: %+v", l.Items)
	}
	exec(`UPDATE mission_pursuit SET paused_by = '' WHERE session_id = ?`, s)

	// a running goal check is the host's to finish: no item
	exec(`UPDATE mission_pursuit_state SET waiting = 'goal-check' WHERE session_id = ?`, s)
	l = personList{}
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 0 {
		t.Fatalf("a running goal check is an item: %+v", l.Items)
	}
}
