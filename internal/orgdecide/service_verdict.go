package orgdecide

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/orgdesign"
)

const (
	maxApplyAttempts    = 4
	applyRetryBaseDelay = 15 * time.Second
)

type applySpec struct {
	approve         bool
	answer          string
	resolver        string
	applyRationale  string
	finalVerdict    string
	recordAnswer    string
	recordRationale string
	cost            *float64
	lat             *int64
	notifyOnDeny    bool
	failReason      string
}

type pendingApply struct {
	decisionID      string
	level           string
	approve         bool
	answer          string
	resolver        string
	applyRationale  string
	finalVerdict    string
	recordAnswer    string
	recordRationale string
	notifyOnDeny    bool
	failReason      string
	attempts        int
	nextRetry       time.Time
}

func applyRetryKey(profileID, org, kind, ref string) string {
	return profileID + "\x00" + org + "\x00" + kind + "\x00" + ref
}

func (s *Service) getPendingApply(key string) *pendingApply {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if s.applyRetries == nil {
		return nil
	}
	return s.applyRetries[key]
}

func (s *Service) setPendingApply(key string, p *pendingApply) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if s.applyRetries == nil {
		s.applyRetries = map[string]*pendingApply{}
	}
	s.applyRetries[key] = p
}

func (s *Service) deletePendingApply(key string) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	delete(s.applyRetries, key)
}

func (s *Service) notifyDeniedFailure(ctx context.Context, root, org string, it Item, resolver, reason string) {
	if it.Kind == KindApproval && it.Requester != "" {
		body := fmt.Sprintf("[decided by %s] %q was denied: no decision could be made (%s). Continue without it, or stop.", resolver, it.Action, reason)
		if err := s.Client.Notify(ctx, root, org, it.Requester, "denied: "+it.Action, body); err != nil {
			s.Logf("orgdecide: telling %s why %s was denied: %v", it.Requester, it.Action, err)
		}
	}
}

// applyAndRecord applies a verdict and records the decision. When apply fails,
// it still records the attempt (and its model cost) as VerdictApplyFailed so
// Usage counts the spend immediately and subsequent ticks retry applying the
// stored verdict with backoff instead of re-buying from the model.
func (s *Service) applyAndRecord(ctx context.Context, profileID, root, org, level string, it Item, record recordFunc, spec applySpec) (*Decision, error) {
	err := s.apply(ctx, root, org, it, spec.approve, spec.answer, spec.resolver, spec.applyRationale)
	if err == nil {
		if spec.notifyOnDeny {
			s.notifyDeniedFailure(ctx, root, org, it, spec.resolver, spec.failReason)
		}
		return record(spec.resolver, spec.finalVerdict, spec.recordAnswer, spec.recordRationale, spec.cost, spec.lat)
	}
	failNote := spec.recordRationale
	if failNote != "" {
		failNote += "; "
	}
	failNote += "apply failed: " + err.Error()
	d, recErr := record(spec.resolver, VerdictApplyFailed, spec.recordAnswer, failNote, spec.cost, spec.lat)
	if recErr != nil {
		return nil, recErr
	}
	s.setPendingApply(applyRetryKey(profileID, org, it.Kind, it.Ref), &pendingApply{
		decisionID:      d.ID,
		level:           level,
		approve:         spec.approve,
		answer:          spec.answer,
		resolver:        spec.resolver,
		applyRationale:  spec.applyRationale,
		finalVerdict:    spec.finalVerdict,
		recordAnswer:    spec.recordAnswer,
		recordRationale: spec.recordRationale,
		notifyOnDeny:    spec.notifyOnDeny,
		failReason:      spec.failReason,
		attempts:        1,
		nextRetry:       s.clock().Add(applyRetryBaseDelay),
	})
	return d, err
}

