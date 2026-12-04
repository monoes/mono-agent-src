package doomsday

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// detailEngine is a viewEngine that also answers the finish and the goal of the run, as the read engine does.
type detailEngine struct {
	viewEngine
	fin     *FinishInfo
	finErr  error
	goal    *GoalInfo
	goalErr error
}

func (d *detailEngine) FinishOf(context.Context, store.Run) (*FinishInfo, error) {
	return d.fin, d.finErr
}
func (d *detailEngine) GoalOf(context.Context, int64) (*GoalInfo, error) { return d.goal, d.goalErr }

func attentionOverview(t *testing.T, e Engine) Overview {
	t.Helper()
	r := newRig()
	r.deps.Engine = func() Engine { return e }
	r.deps.JSONOutput = func() bool { return true }
	out, err := run(t, r.deps, "", "overview")
	if err != nil {
		t.Fatal(err, out)
	}
	var o Overview
	if err := json.Unmarshal([]byte(out), &o); err != nil {
		t.Fatal(err, out)
	}
	return o
}

func endedView() store.View {
	v := runningView()
	v.Run.State = store.StateQuiescent
	return v
}

// #1830: an ended run (stopped, or finished) does not need the person, so the app shows no "run active" badge and no Stop
// for it; a running run, a finish that is not done and a run that cannot be verified do.
func TestOverviewSaysWhetherTheRunNeedsThePerson(t *testing.T) {
	cases := []struct {
		name string
		eng  Engine
		want bool
	}{
		{"running", &detailEngine{viewEngine: viewEngine{view: runningView()}}, true},
		{"ended by a stop", &detailEngine{viewEngine: viewEngine{view: endedView()}}, false},
		{"finished", &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: &FinishInfo{State: finish.StateFinished}}, false},
		{"finish stopped", &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: &FinishInfo{State: store.StateStopped}}, false},
		{"verifying", &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: &FinishInfo{State: finish.StateVerifying}}, true},
		{"parked", &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: &FinishInfo{State: finish.StateParked}}, true},
		{"finish unreadable", &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: &FinishInfo{State: FinishStateUnknown}, finErr: errors.New("x")}, true},
		{"cannot be verified", &viewEngine{view: unverifiedView()}, true},
		{"run row forged", &viewEngine{err: store.ErrUnverifiable}, true},
		{"no run", &viewEngine{err: store.ErrNoRun}, false},
	}
	for _, c := range cases {
		if got := attentionOverview(t, c.eng); got.NeedsAttention != c.want {
			t.Errorf("%s: needs_attention = %v, want %v (%+v)", c.name, got.NeedsAttention, c.want, got.Finish)
		}
	}
}

// #1835: a finishing run carries its finish state, reason, the rubrics that wait and the person's next step.
func TestOverviewCarriesTheFinish(t *testing.T) {
	fin := &FinishInfo{State: finish.StateVerifying, Round: 2, RubricsWaiting: []string{"c2"}, Next: FinishNextRubrics}
	o := attentionOverview(t, &detailEngine{viewEngine: viewEngine{view: endedView()}, fin: fin})
	if !reflect.DeepEqual(o.Finish, fin) || !o.NeedsAttention {
		t.Fatalf("finish = %+v, attention %v", o.Finish, o.NeedsAttention)
	}
	// A view whose chain does not verify reads no finish and no goal.
	if o := attentionOverview(t, &detailEngine{viewEngine: viewEngine{view: unverifiedView()}, fin: fin, goal: &GoalInfo{Text: "g"}}); o.Finish != nil || o.Goal != nil {
		t.Fatalf("an unverified chain carried detail: %+v %+v", o.Finish, o.Goal)
	}
}

func TestFinishInfoNamesTheNextStep(t *testing.T) {
	ch := finish.Charter{Hash: "h", Criteria: []finish.Criterion{{ID: "c1", Hash: "x"}, {ID: "c2", Hash: "y", Rubric: true}, {ID: "c3", Hash: "z", Rubric: true}}}
	round := finish.Round{N: 1, FreezeSeq: 9, Digest: "d"}
	decided := finish.RubricDecision{Generation: 3, CharterHash: "h", Round: 1, FreezeSeq: 9, Digest: "d", CriterionID: "c3", CriterionHash: "z", Approve: true}
	for _, c := range []struct {
		f    finish.Facts
		want FinishInfo
	}{
		{finish.Facts{Generation: 3, State: finish.StateVerifying, Charter: ch, Round: round, Decisions: []finish.RubricDecision{decided}},
			FinishInfo{State: finish.StateVerifying, Round: 1, RubricsWaiting: []string{"c2"}, Next: FinishNextRubrics}},
		{finish.Facts{Generation: 3, State: finish.StateVerifying, Charter: finish.Charter{Hash: "h"}, Round: round},
			FinishInfo{State: finish.StateVerifying, Round: 1, RubricsWaiting: []string{}, Next: FinishNextRun}},
		{finish.Facts{Generation: 3, State: string(store.StateQuiescent)}, FinishInfo{State: "quiescent", RubricsWaiting: []string{}, Next: FinishNextRun}},
		{finish.Facts{Generation: 3, State: finish.StateParked, ParkReason: finish.ReasonRubricRejected, Charter: ch, Round: round},
			FinishInfo{State: finish.StateParked, Reason: "rubric-rejected", Round: 1, RubricsWaiting: []string{}, Next: FinishNextParked}},
		{finish.Facts{Generation: 3, State: finish.StateFinished, Charter: ch, Round: round}, FinishInfo{State: finish.StateFinished, Round: 1, RubricsWaiting: []string{}}},
	} {
		if got := finishInfo(c.f); !reflect.DeepEqual(*got, c.want) {
			t.Errorf("finishInfo(%s) = %+v, want %+v", c.f.State, *got, c.want)
		}
	}
}

// #1834: the overview carries the charter's goal and criteria with the judge's reported progress.
func TestOverviewCarriesTheGoalAndProgress(t *testing.T) {
	n := 12
	goal := &GoalInfo{Text: "ship it", Criteria: []GoalCriterion{{Kind: "rubric", Text: "50 applications sent"}}, Progress: []CriterionCountView{}}
	r := newRig()
	r.deps.Engine = func() Engine { return &detailEngine{viewEngine: viewEngine{view: runningView()}, goal: goal} }
	r.deps.JSONOutput = func() bool { return true }
	r.deps.ReadStrategyReader = func() StrategyReader {
		return fakeStrategyStatus{StrategyStatusView{Progress: []CriterionCountView{{ID: "c1", Text: "50 applications sent", Target: 50, Count: &n}}}}
	}
	out, err := run(t, r.deps, "", "overview")
	if err != nil {
		t.Fatal(err)
	}
	var o Overview
	if json.Unmarshal([]byte(out), &o) != nil || o.Goal == nil || o.Goal.Text != "ship it" || len(o.Goal.Progress) != 1 || *o.Goal.Progress[0].Count != 12 {
		t.Fatalf("goal = %s", out)
	}
}

type fakeStrategyStatus struct{ v StrategyStatusView }

func (f fakeStrategyStatus) ReadStatus(context.Context, int64) (StrategyStatusView, error) {
	return f.v, nil
}
func (f fakeStrategyStatus) ReadEpochs(context.Context, int64, int) (StrategyEpochsView, error) {
	return StrategyEpochsView{}, nil
}
func (f fakeStrategyStatus) ReadDirections(context.Context, int64, int) (StrategyDirectionsView, error) {
	return StrategyDirectionsView{}, nil
}
