package replay

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Caller is the helper connection (desktopctl.Client).
type Caller interface {
	Call(ctx context.Context, req desktopctl.Request) (desktopctl.Response, error)
}

// StepResult is what happened to one step.
type StepResult struct {
	Step     int    `json:"step"`
	App      string `json:"app"`
	Action   string `json:"action"`
	Delivery string `json:"delivery,omitempty"`
	Approved bool   `json:"approved,omitempty"`
}

// Report of a run. Stopped says why it did not finish.
type Report struct {
	Done    bool         `json:"done"`
	Steps   []StepResult `json:"steps"`
	Stopped string       `json:"stopped,omitempty"`
}

// Run performs the script's steps in order and stops at the first that is
// refused, unclear, unconfirmed or ambiguous. Nothing is retried.
func Run(ctx context.Context, helper Caller, s *Script, inputs map[string]string) *Report {
	rep := &Report{Steps: []StepResult{}}
	for _, name := range s.Inputs {
		if _, ok := inputs[name]; !ok {
			rep.Stopped = "nothing was done: missing input " + name
			return rep
		}
	}
	for i, st := range s.Steps {
		res, err := helper.Call(ctx, desktopctl.Request{Op: desktopctl.OpAct, Act: actArgs(st, inputs)})
		out := StepResult{Step: i + 1, App: st.App, Action: st.Action}
		why := ""
		switch {
		case err != nil:
			why = err.Error()
		case res.Result == nil:
			why = "the helper gave no result"
		default:
			r := res.Result
			out.Delivery, out.Approved = r.Delivery.State, r.Approved
			if d := r.Delivery.State; d != "delivered_verified" && d != "delivered_unverified" {
				why = "delivery is not certain (" + d + "); look before doing anything again"
			} else if r.Verified != nil && !*r.Verified {
				why = "the expected result is not there"
			}
		}
		rep.Steps = append(rep.Steps, out)
		if why != "" {
			rep.Stopped = fmt.Sprintf("step %d: %s", i+1, why)
			return rep
		}
	}
	rep.Done = true
	return rep
}

func actArgs(st Step, inputs map[string]string) desktopctl.ActArgs {
	fill := func(v string) string {
		for name, value := range inputs {
			v = strings.ReplaceAll(v, "{{"+name+"}}", value)
		}
		return v
	}
	a := desktopctl.ActArgs{Action: st.Action, App: st.App, Text: st.Text, Secret: st.Secret, Key: st.Key,
		Direction: st.Direction, Amount: st.Amount, Expect: fill(st.Expect), ExpectGone: fill(st.ExpectGone)}
	if st.BundleID != "" && st.Action != desktopctl.ActOpen {
		a.App = st.BundleID
	}
	if st.Input != "" {
		a.Text = inputs[st.Input]
	}
	// Always a match, even an empty one: it is what makes the helper ask.
	m := desktopctl.Match{}
	if st.Target != nil {
		m = *st.Target
	}
	m.Confirm = st.Level >= desktopctl.LevelConseq
	a.Match = &m
	return a
}
