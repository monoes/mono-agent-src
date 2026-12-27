package orgdecide

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/orgdesign"
)

type failingApplyOrg struct {
	*fakeOrg
	gateErr   error
	gateCalls int
}

func (f *failingApplyOrg) Gate(ctx context.Context, root, org, id string, approve bool, text string, opts monomind.ResolveOptions) error {
	f.gateCalls++
	if f.gateErr != nil {
		return f.gateErr
	}
	return f.fakeOrg.Gate(ctx, root, org, id, approve, text, opts)
}

type pricedDecider struct {
	verdict Verdict
	cost    float64
	err     error
	calls   int
}

func (d *pricedDecider) Decide(_ context.Context, _ Prompt) (Outcome, error) {
	d.calls++
	out := Outcome{Resolver: "model:test", CostUSD: d.cost, Latency: 5 * time.Millisecond}
	if d.err != nil {
		return out, d.err
	}
	out.Verdict = d.verdict
	return out, nil
}

func newFailingTestService(t *testing.T, org Client, dec DeciderImpl) *Service {
	t.Helper()
	db := newDB(t)
	s := NewService(db, func(context.Context) ([]ProfileRoot, error) {
		return []ProfileRoot{{ProfileID: "p", Root: t.TempDir()}}, nil
	})
	s.Client = org
	s.NewDecider = func(*Autonomy) DeciderImpl { return dec }
	return s
}

func TestProcessOrg_ApplyFailureCountsBudgetRetriesAndEscalates(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	org := &failingApplyOrg{
		fakeOrg: &fakeOrg{
			gates: []map[string]interface{}{
				{"id": "g1", "roleId": "lead", "name": "deploy", "status": "pending", "createdAt": 1},
			},
		},
		gateErr: errors.New("monomind daemon returned 403"),
	}
	dec := &pricedDecider{
		verdict: Verdict{Verdict: "approve", Rationale: "looks safe"},
		cost:    0.50,
	}
	s := newFailingTestService(t, org, dec)
	s.now = func() time.Time { return now }

	a := Defaults("p", "growth")
	a.Level = orgdesign.LevelFull
	a.Limits = Limits{MaxDecisionsPerRun: 10, MaxDeciderUSDPerRun: 2.0}
	if err := s.Store.Put(ctx, a, "cli"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()

	// Tick 1 (t=0): model is called once, apply fails -> VerdictApplyFailed recorded with cost.
	ds, err := s.ProcessOrg(ctx, "p", root, "growth")
	if err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	if dec.calls != 1 {
		t.Fatalf("tick 1: decider calls = %d, want 1", dec.calls)
	}
	if len(ds) != 1 || ds[0].Verdict != VerdictApplyFailed {
		t.Fatalf("tick 1: decisions = %+v, want 1 apply_failed", ds)
	}
	usage, err := s.Store.Usage(ctx, "p", "growth", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if usage.DeciderDecisions != 1 || usage.DeciderUSD != 0.50 {
		t.Fatalf("tick 1: usage = %+v, want 1 decision / $0.50", usage)
	}

	// Tick 2 (t=+5s, inside 15s backoff): neither model nor apply is called.
	now = now.Add(5 * time.Second)
	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	if dec.calls != 1 || org.gateCalls != 1 {
		t.Fatalf("tick 2 (backoff): dec.calls=%d gateCalls=%d, want 1/1", dec.calls, org.gateCalls)
	}

	// Tick 3 (t=+20s, past 15s backoff): retries apply (attempt 2), does NOT call model.
	now = now.Add(15 * time.Second)
	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatalf("tick 3: %v", err)
	}
	if dec.calls != 1 || org.gateCalls != 2 {
		t.Fatalf("tick 3: dec.calls=%d gateCalls=%d, want 1/2", dec.calls, org.gateCalls)
	}

	// Tick 4 (t=+55s, past 30s backoff): retries apply (attempt 3), does NOT call model.
	now = now.Add(35 * time.Second)
	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatalf("tick 4: %v", err)
	}
	if dec.calls != 1 || org.gateCalls != 3 {
		t.Fatalf("tick 4: dec.calls=%d gateCalls=%d, want 1/3", dec.calls, org.gateCalls)
	}

	// Tick 5 (t=+120s, past 60s backoff): attempt 4 fails -> escalated to human.
	now = now.Add(65 * time.Second)
	ds, err = s.ProcessOrg(ctx, "p", root, "growth")
	if err != nil {
		t.Fatalf("tick 5: %v", err)
	}
	if dec.calls != 1 || org.gateCalls != 4 {
		t.Fatalf("tick 5: dec.calls=%d gateCalls=%d, want 1/4", dec.calls, org.gateCalls)
	}
	if len(ds) != 1 || ds[0].Verdict != VerdictEscalated {
		t.Fatalf("tick 5: decisions = %+v, want 1 escalated", ds)
	}

	// Tick 6: already escalated at this level -> untouched, model still called once, usage still 1/$0.50.
	now = now.Add(5 * time.Minute)
	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatalf("tick 6: %v", err)
	}
	if dec.calls != 1 || org.gateCalls != 4 {
		t.Fatalf("tick 6: dec.calls=%d gateCalls=%d, want 1/4", dec.calls, org.gateCalls)
	}
	usage, err = s.Store.Usage(ctx, "p", "growth", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if usage.DeciderDecisions != 1 || usage.DeciderUSD != 0.50 {
		t.Fatalf("final usage = %+v, want 1 decision / $0.50", usage)
	}
}

