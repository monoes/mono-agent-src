package doomsday

import (
	"context"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// goalTextCap and criterionTextCap bound the charter text the overview carries.
const (
	goalTextCap      = 400
	criterionTextCap = strategyTitleCap
)

// runDetailReader is a read engine that can say, beside the verified view, where the run's finish stands and what its
// charter's goal is. Both are reads: nothing is written.
type runDetailReader interface {
	FinishOf(ctx context.Context, run store.Run) (*FinishInfo, error)
	GoalOf(ctx context.Context, gen int64) (*GoalInfo, error)
}

var _ runDetailReader = (*StoreEngine)(nil)

// finishLedgerReader is a store that can read a generation's finish facts (store.SQLStore).
type finishLedgerReader interface {
	FinishLedger(profile string, gen int64) *store.FinishLedger
}

var _ finishLedgerReader = (*store.SQLStore)(nil)

// FinishOf reads the finish of run: nil for a run that is not finishing. A finishing run whose facts cannot be read is
// state unknown with the error, so the caller still knows it needs the person.
func (e *StoreEngine) FinishOf(ctx context.Context, run store.Run) (*FinishInfo, error) {
	if run.State != store.StateQuiescent || run.Cause != store.FinishCause {
		return nil, nil
	}
	unknown := &FinishInfo{State: FinishStateUnknown, RubricsWaiting: []string{}, Next: FinishNextUnknown}
	r, ok := e.Store.(finishLedgerReader)
	if !ok {
		return unknown, nil
	}
	f, err := r.FinishLedger(e.Profile, run.Generation).Facts(ctx)
	if err != nil {
		return unknown, err
	}
	fi := finishInfo(f)
	if fi.Next != "" && e.HostChecked != nil {
		fi.ByHost = hostCarries(f) && e.HostChecked(ctx, run.Generation)
	}
	return fi, nil
}

// finishInfo maps the finish facts to the overview's block, with the person's next step.
func finishInfo(f finish.Facts) *FinishInfo {
	fi := &FinishInfo{State: f.State, Reason: string(f.ParkReason), Round: f.Round.N, RubricsWaiting: append([]string{}, f.WaitingRubrics()...)}
	switch {
	case finishDone(f.State):
	case f.State == finish.StateParked:
		fi.Next = FinishNextParked
	case len(fi.RubricsWaiting) > 0:
		fi.Next = FinishNextRubrics
	default:
		fi.Next = FinishNextRun
	}
	return fi
}

// GoalOf reads the charter of generation gen: its goal and criteria, cut. Progress is filled by the caller.
func (e *StoreEngine) GoalOf(ctx context.Context, gen int64) (*GoalInfo, error) {
	c, err := e.Store.LoadCharter(ctx, e.Profile, gen)
	if err != nil {
		return nil, err
	}
	g := &GoalInfo{Text: RedactText(c.Goal, goalTextCap), Criteria: []GoalCriterion{}, Progress: []CriterionCountView{}}
	for _, k := range c.Criteria {
		g.Criteria = append(g.Criteria, GoalCriterion{Kind: RedactText(k.Kind, 16), Text: RedactText(k.Spec, criterionTextCap)})
	}
	return g, nil
}

// finishDone says whether a finish state is an end: finished, or stopped by the operator.
func finishDone(state string) bool {
	return state == finish.StateFinished || state == store.StateStopped
}

// needsAttention says whether the overview's run still asks something of the person (see Overview.NeedsAttention).
func needsAttention(o Overview) bool {
	if !o.Available {
		return false
	}
	if o.Run != nil && o.Run.Active {
		return true
	}
	if o.Finish != nil && !finishDone(o.Finish.State) {
		return true
	}
	return o.Integrity != nil && (o.Integrity.ChainVerified == VerifiedNo || o.Integrity.ChainVerified == VerifiedUnknown)
}
