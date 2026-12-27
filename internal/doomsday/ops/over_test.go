package ops

import (
	"math"
	"slices"
	"testing"
)

// ForThePerson says what Decide would park, without charging, approving or parking anything.
func TestForThePersonAgreesWithWhatDecideParks(t *testing.T) {
	r := newRig(t)
	for _, tc := range []struct {
		name string
		op   string
		set  func()
		want string // "" inside the limits
	}{
		{"a plan inside the limits", OpPlanApprove, func() {}, ""},
		{"a plan over the task limit", OpPlanApprove, func() { r.f.plan.Tasks = 11 }, LimitAskTasks},
		{"a plan at full access", OpPlanApprove, func() { r.f.plan.Access = "full" }, LimitNeverLiftable},
		{"an ask of a class not lifted", OpAskAnswer, func() { r.f.ask.Class = "legal" }, LimitClass},
		{"a grant to a target not lifted", OpSpendGrant, func() { r.f.grant.Target = "other" }, LimitGrantTarget},
		{"a grant asking more than one grant may give", OpSpendGrant, func() { r.f.grant.AmountMicro = 40_000_000 }, ""}, // the boss may grant part
		{"plan.approve not enabled", OpPlanApprove, func() { r.c.act.Constraints.PlanApprove = nil }, LimitNotEnabled},
		{"a subject no longer open", OpAskAnswer, func() { r.f.ask.Class, r.f.ask.Open = "legal", false }, ""},
	} {
		r = newRig(t)
		tc.set()
		over, err := r.e.ForThePerson(bg, "default", tc.op, 1)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if (tc.want == "") != (len(over) == 0) || (tc.want != "" && !slices.Contains(over, tc.want)) {
			t.Fatalf("%s: over %v, want %q", tc.name, over, tc.want)
		}
		if len(r.l.consumed) != 0 || len(r.pk.parks) != 0 || len(r.a.rows) != 0 {
			t.Fatalf("%s: the look charged, parked or audited", tc.name)
		}
	}
}

func TestNoCeilingAllowsAnySpendAndStillEnforcesOtherLimits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spend int64
		tasks int
		want  Verdict
		over  string
	}{
		{"unlimited plan (MaxInt64)", math.MaxInt64, 2, Approved, ""},
		{"plan above nominal $100 cap", 101_000_000, 2, Approved, ""},
		{"plan over task limit still parks", 101_000_000, 11, Parked, LimitAskTasks},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.c.act.Constraints.NoCeiling = true
			r.c.act.Constraints.PlanApprove.SpendMicro = 0
			r.c.act.Constraints.AskAnswer.SpendMicro = 0
			r.c.act.Constraints.Run.SpendMicro = 0
			r.f.plan.SpendMicro = tc.spend
			r.f.plan.Tasks = tc.tasks

			over, err := r.e.ForThePerson(bg, "default", OpPlanApprove, 1)
			if err != nil {
				t.Fatalf("ForThePerson: %v", err)
			}
			if (tc.over == "") != (len(over) == 0) || (tc.over != "" && !slices.Contains(over, tc.over)) {
				t.Fatalf("ForThePerson = %v, want %q", over, tc.over)
			}

			dec, err := r.e.Decide(bg, planReq("ap-"+tc.name))
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if dec.Verdict != tc.want {
				t.Fatalf("verdict = %v (exceeded %v), want %v", dec.Verdict, dec.Exceeded, tc.want)
			}
			if tc.want == Approved {
				if r.l.used[KindAskSpend] != 0 {
					t.Fatalf("KindAskSpend charged = %d, want 0 under NoCeiling", r.l.used[KindAskSpend])
				}
				if r.l.used[KindAskTasks] != int64(tc.tasks) {
					t.Fatalf("KindAskTasks charged = %d, want %d", r.l.used[KindAskTasks], tc.tasks)
				}
			}
		})
	}
}
