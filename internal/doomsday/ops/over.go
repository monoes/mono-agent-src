package ops

import (
	"context"
	"slices"

	"github.com/monoes/mono-agent/internal/tasks"
)

// LimitNotEnabled: the charter does not enable the operation at all, so only the person answers its subject.
const LimitNotEnabled = "not_enabled"

// askOver appends to over every per-ask limit l that the actual values of sub exceed.
func askOver(l AskLimits, sub Subject, over []string, noCeiling bool) []string {
	rank := slices.Index(tasks.AccessLevels, sub.Access)
	switch {
	case sub.NeverLiftable || sub.Access == "full" || rank < 0:
		over = append(over, LimitNeverLiftable)
	case rank > slices.Index(tasks.AccessLevels, l.Access):
		over = append(over, LimitAskAccess)
	}
	if !noCeiling && sub.SpendMicro > l.SpendMicro {
		over = append(over, LimitAskSpend)
	}
	if sub.Tasks > l.Tasks {
		over = append(over, LimitAskTasks)
	}
	if sub.Depth > l.Depth {
		over = append(over, LimitAskDepth)
	}
	return over
}

// classOver is LimitClass for an answer class the charter did not lift: nobody answers it, it stays parked.
func classOver(c *AskAnswer, sub Subject) []string {
	if !slices.Contains(c.Classes, sub.Class) {
		return []string{LimitClass}
	}
	return nil
}

// grantOver lists the per-grant limits a grant of amount to target exceeds.
func grantOver(c *SpendGrant, target string, amount int64) []string {
	var over []string
	if !slices.Contains(c.Targets, target) {
		over = append(over, LimitGrantTarget)
	}
	if amount > c.MaxPerGrantMicro {
		over = append(over, LimitGrantMax)
	}
	return over
}

// ForThePerson lists why the open plan, ask or budget request id (op is OpPlanApprove, OpAskAnswer or OpSpendGrant) is
// the person's under the live charter and not the boss's: the per-ask tests Decide applies before it charges anything. A
// budget request is the boss's while the smallest grant it may make fits (it may grant part of what was asked). The
// run's cumulative ceilings are not read: only a charge tells them. A subject that is not open to the operation (an ask
// that is not critical, a plan that is no draft) is nil: the operation does not reserve it. Nil: the boss may decide it.
// ctx carries what Facts needs (the verified lead of a plan's parent).
func (e *Enforcer) ForThePerson(ctx context.Context, profile, op string, id int64) ([]string, error) {
	act, ok, err := e.Charters.Active(ctx, profile)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoCharter
	}
	c := act.Constraints
	if c.Validate(e.Bounds) != nil {
		return []string{LimitNotEnabled}, nil
	}
	switch op {
	case OpPlanApprove:
		if c.PlanApprove == nil {
			return []string{LimitNotEnabled}, nil
		}
		sub, err := e.Facts.Plan(ctx, profile, id)
		if err != nil || !sub.Open {
			return nil, err
		}
		return askOver(c.PlanApprove.AskLimits, sub, nil, c.NoCeiling), nil
	case OpAskAnswer:
		if c.AskAnswer == nil {
			return []string{LimitNotEnabled}, nil
		}
		sub, err := e.Facts.Ask(ctx, profile, id)
		if err != nil || !sub.Open {
			return nil, err
		}
		return askOver(c.AskAnswer.AskLimits, sub, classOver(c.AskAnswer, sub), c.NoCeiling), nil
	case OpSpendGrant:
		if c.SpendGrant == nil {
			return []string{LimitNotEnabled}, nil
		}
		f, err := e.Facts.Grant(ctx, profile, id)
		if err != nil || !f.Open {
			return nil, err
		}
		return grantOver(c.SpendGrant, f.Target, e.Bounds.MinMicro), nil
	}
	return nil, ErrNotAllowlisted
}
