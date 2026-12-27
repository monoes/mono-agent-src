package orgdecide

import (
	"context"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/orgdesign"
)

type hookDecider struct {
	calls int
	fn    func(call int, p Prompt) (Outcome, error)
}

func (d *hookDecider) Decide(_ context.Context, p Prompt) (Outcome, error) {
	d.calls++
	return d.fn(d.calls, p)
}

func TestProcessOrgStopsWhenPausedMidPass(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	root := t.TempDir()

	fake := &fakeOrg{
		gates: []map[string]interface{}{
			{"id": "gate-1", "name": "publish", "description": "post 1", "roleId": "lead", "status": "pending", "createdAt": 1},
			{"id": "gate-2", "name": "publish", "description": "post 2", "roleId": "lead", "status": "pending", "createdAt": 2},
			{"id": "gate-3", "name": "publish", "description": "post 3", "roleId": "lead", "status": "pending", "createdAt": 3},
		},
	}

	svc := NewService(db, nil)
	svc.Client = fake

	a := Defaults("default", "growth")
	a.Level = orgdesign.LevelFull
	if err := svc.Store.Put(ctx, a, "operator"); err != nil {
		t.Fatal(err)
	}

	dec := &hookDecider{
		fn: func(call int, p Prompt) (Outcome, error) {
			// Operator runs `org autonomy pause` while the first decision is in flight.
			paused := *a
			until := time.Now().Add(10 * time.Minute)
			paused.PausedUntil = &until
			if err := svc.Store.Put(ctx, &paused, "operator"); err != nil {
				t.Fatalf("Put pause: %v", err)
			}
			return Outcome{
				Resolver: "model:test",
				CostUSD:  0.02,
				Latency:  10 * time.Millisecond,
				Verdict:  Verdict{Verdict: "approve", Rationale: "looks good"},
			}, nil
		},
	}
	svc.NewDecider = func(*Autonomy) DeciderImpl { return dec }

	if _, err := svc.ProcessOrg(ctx, "default", root, "growth"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}

	if dec.calls != 1 {
		t.Errorf("decider calls = %d, want 1 (must stop after pause)", dec.calls)
	}
	if len(fake.resolved) != 0 {
		t.Errorf("resolved items = %v, want none (in-flight verdict must not be applied after pause)", fake.resolved)
	}
	usage, err := svc.Store.Usage(ctx, "default", "growth", "run-1")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.DeciderDecisions != 1 || usage.DeciderUSD != 0.02 {
		t.Errorf("usage = %+v, want 1 decision and $0.02 recorded for discarded verdict", usage)
	}
}

func TestSweepDelegationsStopsWhenPausedMidPass(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	root := t.TempDir()

	fake := &fakeOrg{
		gates: []map[string]interface{}{
			{"id": "gate-1", "name": "publish", "description": "post 1", "roleId": "lead", "status": "pending", "createdAt": 1},
			{"id": "gate-2", "name": "publish", "description": "post 2", "roleId": "lead", "status": "pending", "createdAt": 2},
		},
	}

	svc := NewService(db, nil)
	svc.Client = fake

	a := Defaults("default", "growth")
	a.Level = orgdesign.LevelFull
	if err := svc.Store.Put(ctx, a, "operator"); err != nil {
		t.Fatal(err)
	}

	past := time.Now().Add(-1 * time.Minute)
	if _, err := svc.Store.Delegate(ctx, "default", "growth", orgdesign.LevelFull, "growth", "boss",
		Item{Kind: KindGate, Ref: "gate-1", Requester: "lead", Class: "gate:publish"}, past); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store.Delegate(ctx, "default", "growth", orgdesign.LevelFull, "growth", "boss",
		Item{Kind: KindGate, Ref: "gate-2", Requester: "lead", Class: "gate:publish"}, past); err != nil {
		t.Fatal(err)
	}

	dec := &hookDecider{
		fn: func(call int, p Prompt) (Outcome, error) {
			paused := *a
			until := time.Now().Add(10 * time.Minute)
			paused.PausedUntil = &until
			if err := svc.Store.Put(ctx, &paused, "operator"); err != nil {
				t.Fatalf("Put pause: %v", err)
			}
			return Outcome{
				Resolver: "model:test",
				CostUSD:  0.03,
				Latency:  10 * time.Millisecond,
				Verdict:  Verdict{Verdict: "approve", Rationale: "looks good"},
			}, nil
		},
	}
	svc.NewDecider = func(*Autonomy) DeciderImpl { return dec }

	svc.SweepDelegations(ctx, "default", root)

	if dec.calls != 1 {
		t.Errorf("decider calls = %d, want 1", dec.calls)
	}
	if len(fake.resolved) != 0 {
		t.Errorf("resolved items = %v, want none after pause", fake.resolved)
	}
	remaining, err := svc.Store.PendingDelegations(ctx, "default")
	if err != nil {
		t.Fatalf("PendingDelegations: %v", err)
	}
	if len(remaining) != 1 {
		t.Errorf("remaining pending delegations = %d, want 1 (second delegation must wait while paused)", len(remaining))
	}
}
