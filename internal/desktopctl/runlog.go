package desktopctl

import (
	"strings"
	"sync"
)

// find is the one element of snap that m describes. Anything else, an
// incomplete observation included, is refused: a replay never guesses.
func find(snap *Snapshot, m Match) (Target, error) {
	if !snap.Complete {
		return Target{}, Errorf(CodeStale, "the window could not be read completely, so the target cannot be told apart")
	}
	var found []Target
	walk(snap.Tree, nil, func(t Target) {
		n := t.Node
		if n.Ref != "" && n.Role == m.Role && n.Name == m.Name && n.Description == m.Description && strings.Join(t.Path, "/") == m.Path {
			found = append(found, t)
		}
	})
	if len(found) != 1 {
		return Target{}, Errorf(CodeStale, "%d elements match %s %s; exactly one is needed", len(found), m.Role, quote(m.Name))
	}
	return found[0], nil
}

// performed reports a dispatched action to OnAct.
func (b *Broker) performed(c Caller, args ActArgs, p plan, res *ActResult) {
	if b.OnAct == nil {
		return
	}
	done := Performed{App: p.app.Name, BundleID: p.app.BundleID, Action: args.Action, Path: strings.Join(p.target.Path, "/"),
		Text: args.Text, Key: args.Key, Direction: args.Direction, Amount: args.Amount, Secret: args.Secret,
		ByPoint: args.atPoint(),
		Level:   p.level, Delivery: res.Delivery, Expect: args.Expect, ExpectGone: args.ExpectGone, Verified: res.Verified}
	if n := p.target.Node; n != nil {
		done.Role, done.Name, done.Description, done.Unique = n.Role, n.Name, n.Description, p.unique
	}
	b.OnAct(c, done)
}

const maxRunLog = 200

// RunLog keeps each session's performed actions in memory, for saving as a
// replay. The helper writes none of it to disk.
type RunLog struct {
	mu   sync.Mutex
	runs map[string][]Performed
}

// Add is a Broker.OnAct.
func (l *RunLog) Add(c Caller, p Performed) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.runs == nil {
		l.runs = map[string][]Performed{}
	}
	run := append(l.runs[c.Session], p)
	if len(run) > maxRunLog {
		run = run[len(run)-maxRunLog:]
	}
	l.runs[c.Session] = run
}

// Of is a Broker.History: the caller's session only.
func (l *RunLog) Of(c Caller) []Performed {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Performed(nil), l.runs[c.Session]...)
}
