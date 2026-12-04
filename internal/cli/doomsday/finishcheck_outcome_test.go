package doomsday

import (
	"context"
	"testing"
)

// A check row is counted by its outcome word, not by how its detail ends (#1861): a failed check whose detail ends in
// " pass" is not a passed check, so the host does not drive a finish the operator began.
func TestAFailedCheckWhoseDetailEndsInPassIsNotAPass(t *testing.T) {
	r, _ := checkRig(t, finishCharterJSON)
	ctx := context.Background()
	if res, err := r.fe.FinishBegin(ctx); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.w.Chained().AppendAudit(ctx, "p1", 1, KindFinishChecked, "round=1 fail: c0: fail (the output was pass"); err != nil {
		t.Fatal(err)
	}
	if line, err := r.fe.advanceStoppedFinish(ctx); err != nil || line != "" {
		t.Fatalf("the host drove a finish the operator began: %q %v", line, err)
	}
	if f, err := r.w.Chained().FinishLedger("p1", 1).Facts(ctx); err != nil || f.Round.N != 0 {
		t.Fatalf("the finish was frozen: %+v %v", f, err)
	}
	if n, err := failedFinishChecks(ctx, r.w.DB, "p1", 1); err != nil || n != 1 {
		t.Fatalf("failed checks %d %v, want 1", n, err)
	}
}
