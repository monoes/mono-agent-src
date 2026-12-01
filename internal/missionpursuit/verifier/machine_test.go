package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func (r *rig) machine() *Checker {
	r.t.Helper()
	k, err := NewMachine(MachineConfig{ScratchBase: r.base, Confiner: r.conf, NetDenyAvailable: func() bool { return r.netOK }})
	if err != nil {
		r.t.Fatal(err)
	}
	return k
}

func TestRunMachineRunsCommandsConfinedWithoutAReviewer(t *testing.T) {
	r := newRig(t, true)
	needsRealSandbox(t)
	k := r.machine()
	res, err := k.RunMachine(context.Background(), r.root, []Criterion{
		{ID: "c1", Kind: "command", Spec: "cat a.txt"},
		{ID: "c2", Kind: "command", Spec: "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeFailed || len(res.Criteria) != 2 || res.Criteria[0].Result != ResPass || res.Criteria[0].Stdout != "alpha" || res.Criteria[1].Result != ResFail {
		t.Fatalf("result %+v", res)
	}
	if r.conf.Tests != 1 || r.conf.Placed != 2 || r.rev.calls != 0 || len(r.meter.reserved) != 0 {
		t.Fatalf("self tests %d, placed %d, reviewer calls %d, reserved %v: want one self test, both placed, no reviewer", r.conf.Tests, r.conf.Placed, r.rev.calls, r.meter.reserved)
	}
	if res.Containment != ContainmentConfinedPrefix+"fake + process-group" || !res.CostKnown || res.CostMicro != 0 {
		t.Fatalf("containment %q cost %d/%v", res.Containment, res.CostMicro, res.CostKnown)
	}
	// the live folder is untouched: the command ran on a copy
	if b, _ := os.ReadFile(filepath.Join(r.root, "a.txt")); string(b) != "alpha" {
		t.Fatalf("live folder changed: %q", b)
	}
}

func TestRunMachineRefusesWithoutAConfinementThatHolds(t *testing.T) {
	r := newRig(t, true)
	r.conf.TestErr = errors.New("canary C1 was readable")
	res, err := r.machine().RunMachine(context.Background(), r.root, []Criterion{{ID: "c1", Kind: "command", Spec: "true"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCannotCheck || res.Reason != ReasonNoConfinement || r.conf.Placed != 0 {
		t.Fatalf("result %+v placed %d", res, r.conf.Placed)
	}
	k, err := NewMachine(MachineConfig{ScratchBase: r.base, NetDenyAvailable: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := k.RunMachine(context.Background(), r.root, []Criterion{{ID: "c1", Kind: "command", Spec: "true"}}); res.Reason != ReasonNoConfinement {
		t.Fatalf("no confiner: %+v", res)
	}
}

func TestRunMachineAndRunDoNotMix(t *testing.T) {
	r := newRig(t, true)
	if _, err := r.machine().Run(context.Background(), r.req(crit("c1", "command", "true", "exit:0"))); err == nil {
		t.Fatal("a machine-only checker ran a goal check with a reviewer")
	}
	if _, err := r.checker().RunMachine(context.Background(), r.root, []Criterion{{ID: "c1", Kind: "command", Spec: "true"}}); err == nil {
		t.Fatal("a reviewing checker ran machine criteria alone")
	}
	for _, bad := range [][]Criterion{nil, {{ID: "c1", Kind: "rubric", Spec: "x"}}, {{ID: "C 1", Kind: "command", Spec: "true"}}, {{ID: "c1", Kind: "command", Spec: "true"}, {ID: "c1", Kind: "command", Spec: "true"}}} {
		if res, err := r.machine().RunMachine(context.Background(), r.root, bad); err != nil || res.Reason != ReasonBadRequest || r.conf.Placed != 0 {
			t.Fatalf("%v: %+v %v", bad, res, err)
		}
	}
	if res, _ := r.machine().RunMachine(context.Background(), "relative/dir", []Criterion{{ID: "c1", Kind: "command", Spec: "true"}}); res.Reason != ReasonBadRequest {
		t.Fatalf("relative root: %+v", res)
	}
}
