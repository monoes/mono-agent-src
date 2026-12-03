package coderhost

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/tasks"
)

// The boss reads the draft plans of its children itself, with the revision and digest the approval takes, and approves
// one as read without any operator read (#1814). Before, only the operator could read the digest.
func TestTheBossReadsAPendingPlanAndApprovesItAsRead(t *testing.T) {
	ctx := context.Background()
	f, _, _, kid, _ := planFixture(t, planLim)
	find := func() (BossPendingPlan, bool) {
		got, err := f.st.BossPendingFor(ctx, f.lead(f.pc), "p")
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range got.Plans {
			if p.Session == kid.ID {
				return p, true
			}
		}
		return BossPendingPlan{}, false
	}
	p, ok := find()
	if !ok || p.Rev == 0 || p.Digest == "" || len(p.Tasks) != 1 || p.Tasks[0].Title != "one" || p.Goal != "g" {
		t.Fatalf("pending plan = %+v (found %v)", p, ok)
	}
	if p.ForPerson {
		t.Fatal("a plan inside the limits was marked for the person")
	}
	se, err := f.st.BossApprovePlan(ctx, f.lead(f.pc), "p", p.Session, p.Rev, p.Digest)
	if err != nil || se.State != tasks.SessionRunning {
		t.Fatalf("approving the plan as the boss read it: %+v %v", se, err)
	}
	if _, ok := find(); ok {
		t.Fatal("an approved plan still waits")
	}
}

// A plan over the charter's per-ask limits is listed for the person: the boss sees it waits and does not try.
func TestAPendingPlanOverTheLimitsIsMarkedForThePerson(t *testing.T) {
	lim := planLim
	lim.Tasks = 1
	f, _, _, kid, _ := planFixture(t, lim)
	got, err := f.st.BossPendingFor(context.Background(), f.lead(f.pc), "p")
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, p := range got.Plans {
		if p.Session == kid.ID {
			seen = true
			if !p.ForPerson {
				t.Fatalf("a plan over the task limit was not marked for the person: %+v", p)
			}
		}
	}
	if !seen {
		t.Fatal("the plan over the limits was not listed")
	}
}

func TestOnlyTheBossOfARunningRunReadsWhatWaitsForIt(t *testing.T) {
	ctx := context.Background()
	f, _, _, kid, _ := planFixture(t, planLim)
	// a lead that is not the plan's parent sees none of it
	for name, sc := range map[string]CallerScope{"the child": f.lead(f.cc), "the root": f.lead(f.rc), "the sibling": f.lead(f.s)} {
		got, err := f.st.BossPendingFor(ctx, sc, "p")
		if err != nil {
			continue
		}
		for _, p := range got.Plans {
			if p.Session == kid.ID {
				t.Fatalf("%s read a plan that is not its child's", name)
			}
		}
	}
	if _, err := f.st.BossPendingFor(ctx, OperatorScope{}, "p"); err == nil {
		t.Fatal("an operator scope read the boss's list")
	}
	f.st.SetDoomsdayRoute(nil)
	if _, err := f.st.BossPendingFor(ctx, f.lead(f.pc), "p"); !errors.Is(err, ErrDoomsdayOff) {
		t.Fatalf("mode off: %v", err)
	}
}

// An open budget request of a session below the boss is listed with the id the grant takes.
func TestTheBossReadsTheOpenBudgetRequestsBelowIt(t *testing.T) {
	ctx := context.Background()
	f := newAskTree(t)
	if err := f.st.SetBudget("p", f.cc, 5); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetBudget("p", f.rc, 50); err != nil {
		t.Fatal(err)
	}
	b, err := f.st.RequestBudget(f.lead(f.cc), "p", f.C.ID, TargetLead, 0, 1, "need more")
	if err != nil {
		t.Fatal(err)
	}
	routeFor(f, true)
	got, err := f.st.BossPendingFor(ctx, f.lead(f.rc), "p")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Budget) != 1 || got.Budget[0].RequestID != b.ID || got.Budget[0].AmountUSD != 1 || got.Budget[0].Reason != "need more" || got.Budget[0].ForPerson {
		t.Fatalf("budget requests = %+v", got.Budget)
	}
	if g, err := f.st.BossGrantBudget(ctx, f.lead(f.rc), "p", got.Budget[0].RequestID, 1_000_000); err != nil || g.Status != BudgetRequestGranted {
		t.Fatalf("granting what the boss read: %+v %v", g, err)
	}
	b2, err := f.st.RequestBudget(f.lead(f.cc), "p", f.C.ID, TargetLead, 0, 3, "much more")
	if err != nil {
		t.Fatal(err)
	}
	got, err = f.st.BossPendingFor(ctx, f.lead(f.rc), "p")
	if err != nil || len(got.Budget) != 1 || got.Budget[0].RequestID != b2.ID {
		t.Fatalf("a granted request is gone and the new one waits: %+v %v", got.Budget, err)
	}
	// the requester's own lead is not above it
	if mine, err := f.st.BossPendingFor(ctx, f.lead(f.gc), "p"); err == nil && len(mine.Budget) != 0 {
		t.Fatalf("a session below the requester read its request: %+v", mine.Budget)
	}
}

// A plan the boss's approval parks for the person waits in the person's inbox, and the person approves it there.
func TestAPlanTheBossParksWaitsInThePersonsInbox(t *testing.T) {
	ctx := context.Background()
	lim := planLim
	lim.Tasks = 1
	f, _, _, kid, v := planFixture(t, lim)
	if _, err := f.st.BossApprovePlan(ctx, f.lead(f.pc), "p", kid.ID, v.Rev, v.Digest); !errors.Is(err, ErrParked) {
		t.Fatalf("over the task limit: %v", err)
	}
	it, ok, err := f.st.PlanApprovalItem("p", kid.ID)
	if err != nil || !ok || it.ConversationID != f.pc {
		t.Fatalf("the parked plan's person item: %+v %v %v", it, ok, err)
	}
	se, err := f.ts.ApproveSessionAsPerson(ctx, "p", kid.ID, opActor, tasks.PlanGuard{Rev: v.Rev, Digest: v.Digest})
	if err != nil || se.State != tasks.SessionRunning {
		t.Fatalf("the person approving it: %+v %v", se, err)
	}
}
