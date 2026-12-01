package ops

import (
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