func TestProcessOrg_ApplyFailureSucceedsOnRetryWithoutRebuying(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	org := &failingApplyOrg{
		fakeOrg: &fakeOrg{
			gates: []map[string]interface{}{
				{"id": "g1", "roleId": "lead", "name": "deploy", "status": "pending", "createdAt": 1},
			},
		},
		gateErr: errors.New("temporary 503"),
	}
	dec := &pricedDecider{
		verdict: Verdict{Verdict: "approve", Rationale: "safe"},
		cost:    0.40,
	}
	s := newFailingTestService(t, org, dec)
	s.now = func() time.Time { return now }

	a := Defaults("p", "growth")
	a.Level = orgdesign.LevelFull
	if err := s.Store.Put(ctx, a, "cli"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()

	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatal(err)
	}
	if dec.calls != 1 {
		t.Fatalf("tick 1: dec.calls=%d, want 1", dec.calls)
	}

	// Clear the transient error and advance past backoff.
	org.gateErr = nil
	now = now.Add(20 * time.Second)
	ds, err := s.ProcessOrg(ctx, "p", root, "growth")
	if err != nil {
		t.Fatal(err)
	}
	if dec.calls != 1 {
		t.Fatalf("tick 2: decider was re-called (%d times), want 1", dec.calls)
	}
	if len(ds) != 1 || ds[0].Verdict != VerdictApproved {
		t.Fatalf("tick 2: decisions = %+v, want approved", ds)
	}
	if len(org.resolved) != 1 {
		t.Fatalf("expected gate to be resolved on retry, got %+v", org.resolved)
	}
	latest, err := s.Store.LatestFor(ctx, "p", "growth", KindGate, "g1")
	if err != nil || latest == nil || latest.Verdict != VerdictApproved {
		t.Fatalf("stored latest = %+v (%v), want approved", latest, err)
	}
	usage, err := s.Store.Usage(ctx, "p", "growth", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if usage.DeciderDecisions != 1 || usage.DeciderUSD != 0.40 {
		t.Fatalf("usage = %+v, want 1/$0.40", usage)
	}
}

func TestProcessOrg_FailPolicyApplyFailureCountsBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	org := &failingApplyOrg{
		fakeOrg: &fakeOrg{
			gates: []map[string]interface{}{
				{"id": "g1", "roleId": "lead", "name": "deploy", "status": "pending", "createdAt": 1},
			},
		},
		gateErr: errors.New("403 forbidden"),
	}
	dec := &pricedDecider{
		err:  errors.New("model parse error"),
		cost: 0.25,
	}
	s := newFailingTestService(t, org, dec)
	s.now = func() time.Time { return now }

	a := Defaults("p", "growth")
	a.Level = orgdesign.LevelFull
	a.OnDeciderFailure = "deny"
	if err := s.Store.Put(ctx, a, "cli"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()

	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatal(err)
	}
	usage, err := s.Store.Usage(ctx, "p", "growth", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if usage.DeciderDecisions != 1 || usage.DeciderUSD != 0.25 {
		t.Fatalf("usage = %+v, want 1/$0.25", usage)
	}
	// Next tick must not call the model again.
	now = now.Add(20 * time.Second)
	if _, err := s.ProcessOrg(ctx, "p", root, "growth"); err != nil {
		t.Fatal(err)
	}
	if dec.calls != 1 {
		t.Fatalf("dec.calls = %d, want 1", dec.calls)
	}
}
