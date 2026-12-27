package coderhost

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

type bossActorKey struct{}

// BossApprovePlan is the boss's approval of a child session's draft plan (plan.approve) inside the charter's per-ask
// limits. sc must be the LeadScope of the plan's parent session, from its verified token; OperatorScope is not
// accepted. The plan is approved only as read (rev and digest): a plan that changed since is refused, and a plan
// over a limit returns ErrParked and stays a draft for the person. The approval is spent before the effect (the safe
// direction), as for the other typed operations.
func (s *Store) BossApprovePlan(ctx context.Context, sc CallerScope, profileID string, session, rev int64, digest string) (tasks.Session, error) {
	r := s.doomsdayFor(ctx, profileID)
	if r == nil {
		return tasks.Session{}, ErrDoomsdayOff
	}
	sid, err := s.LeadMission(sc, profileID)
	if err != nil {
		return tasks.Session{}, err
	}
	conv := sc.ConversationID()
	actor := leadActor(conv, sid, conv)
	req, err := r.request(ctx, profileID, ops.OpPlanApprove, sid)
	if err != nil {
		return tasks.Session{}, err
	}
	req.Plan = &ops.PlanArgs{Session: session, Rev: rev, Digest: digest}
	d, err := r.Enforcer.Decide(context.WithValue(ctx, bossActorKey{}, actor), req)
	if err != nil {
		return tasks.Session{}, err
	}
	if d.Verdict != ops.Approved {
		// Parked for the person: the plan waits in the person's inbox, where `task session person approve` answers it.
		if err := s.RaisePersonItem(ctx, profileID, conv, session); err != nil {
			return tasks.Session{}, fmt.Errorf("%w (%v), and the person's item could not be raised: %v", ErrParked, d.Exceeded, err)
		}
		return tasks.Session{}, fmt.Errorf("%w (%v)", ErrParked, d.Exceeded)
	}
	se, err := tasks.NewStore(s.db).ApprovePlanAsBoss(ctx, profileID, session, actor, tasks.PlanGuard{Rev: rev, Digest: digest})
	if err != nil {
		return tasks.Session{}, err
	}
	if se.State == tasks.SessionRunning && se.ConversationID != "" {
		_, _, _ = s.QueueMissionContinue(profileID, se.ConversationID, se.ID, se.Rev)
	}
	return se, nil
}

// BossPending is what waits for the boss of an open-ended run (#1814): the draft plans of its own child sessions, with
// the revision and digest session_boss_approve_plan takes, and the open budget requests of the sessions below it, with
// the id session_boss_grant_budget takes. ForPerson marks one over the charter's per-ask limits: it waits for the person
// and the boss cannot approve it.
type BossPending struct {
	Plans  []BossPendingPlan   `json:"plans"`
	Budget []BossPendingBudget `json:"budgetRequests"`
}

// BossPendingPlan is one draft plan as the boss reads it.
type BossPendingPlan struct {
	Session   int64            `json:"session"`
	Title     string           `json:"title"`
	Kind      string           `json:"kind"`
	Goal      string           `json:"goal"`
	BudgetUSD float64          `json:"budgetUsd"`
	Rev       int64            `json:"rev"`
	Digest    string           `json:"digest"`
	Tasks     []tasks.PlanTask `json:"tasks"`
	ForPerson bool             `json:"forPerson"`
}

// BossPendingBudget is one open budget request below the boss.
type BossPendingBudget struct {
	RequestID int64   `json:"requestId"`
	Session   int64   `json:"session"`
	Target    string  `json:"target"`
	AmountUSD float64 `json:"amountUsd"`
	BudgetUSD float64 `json:"budgetUsd"`
	SpentUSD  float64 `json:"spentUsd"`
	Reason    string  `json:"reason,omitempty"`
	CreatedAt string  `json:"createdAt"`
	ForPerson bool    `json:"forPerson"`
}

// BossPendingFor reads what waits for the boss. sc must be the LeadScope of the boss, from its verified token, and the
// mode must be running for the profile, as for the boss's other operations. It reads and changes nothing else.
func (s *Store) BossPendingFor(ctx context.Context, sc CallerScope, profileID string) (BossPending, error) {
	if s.doomsdayFor(ctx, profileID) == nil {
		return BossPending{}, ErrDoomsdayOff
	}
	sid, err := s.LeadMission(sc, profileID)
	if err != nil {
		return BossPending{}, err
	}
	conv := sc.ConversationID()
	plans, err := tasks.NewStore(s.db).PendingPlansForBoss(ctx, profileID, leadActor(conv, sid, conv))
	if err != nil {
		return BossPending{}, err
	}
	out := BossPending{Plans: []BossPendingPlan{}, Budget: []BossPendingBudget{}}
	for _, p := range plans {
		ts := p.View.Tasks
		if ts == nil {
			ts = []tasks.PlanTask{}
		}
		out.Plans = append(out.Plans, BossPendingPlan{Session: p.Session.ID, Title: p.Session.Title, Kind: p.Session.Kind, Goal: p.Session.Goal,
			BudgetUSD: p.Session.BudgetUSD, Rev: p.View.Rev, Digest: p.View.Digest, Tasks: ts, ForPerson: s.forThePerson(profileID, "plan", p.Session.ID)})
	}
	ids, err := s.int64s(bossCTE+`SELECT id FROM coder_budget_requests WHERE profile_id = ? AND status = 'open' AND session_id IN tree ORDER BY id LIMIT ?`,
		profileID, sid, profileID, profileID, tasks.MaxBossPendingPlans)
	if err != nil {
		return BossPending{}, err
	}
	for _, id := range ids {
		b, err := s.GetBudgetRequest(profileID, id)
		if err != nil {
			return BossPending{}, err
		}
		if !b.Open {
			continue // stale: the person's inbox does not show it either, and a grant would be refused
		}
		out.Budget = append(out.Budget, BossPendingBudget{RequestID: b.ID, Session: b.SessionID, Target: b.Target, AmountUSD: b.AmountUSD,
			BudgetUSD: b.BudgetUSD, SpentUSD: b.SpentUSD, Reason: b.Reason, CreatedAt: b.CreatedAt, ForPerson: s.forThePerson(profileID, "budget", b.ID)})
	}
	return out, nil
}
