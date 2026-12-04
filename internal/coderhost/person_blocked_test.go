package coderhost

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// A blocked task holds what waits on it, directly or through other tasks: none of that is open work for the lead, the
// mission reads as waiting for the person, and the blocked task raises one person item.
func TestABlockedTaskHoldsItsDependentsAndRaisesOnePersonItem(t *testing.T) {
	h, _, st := newHost(t)
	family(t, st, 1)
	se, ts := missionOfMaster(t, st, true)
	ctx := context.Background()
	plan, err := ts.PlanOfSession(ctx, "p", se.ID, opActor)
	if err != nil || len(plan.Tasks) != 2 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	a, b := plan.Tasks[0].ID, plan.Tasks[1].ID
	if _, err := ts.AddDependencies(ctx, "p", se.ID, b, []int64{a}, opActor); err != nil {
		t.Fatal(err)
	}
	c, err := ts.AddSessionTask(ctx, "p", se.ID, tasksInput("third", b), opActor)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := h.missionOf("p", "m"); m == nil || m.Open != 3 || !m.open() {
		t.Fatalf("before the block: %+v", m)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	m, ok := h.missionOf("p", "m")
	if !ok || m == nil || m.Open != 0 || m.Held != 2 || m.Blocked != 1 || m.FirstBlocked != a {
		t.Fatalf("after the block (b and c #%d wait on a): %+v", c.ID, m)
	}
	if m.open() || h.leadWithOpenWork("p", "m") {
		t.Fatal("a mission whose only work waits on a blocked task still counts as open work")
	}
	if line := waitingLine(m); !strings.Contains(line, fmt.Sprintf("Waiting for the person: task #%d is blocked", a)) {
		t.Fatalf("waiting line = %q", line)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 0 {
		t.Fatalf("reading the items raised one (a read writes nothing): %+v", items)
	}
	for i := 0; i < 2; i++ {
		h.checkinPass(time.Now()) // the host raises the item; a second pass makes no second one
		items, err := st.OpenPersonItems("p")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, it := range items {
			if it.Kind == ItemBlockedTask {
				n++
				if it.RefID != a || it.ConversationID != "m" {
					t.Fatalf("item = %+v", it)
				}
			}
		}
		if n != 1 {
			t.Fatalf("look %d: %d blocked_task items, want 1", i, n)
		}
	}
	var rows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM coder_session_person_items WHERE kind = ?`, ItemBlockedTask).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("stored items = %d %v", rows, err)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET blocked = 0 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 0 {
		t.Fatalf("an unblocked task still waits for the person: %+v", items)
	}
	if m, _ := h.missionOf("p", "m"); m.Held != 0 || !m.open() {
		t.Fatalf("after unblocking: %+v", m)
	}
}

// A blocked task of a draft (not running) mission raises no item.
func TestABlockedTaskOfADraftRaisesNoItem(t *testing.T) {
	_, _, st := newHost(t)
	family(t, st, 1)
	se, ts := missionOfMaster(t, st, false)
	plan, err := ts.PlanOfSession(context.Background(), "p", se.ID, opActor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, plan.Tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RaiseBlockedTaskItems(); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
}

// A paused mission's blocked task is not listed: the drop and keep refuse a session that is not running, so the person
// would be shown an item that no answer can close. Resumed, it is listed again.
func TestABlockedTaskOfAPausedMissionIsNotListed(t *testing.T) {
	_, _, st := newHost(t)
	family(t, st, 1)
	se, ts := missionOfMaster(t, st, true)
	ctx := context.Background()
	plan, err := ts.PlanOfSession(ctx, "p", se.ID, opActor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, plan.Tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RaiseBlockedTaskItems(); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 1 {
		t.Fatalf("running: items = %+v", items)
	}
	if _, err := st.db.Exec(`UPDATE task_sessions SET state = 'paused' WHERE id = ?`, se.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 0 {
		t.Fatalf("paused: items = %+v", items)
	}
	if _, _, ok, err := st.BlockedTaskItem("p", plan.Tasks[0].ID); err != nil || ok {
		t.Fatalf("paused: the item is still answerable: ok=%v err=%v", ok, err)
	}
	if _, err := st.db.Exec(`UPDATE task_sessions SET state = 'running' WHERE id = ?`, se.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.OpenPersonItems("p"); len(items) != 1 {
		t.Fatalf("resumed: items = %+v", items)
	}
}

// #1862: a task blocked again after the person unblocked it (the start limit of #1825) gets a new item, with a new id, so
// the app tells the person again; a pass with no new block keeps the item as it is.
func TestATaskBlockedAgainRaisesANewItem(t *testing.T) {
	_, _, st := newHost(t)
	family(t, st, 1)
	se, ts := missionOfMaster(t, st, true)
	plan, err := ts.PlanOfSession(context.Background(), "p", se.ID, opActor)
	if err != nil {
		t.Fatal(err)
	}
	a := plan.Tasks[0].ID
	block := func(at string) {
		t.Helper()
		if _, err := st.db.Exec(`UPDATE tasks SET status = 'review', blocked = 1 WHERE id = ?`, a); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`INSERT INTO task_events (task_id, at, actor, kind, from_status, to_status, note) VALUES (?, ?, 'host', 'blocked', 'review', 'review', '')`, a, at); err != nil {
			t.Fatal(err)
		}
	}
	item := func(look string) PersonItem {
		t.Helper()
		if err := st.RaiseBlockedTaskItems(); err != nil {
			t.Fatal(err)
		}
		items, err := st.OpenPersonItems("p")
		if err != nil || len(items) != 1 || items[0].Kind != ItemBlockedTask || items[0].RefID != a {
			t.Fatalf("%s: items = %+v %v", look, items, err)
		}
		return items[0]
	}
	block("2026-12-01T10:00:00Z")
	first := item("first block")
	if again := item("a second pass"); again.ID != first.ID || again.CreatedAt != first.CreatedAt {
		t.Fatalf("a pass with no new block replaced the item: %+v then %+v", first, again)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET blocked = 0 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	if err := st.RaiseBlockedTaskItems(); err != nil {
		t.Fatal(err)
	}
	block("2026-12-01T11:00:00Z")
	second := item("blocked again")
	if second.ID == first.ID || second.CreatedAt != "2026-12-01T11:00:00Z" {
		t.Fatalf("the task blocked again kept its old item: %+v then %+v", first, second)
	}
	var rows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM coder_session_person_items WHERE kind = ?`, ItemBlockedTask).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("stored items = %d %v", rows, err)
	}
}

func tasksInput(title string, deps ...int64) tasks.SessionTaskInput {
	return tasks.SessionTaskInput{Title: title, Acceptance: "it works", DependsOn: deps}
}
