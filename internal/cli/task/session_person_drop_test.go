package task

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/tasks"
)

// blockedWithProposal is a running mission of the chat conv-lead with a <- b, a blocked, and the lead's proposal to drop a.
func blockedWithProposal(t *testing.T) (db string, se, a, b, proposal int64) {
	t.Helper()
	db = newTaskTestDB(t)
	se = sessionNew(t, db, "m", "--conversation", "conv-lead", "--kind", "mission")
	a = sessionAdd(t, db, se, "a")
	b = sessionAdd(t, db, se, "b", "--depends-on", id(a))
	mustTaskJSON(t, db, "default", &map[string]any{}, "", "session", "approve", id(se))
	d, err := storage.NewDatabase(db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.DB.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	if err := coderhost.NewStore(d.DB).RaiseBlockedTaskItems(); err != nil { // the host's check-in pass does this
		t.Fatal(err)
	}
	lead := tasks.Actor{Kind: tasks.Agent, Name: tasks.MissionPlannerName, Session: se, MissionPlanner: true}
	p, err := tasks.NewStore(d.DB).ProposeTaskDrop(context.Background(), "default", se, a, "not needed any more", nil, lead)
	if err != nil {
		t.Fatal(err)
	}
	return db, se, a, b, p.EventID
}

func TestPersonInboxShowsTheBlockedTaskAndTheProposal(t *testing.T) {
	t.Parallel()
	db, se, a, _, p := blockedWithProposal(t)
	var l personList
	mustTaskJSON(t, db, "default", &l, "", "session", "person", "inbox")
	if len(l.Items) != 1 {
		t.Fatalf("items = %+v", l.Items)
	}
	it := l.Items[0]
	if it.Kind != "blocked_task" || it.TaskID != a || it.SessionID != se || it.TaskTitle != "a" || it.LeadConversation != "conv-lead" ||
		it.DropProposal == nil || it.DropProposal.EventID != p || it.DropProposal.Reason != "not needed any more" {
		t.Fatalf("item = %+v", it)
	}
	out, _, err := runTask(t, db, "default", false, "", "session", "person", "inbox")
	if err != nil || !strings.Contains(out, "task #"+id(a)) || !strings.Contains(out, "proposes to drop it") {
		t.Fatalf("text inbox: %v\n%s", err, out)
	}
}

// An agent never answers the proposal, in any agent context: the task stays blocked and nothing is queued.
func TestPersonDropAndKeepRefuseEveryAgentContext(t *testing.T) {
	t.Parallel()
	for name, setup := range opsAgentContexts {
		t.Run(name, func(t *testing.T) {
			db, se, a, _, p := blockedWithProposal(t)
			extra := setup(t)
			for _, v := range [][]string{{"drop", id(a), "--proposal", id(p)}, {"keep", id(a), "--note", "no"}} {
				doc := failedTaskJSON(t, db, "default", 3, append(append([]string{"session", "person"}, v...), extra...)...)
				if doc["code"] != "operator_only" {
					t.Errorf("%v: %v, want operator_only", v, doc)
				}
			}
			if tk := sessionTask(t, db, se, a); tk.Status != "review" || !tk.Blocked {
				t.Fatalf("a refused agent changed the task: %+v", tk)
			}
			if n := len(queuedFor(t, db, "conv-lead")); n != 0 {
				t.Fatalf("a refused agent queued %d messages", n)
			}
		})
	}
}

func TestPersonDropArchivesTheTaskFreesItsDependentsAndTellsTheLead(t *testing.T) {
	t.Parallel()
	db, se, a, b, p := blockedWithProposal(t)
	doc := failedTaskJSON(t, db, "default", 3, "session", "person", "drop", id(a))
	if !strings.Contains(doc["error"].(string), "--proposal") {
		t.Fatalf("a drop without --proposal: %v", doc)
	}
	mustTaskJSON(t, db, "default", &map[string]any{}, "", "session", "person", "drop", id(a), "--proposal", id(p))
	if tk := sessionTask(t, db, se, a); tk.Status != "archived" || tk.Blocked || tk.Verified {
		t.Fatalf("the dropped task: %+v", tk)
	}
	if tk := sessionTask(t, db, se, b); len(tk.DependsOn) != 0 {
		t.Fatalf("b still waits for %v", tk.DependsOn)
	}
	if msgs := queuedFor(t, db, "conv-lead"); len(msgs) != 1 || !strings.Contains(msgs[0], "approved your proposal to drop task #"+id(a)) {
		t.Fatalf("lead messages = %q", msgs)
	}
	if items := openItems(t, db); len(items) != 0 {
		t.Fatalf("a dropped task's item closes: %+v", items)
	}
}

func TestPersonKeepLeavesTheTaskBlockedAndTellsTheLead(t *testing.T) {
	t.Parallel()
	db, se, a, b, p := blockedWithProposal(t)
	mustTaskJSON(t, db, "default", &map[string]any{}, "", "session", "person", "keep", id(a), "--note", "I will fix it")
	if tk := sessionTask(t, db, se, a); tk.Status != "review" || !tk.Blocked {
		t.Fatalf("a kept task changed: %+v", tk)
	}
	if tk := sessionTask(t, db, se, b); len(tk.DependsOn) != 1 || tk.DependsOn[0] != a {
		t.Fatalf("a keep rewired b: %v", tk.DependsOn)
	}
	if msgs := queuedFor(t, db, "conv-lead"); len(msgs) != 1 || !strings.Contains(msgs[0], "turned down your proposal") || !strings.Contains(msgs[0], "I will fix it") {
		t.Fatalf("lead messages = %q", msgs)
	}
	if doc := failedTaskJSON(t, db, "default", 3, "session", "person", "drop", id(a), "--proposal", id(p)); doc["code"] == nil {
		t.Fatalf("a turned-down proposal was dropped: %v", doc)
	}
	if items := openItems(t, db); len(items) != 1 {
		t.Fatalf("the blocked task still waits for the person: %+v", items)
	}
}

func sessionTask(t *testing.T, db string, se, task int64) tasks.Task {
	t.Helper()
	d, err := storage.NewDatabase(db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := tasks.NewStore(d.DB).SessionTask(context.Background(), "default", se, task, tasks.Actor{Kind: tasks.Human})
	if err != nil {
		t.Fatal(err)
	}
	return got.Task
}

// The lead is told in the drop's own transaction: when it cannot be told (its queue is full) nothing is dropped, so an
// approved drop is never left untold.
func TestPersonDropThatCannotTellTheLeadDropsNothing(t *testing.T) {
	t.Parallel()
	db, se, a, b, p := blockedWithProposal(t)
	d, err := storage.NewDatabase(db)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < coderhost.MaxPendingPerChat; i++ {
		if _, err := d.DB.Exec(`INSERT INTO coder_session_commands (profile_id, conversation_id, kind, turn_id, message, status, created_at, updated_at)
			VALUES ('default', 'conv-lead', 'send', ?, 'x', 'pending', 'x', 'x')`, "fill-"+id(int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	doc := failedTaskJSON(t, db, "default", 1, "session", "person", "drop", id(a), "--proposal", id(p))
	if !strings.Contains(doc["error"].(string), "lead could not be told") {
		t.Fatalf("drop: %v", doc)
	}
	if tk := sessionTask(t, db, se, a); tk.Status != "review" || !tk.Blocked {
		t.Fatalf("the task was dropped without the lead told: %+v", tk)
	}
	if tk := sessionTask(t, db, se, b); len(tk.DependsOn) != 1 || tk.DependsOn[0] != a {
		t.Fatalf("b was rewired: %v", tk.DependsOn)
	}
}
