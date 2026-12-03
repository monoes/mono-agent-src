package dynorg

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/tasks"
)

// The lead of a direction session (spawned below a mission or a boss for its own chat) works its own session: the mission
// tools find it and its turns are charged to it. Before, only a session of kind mission counted, so a direction's lead was
// told to call mission_plan and its spend was never recorded.
func TestADirectionLeadWorksAndIsChargedToItsOwnSession(t *testing.T) {
	r := newRig(t, rigOpts{conv: "conv-m", budget: 5})
	r.add(spec{title: "mission work"})
	r.approve()
	dir, err := r.store.CreateSession(tbg, "default", tasks.SessionInput{Title: "docs", Goal: "write the docs", ConversationID: "conv-d",
		ParentSessionID: r.sid, Kind: tasks.SessionKindDirection, BudgetUSD: 1}, operator)
	if err != nil {
		t.Fatal(err)
	}
	lead := r.conductorFor(Limits{MaxAgents: 5, MaxConcurrent: 3}, r.leadOf("conv-d"))
	out := r.call(lead, ToolMissionAddTasks, `{"tasks":[{"ref":"x","title":"write it","acceptance":"`+"`go test`"+` exits 0","files":["x.go"],"size":"s"}]}`)
	if !strings.Contains(out, "task_ids") {
		t.Fatalf("a direction lead adding to its own session: %s", out)
	}
	if _, err := r.store.ApproveSession(tbg, "default", dir.ID, operator); err != nil {
		t.Fatal(err)
	}
	if !lead.ChargeLeadTurn(tbg, 0.25) {
		t.Fatal("the direction lead's turn was not charged")
	}
	se, err := r.store.GetSession(tbg, "default", dir.ID, operator)
	if err != nil || se.SpentUSD < 0.249 || se.SpentUSD > 0.251 {
		t.Fatalf("the direction session spent %v (%v), want 0.25", se.SpentUSD, err)
	}
	if r.session().SpentUSD != 0 {
		t.Fatalf("the mission was charged for the direction lead's turn: %v", r.session().SpentUSD)
	}
}
