package ai

import "testing"

// A kept worker keeps the turn it first ran in (migration 178), so a later
// turn that re-engages it knows the cards it made then are its own.
func TestAKeptWorkerKeepsTheTurnItFirstRanIn(t *testing.T) {
	s, _ := newChatEventStore(t)
	c, err := s.CreateConversation("p1", "agent", "general", "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	since := func() string {
		ws, err := s.ListOrgWorkers("p1", c.ID, 0)
		if err != nil || len(ws) != 1 {
			t.Fatalf("%v %+v", err, ws)
		}
		return ws[0].SinceTurn
	}
	for _, step := range []struct{ turn, since, want string }{
		{"t1", "t1", "t1"}, // hired in t1
		{"t2", "t1", "t1"}, // re-engaged in t2
		{"t5", "t5", "t5"}, // the id went to a worker of t5
	} {
		if err := s.SaveOrgWorker("p1", c.ID, OrgWorker{AgentID: "w1", TurnID: step.turn, Role: "r", Access: "full", Runtime: "claude", SessionID: "s", SinceTurn: step.since}); err != nil {
			t.Fatal(err)
		}
		if got := since(); got != step.want {
			t.Fatalf("after %s: since %q, want %q", step.turn, got, step.want)
		}
	}
}
