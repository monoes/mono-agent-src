package surfaces

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// Approving a mission also starts its lead and must name the plan revision on
// screen, which a card cannot do: the plan card offers no approval and says
// where it is given.
func TestThePlanCardOffersNoApproval(t *testing.T) {
	msgs, err := MissionPlan(samplePlan(), 10)
	if err != nil {
		t.Fatal(err)
	}
	s := surfaceOf(t, msgs, "mission-17")
	for id := range s.Components {
		if s.DeclaresAction(id, "mission.approve") {
			t.Fatalf("%s approves", id)
		}
	}
	if !strings.Contains(string(msgs[0]), "approve and start this plan in the Tasks tab") {
		t.Fatalf("the card does not say where to approve:\n%s", msgs[0])
	}
	_, err = Route(act("mission.approve", "mission-17", map[string]any{"sessionId": "17"}), chatevents.UIRef{Kind: RefMissionPlan, ID: "17"})
	if err == nil || !strings.Contains(err.Error(), "not a host action") {
		t.Fatalf("an old card's Approve is still routed: %v", err)
	}
}

// A mission card whose goal or report was cut to fit says so and where the
// whole text is; one that shows its text whole says nothing of the kind.
func TestAMissionCardThatCutsItsTextSaysWhereTheWholeTextIs(t *testing.T) {
	long := strings.Repeat("A goal that keeps going. ", 400)
	plan := samplePlan()
	report := sampleReport()
	cases := []struct {
		name  string
		build func(cut bool) ([][]byte, error)
		id    string
	}{
		{"plan", func(cut bool) ([][]byte, error) {
			p := plan
			if cut {
				p.Goal = long
			}
			return MissionPlan(p, 10)
		}, "mission-17"},
		{"running", func(cut bool) ([][]byte, error) {
			p := plan
			if cut {
				p.Goal = long
			}
			msgs, err := MissionRunning(p, 10)
			return msgs[1:], err // the delete of the plan card it replaces
		}, "mission-17"},
		{"report", func(cut bool) ([][]byte, error) {
			r := report
			if cut {
				r.Report = long
			}
			return MissionReport(r)
		}, "mission-report-17"},
	}
	for _, c := range cases {
		for _, isCut := range []bool{false, true} {
			msgs, err := c.build(isCut)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			s := surfaceOf(t, msgs, c.id)
			note, has := s.Components["whole"]
			if has != isCut {
				t.Fatalf("%s, cut %v: note %v", c.name, isCut, note)
			}
			if isCut && !strings.Contains(note["text"].(string), "Tasks tab: open mission #17") {
				t.Fatalf("%s: %v", c.name, note)
			}
		}
	}
	// A goal up to the card's string cap is shown whole.
	p := plan
	p.Goal = long[:3000]
	msgs, err := MissionPlan(p, 10)
	if err != nil {
		t.Fatal(err)
	}
	if s := surfaceOf(t, msgs, "mission-17"); s.Components["goal"]["text"] != p.Goal {
		t.Fatalf("a 3000 byte goal was cut: %v", s.Components["goal"]["text"])
	}
}

func TestMissionProgressKeepsTheEstimate(t *testing.T) {
	upd, err := MissionProgressUpdate(17, 1, 3, 1, 10, 4.5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upd[0]), `"estimated":4.5`) {
		t.Fatalf("%s", upd[0])
	}
}
