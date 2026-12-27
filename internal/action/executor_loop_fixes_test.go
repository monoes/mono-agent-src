package action

import (
	"context"
	"errors"
	"testing"
)

type dailyErrStorage struct {
	*capTestStorage
	dailyGetErr error
}

func (s *dailyErrStorage) GetDailyActionCount(actionType string) (int, error) {
	if s.dailyGetErr != nil {
		return 0, s.dailyGetErr
	}
	return s.capTestStorage.GetDailyActionCount(actionType)
}

// browser-7: once one loop item exhausts a step's retry budget, the next item
// must start with a fresh retry budget rather than failing on the first try.
func TestRetryBudgetResetsAfterExhaustion(t *testing.T) {
	ae, _, _ := newLoopTestExecutor(t, 0)
	ae.SetVariable("selectedListItems", loopTestItems(3))

	calls := 0
	ae.handlers["always_fail"] = func(_ context.Context, step StepDef) (*StepResult, error) {
		calls++
		return &StepResult{Success: false, StepID: step.ID, Error: errors.New("boom")}, nil
	}

	steps := []StepDef{
		{
			ID:   "flaky",
			Type: "always_fail",
			OnError: &ErrorHandlerDef{
				Action:     ErrorActionRetry,
				MaxRetries: 2,
				OnFailure:  string(ErrorActionMarkFailed),
			},
		},
	}
	loop := LoopDef{
		ID:       "retry_loop",
		Iterator: "selectedListItems",
		IndexVar: "reachedIndex",
		Steps:    []string{"flaky"},
	}

	if err := ae.executeLoop(context.Background(), loop, steps); err != nil {
		t.Fatalf("executeLoop error: %v", err)
	}
	// 3 items * (1 initial attempt + 2 retries) = 9 attempts.
	if calls != 9 {
		t.Fatalf("expected 9 attempts across 3 items (3 per item), got %d", calls)
	}
	if got := ae.execCtx.FailedItemsCount(); got != 3 {
		t.Fatalf("expected 3 failed items, got %d", got)
	}
}

// browser-8: mark_failed items must not consume the daily cap, and a read error
// on the daily counter must stop a side-effect loop instead of running unlimited.
func TestDailyCapSkipsFailedItemsAndFailsOnReadError(t *testing.T) {
	t.Run("mark_failed does not increment daily count", func(t *testing.T) {
		ae, store, _ := newLoopTestExecutor(t, 0)
		ae.action.Type = "follow_users"
		ae.SetVariable("selectedListItems", loopTestItems(5))

		calls := 0
		ae.handlers["fail_step"] = func(_ context.Context, step StepDef) (*StepResult, error) {
			calls++
			return &StepResult{Success: false, StepID: step.ID, Error: errors.New("profile missing")}, nil
		}

		steps := []StepDef{
			{
				ID:         "follow",
				Type:       "fail_step",
				SideEffect: true,
				OnError:    &ErrorHandlerDef{Action: ErrorActionMarkFailed},
			},
		}
		loop := LoopDef{
			ID:             "follow_loop",
			Iterator:       "selectedListItems",
			IndexVar:       "reachedIndex",
			Steps:          []string{"follow"},
			MaxItemsPerDay: "3",
		}

		if err := ae.executeLoop(context.Background(), loop, steps); err != nil {
			t.Fatalf("executeLoop error: %v", err)
		}
		if calls != 5 {
			t.Fatalf("expected all 5 items to be attempted (failures do not consume daily cap), got %d", calls)
		}
		if got := store.dailyCounts["follow_users"]; got != 0 {
			t.Fatalf("expected daily count 0 after all failures, got %d", got)
		}
	})

	t.Run("side-effect loop fails when daily counter read errors", func(t *testing.T) {
		ae, store, _ := newLoopTestExecutor(t, 0)
		ae.action.Type = "follow_users"
		ae.db = &dailyErrStorage{capTestStorage: store, dailyGetErr: errors.New("db locked")}
		ae.SetVariable("selectedListItems", loopTestItems(3))

		calls := 0
		ae.handlers["send_step"] = func(_ context.Context, step StepDef) (*StepResult, error) {
			calls++
			return &StepResult{Success: true, StepID: step.ID}, nil
		}

		steps := []StepDef{
			{ID: "send", Type: "send_step", SideEffect: true},
		}
		loop := LoopDef{
			ID:             "send_loop",
			Iterator:       "selectedListItems",
			IndexVar:       "reachedIndex",
			Steps:          []string{"send"},
			MaxItemsPerDay: "3",
		}

		err := ae.executeLoop(context.Background(), loop, steps)
		if err == nil {
			t.Fatal("expected error when daily count cannot be read on side-effect loop")
		}
		if calls != 0 {
			t.Fatalf("expected 0 side-effect calls on daily-cap read error, got %d", calls)
		}
	})
}

// browser-3 follow-up: InitialProcessed carries targets already processed in
// earlier retry attempts of the same execution so per-session caps still hold.
func TestInitialProcessedEnforcesSessionCapAcrossRetries(t *testing.T) {
	ae, _, _ := newLoopTestExecutor(t, 0)
	ae.InitialProcessed = 3
	ae.SetVariable("selectedListItems", loopTestItems(10))

	calls := 0
	ae.handlers["send_step"] = func(_ context.Context, step StepDef) (*StepResult, error) {
		calls++
		return &StepResult{Success: true, StepID: step.ID}, nil
	}

	steps := []StepDef{
		{ID: "send", Type: "send_step", SideEffect: true},
	}
	loop := LoopDef{
		ID:       "send_loop",
		Iterator: "selectedListItems",
		IndexVar: "reachedIndex",
		Steps:    []string{"send"},
		MaxItems: "5",
	}

	if err := ae.executeLoop(context.Background(), loop, steps); err != nil {
		t.Fatalf("executeLoop error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 items processed (3 prior + 2 = cap 5), got %d", calls)
	}
}
