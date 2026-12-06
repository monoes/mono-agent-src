package chat

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/monoes/mono-agent/internal/a2ui/surfaces"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/tasks"
)

// Between turns, the card sync brings a mission's plan card up to date with
// the mission: its bars and summary, and the running card once the plan was
// approved. A sync with nothing new writes nothing, and while a turn runs the
// turn moves the card itself (#1792).
func TestTheCardSyncRefreshesAMissionCardBetweenTurns(t *testing.T) {
	r := newSysRig(t)
	startChat(t, r)
	r.cli.outputs["hil list"] = `[]`
	db, err := storage.NewDatabase(r.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ts, ctx, op := tasks.NewStore(db.DB), context.Background(), tasks.Actor{Kind: tasks.Human}
	se, err := ts.CreateSession(ctx, "default", tasks.SessionInput{Title: "Ship", Goal: "g", ConversationID: r.conv.ID, Kind: tasks.SessionKindMission}, op)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.AddSessionTask(ctx, "default", se.ID, tasks.SessionTaskInput{Title: "a step", Acceptance: "it is done"}, op); err != nil {
		t.Fatal(err)
	}
	msgs, err := surfaces.MissionPlan(chatevents.MissionPlanPayload{SessionID: se.ID, Title: "Ship", Goal: "g", TaskCount: 1}, 0)
	r.show(t, chatevents.UIRef{Kind: surfaces.RefMissionPlan, ID: strconv.FormatInt(se.ID, 10)}, msgs, err)
	id := surfaces.MissionSurfaceID(se.ID)
	summary := func() string {
		data, _ := r.surfaceNow(t, id).Data.(map[string]any)
		mission, _ := data["mission"].(map[string]any)
		return fmt.Sprint(mission["summary"])
	}
	cardTurns := func() int {
		turns, _, err := r.store.ListCardTurns(r.conv.ID, "default", "", 200)
		if err != nil {
			t.Fatal(err)
		}
		return len(turns)
	}

	res := syncHIL(t, r)
	if fmt.Sprint(res.Refreshed) != "["+id+"]" || summary() == "Waiting for approval" {
		t.Fatalf("first sync: %+v, summary %q", res, summary())
	}
	before := cardTurns()
	if res := syncHIL(t, r); len(res.Refreshed) != 0 || cardTurns() != before {
		t.Fatalf("a sync with nothing new wrote: %+v", res)
	}

	if _, err := ts.ApproveSession(ctx, "default", se.ID, op); err != nil {
		t.Fatal(err)
	}
	// While a turn runs, the turn moves its cards.
	if _, _, err := r.store.CreateTurn(r.conv.ID, "default", "running", "i", "go on"); err != nil {
		t.Fatal(err)
	}
	if res := syncHIL(t, r); len(res.Refreshed) != 0 {
		t.Fatalf("refreshed during a turn: %+v", res)
	}
	if _, _, err := r.store.FinalizeTurn("default", r.conv.ID, "running", chatevents.StatusCompleted, "", nil, false); err != nil {
		t.Fatal(err)
	}
	res = syncHIL(t, r)
	card := r.surfaceNow(t, id)
	if fmt.Sprint(res.Refreshed) != "["+id+"]" || card.Components["btn-edit"] != nil || !card.DeclaresAction("btn-stop", "mission.stop") {
		t.Fatalf("after approval: %+v %+v", res, card.Components)
	}
}
