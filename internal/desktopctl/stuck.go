package desktopctl

// Stuck detector: same action and resulting state 3 times, or the same error
// twice; a cycle of period 2-4 for 3 laps; 4 mutations with nothing new.

// Step is one attempt, as hashes.
type Step struct {
	Action, State, Error string
	Mutation             bool
}

// Detector keeps the recent steps of one session.
type Detector struct {
	steps []Step
	seen  map[string]bool
	stale int
}

const stuckWindow = 16

// Observe adds s and returns why the session is stuck, or "".
func (d *Detector) Observe(s Step) string {
	if d.seen == nil {
		d.seen = map[string]bool{}
	}
	d.steps = append(d.steps, s)
	if len(d.steps) > stuckWindow {
		d.steps = d.steps[len(d.steps)-stuckWindow:]
	}
	if s.Mutation {
		if s.State != "" && !d.seen[s.State] {
			d.stale = 0
		} else {
			d.stale++
		}
	}
	if s.State != "" {
		d.seen[s.State] = true
	}
	same, errs := 0, 0
	for _, p := range d.steps {
		if s.Error == "" && p.Error == "" && p.Action == s.Action && p.State == s.State {
			same++
		}
		if s.Error != "" && p.Error == s.Error && p.Action == s.Action {
			errs++
		}
	}
	switch {
	case same >= 3:
		return "the same action gave the same result 3 times"
	case errs >= 2:
		return "the same action failed the same way twice"
	case d.cycle():
		return "the last actions repeat in a loop"
	case d.stale >= 4:
		return "4 changes in a row produced nothing new"
	}
	return ""
}

func (d *Detector) cycle() bool {
	n := len(d.steps)
	for period := 2; period <= 4; period++ {
		if n < period*3 {
			continue
		}
		tail := d.steps[n-period*3:]
		loop, differs := true, false
		for i := period; i < len(tail); i++ {
			if tail[i] != tail[i-period] {
				loop = false
				break
			}
		}
		for i := 1; i < period; i++ {
			differs = differs || tail[i] != tail[0]
		}
		if loop && differs {
			return true
		}
	}
	return false
}

// Reset forgets the history, after the agent changed approach.
func (d *Detector) Reset() { *d = Detector{} }

// NextRung is the advice that goes with a stuck refusal.
const NextRung = "Stop repeating it and move one rung: an API or workflow node, then the browser tools, then desktop text, then a desktop screenshot, then ask the user."