// handlePendingApply retries a stored verdict whose initial apply failed,
// backing off between attempts and escalating to a person after repeated
// failures (or if the in-memory retry state was lost across a restart).
func (s *Service) handlePendingApply(ctx context.Context, profileID, root, org, level string, it Item, latest *Decision) (*Decision, error) {
	key := applyRetryKey(profileID, org, it.Kind, it.Ref)
	p := s.getPendingApply(key)
	if p == nil || p.level != level {
		s.deletePendingApply(key)
		why := "escalated to human: previous apply attempt did not complete"
		uerr := s.Store.UpdateVerdict(ctx, latest.ID, VerdictEscalated, why)
		d := &Decision{
			ID: latest.ID, ProfileID: profileID, OrgName: org,
			ItemKind: it.Kind, ItemRef: it.Ref, Level: level,
			Resolver: latest.Resolver, Verdict: VerdictEscalated, Rationale: why,
		}
		return s.toPerson(ctx, profileID, org, it)(d, uerr)
	}
	now := s.clock()
	if now.Before(p.nextRetry) {
		return nil, nil
	}
	if err := s.apply(ctx, root, org, it, p.approve, p.answer, p.resolver, p.applyRationale); err == nil {
		if p.notifyOnDeny {
			s.notifyDeniedFailure(ctx, root, org, it, p.resolver, p.failReason)
		}
		s.deletePendingApply(key)
		uerr := s.Store.UpdateVerdict(ctx, p.decisionID, p.finalVerdict, p.recordRationale)
		d := &Decision{
			ID: p.decisionID, ProfileID: profileID, OrgName: org,
			ItemKind: it.Kind, ItemRef: it.Ref, Level: level,
			Resolver: p.resolver, Verdict: p.finalVerdict,
			AnswerText: p.recordAnswer, Rationale: p.recordRationale,
		}
		return d, uerr
	} else {
		p.attempts++
		if p.attempts >= maxApplyAttempts {
			s.deletePendingApply(key)
			why := fmt.Sprintf("%s; escalated to human after %d apply failures: %v", p.recordRationale, p.attempts, err)
			uerr := s.Store.UpdateVerdict(ctx, p.decisionID, VerdictEscalated, why)
			d := &Decision{
				ID: p.decisionID, ProfileID: profileID, OrgName: org,
				ItemKind: it.Kind, ItemRef: it.Ref, Level: level,
				Resolver: p.resolver, Verdict: VerdictEscalated, Rationale: why,
			}
			return s.toPerson(ctx, profileID, org, it)(d, uerr)
		}
		delay := applyRetryBaseDelay << (p.attempts - 1)
		p.nextRetry = now.Add(delay)
		return nil, err
	}
}

type recordFunc func(resolver, verdict, answer, rationale string, cost *float64, latency *int64) (*Decision, error)

// fail applies the decider-failure rule: mid hands the item to a person;
// full denies it (telling the requester why) unless on_decider_failure is
// human (C-52). An item left to a person waits on them (it isn't retried
// at this level), so a HIL one shows in the org's bubble (toPerson).
func (s *Service) fail(ctx context.Context, root, org, level string, a *Autonomy, it Item, record recordFunc, resolver, reason string, cost *float64, lat *int64) (*Decision, error) {
	if level == orgdesign.LevelFull && a.OnDeciderFailure == "deny" {
		text := ""
		if it.Kind == KindQuestion {
			text = fmt.Sprintf("No decision could be made (%s). Continue without this, or stop.", reason)
		}
		return s.applyAndRecord(ctx, a.ProfileID, root, org, level, it, record, applySpec{
			approve: false, answer: text, resolver: resolver, applyRationale: "decider failed: " + reason,
			finalVerdict: VerdictFailed, recordRationale: reason, cost: cost, lat: lat,
			notifyOnDeny: true, failReason: reason,
		})
	}
	return s.toPerson(ctx, a.ProfileID, org, it)(record(resolver, VerdictFailed, "", reason, cost, lat))
}

// apply resolves an item in monomind. Resolution text starts with
// "[decided by <resolver>]" so the requesting role sees who decided even
// without M5; with M5 the resolver is also passed as --by.
func (s *Service) apply(ctx context.Context, root, org string, it Item, approve bool, answer, resolver, rationale string) error {
	return ApplyVerdict(ctx, s.Client, s.DB, root, org, it, approve, answer, resolver, rationale)
}

// noRequestID is why it must not be approved, nil when it may be: an approval
// without a request id would release every pending call of its role and
// action, one queued since the decider looked included. Denying it passes.
func noRequestID(org string, it Item) error {
	if it.Kind != KindApproval || it.RequestID != "" {
		return nil
	}
	return &monomind.NoRequestIDError{Org: org, Role: it.Requester, Action: it.Action}
}

// ApplyVerdict resolves one item for resolver: org items in monomind, HIL
// items in mono-agent's own queue. It never approves an approval without a
// request id (monomind.NoRequestIDError).
func ApplyVerdict(ctx context.Context, c Client, db *sql.DB, root, org string, it Item, approve bool, answer, resolver, rationale string) error {
	opts := monomind.ResolveOptions{By: resolver, RequestID: it.RequestID}
	prefix := "[decided by " + resolver + "] "
	switch it.Kind {
	case KindApproval:
		if err := noRequestID(org, it); approve && err != nil {
			return err
		}
		return c.Approve(ctx, root, org, it.Requester, it.Action, approve, opts)
	case KindGate:
		return c.Gate(ctx, root, org, it.Ref, approve, prefix+rationale, opts)
	case KindQuestion:
		text := answer
		if text == "" {
			text = rationale
		}
		return c.Answer(ctx, root, org, it.Ref, prefix+text, opts)
	case KindHIL:
		if db == nil {
			return fmt.Errorf("orgdecide: no database to resolve HIL item %s", it.Ref)
		}
		return resolveHIL(ctx, db, it.Ref, approve)
	}
	return fmt.Errorf("orgdecide: cannot resolve %s items", it.Kind)
}
