package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type stubRetryAfterErr struct {
	msg string
	d   time.Duration
}

func (e stubRetryAfterErr) Error() string             { return e.msg }
func (e stubRetryAfterErr) RetryAfter() time.Duration { return e.d }

type auditFuncExecutor struct {
	typ string
	fn  func(ctx context.Context, input NodeInput, config map[string]interface{}) ([]NodeOutput, error)
}

func (f auditFuncExecutor) Type() string { return f.typ }
func (f auditFuncExecutor) Execute(ctx context.Context, input NodeInput, config map[string]interface{}) ([]NodeOutput, error) {
	return f.fn(ctx, input, config)
}

// Regression test: when attempt 0 routes a subset of items to the "error"
// handle (absorbErrorOutput sets partial=true without initializing failed),
// and attempt 1 fails with a non-retryable error, failAll must not panic on
// a nil map and must preserve the succeeded items alongside PartialItemsError.
func TestExecuteWithRetry_RoutedPartialThenNonRetryableNoPanic(t *testing.T) {
	oldSleep := retrySleep
	retrySleep = func(context.Context, time.Duration) error { return nil }
	defer func() { retrySleep = oldSleep }()

	var attempts int
	exec := auditFuncExecutor{
		typ: "test.partial_nonretryable",
		fn: func(_ context.Context, input NodeInput, _ map[string]interface{}) ([]NodeOutput, error) {
			attempts++
			if attempts == 1 {
				return []NodeOutput{
					{Handle: "main", Items: []Item{input.Items[0]}},
					{Handle: "error", Items: []Item{NewItem(map[string]interface{}{"error": "transient"})}, FailedIndexes: []int{1}},
				}, nil
			}
			return nil, ErrInvalidConfig
		},
	}

	input := NodeInput{Items: []Item{
		NewItem(map[string]interface{}{"id": 1}),
		NewItem(map[string]interface{}{"id": 2}),
	}}
	policy := RetryPolicy{MaxRetries: 2, BackoffType: "fixed", InitialDelay: 1}
	outs, err := executeWithRetry(context.Background(), exec, input, map[string]interface{}{}, policy)
	if err == nil {
		t.Fatal("expected PartialItemsError, got nil")
	}
	var pie *PartialItemsError
	if !errors.As(err, &pie) {
		t.Fatalf("expected *PartialItemsError, got %T: %v", err, err)
	}
	if len(pie.FailedIndexes) != 1 || pie.FailedIndexes[0] != 1 {
		t.Fatalf("FailedIndexes = %v, want [1]", pie.FailedIndexes)
	}
	if len(outs) != 1 || len(outs[0].Items) != 1 || outs[0].Items[0].JSON["id"] != 1 {
		t.Fatalf("unexpected succeeded outputs: %+v", outs)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (must stop after non-retryable error)", attempts)
	}
}

func TestExecuteWithRetry_HonorsRetryAfterError(t *testing.T) {
	var slept []time.Duration
	oldSleep := retrySleep
	retrySleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	defer func() { retrySleep = oldSleep }()

	var attempts int
	exec := auditFuncExecutor{
		typ: "test.retry_after",
		fn: func(_ context.Context, input NodeInput, _ map[string]interface{}) ([]NodeOutput, error) {
			attempts++
			if attempts == 1 {
				return nil, stubRetryAfterErr{msg: "HTTP 429: slow down", d: 7 * time.Second}
			}
			return []NodeOutput{{Handle: "main", Items: input.Items}}, nil
		},
	}

	policy := RetryPolicy{MaxRetries: 2, BackoffType: "fixed", InitialDelay: 1}
	if _, err := executeWithRetry(context.Background(), exec, NodeInput{Items: []Item{NewItem(map[string]interface{}{"ok": true})}}, nil, policy); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(slept) != 1 || slept[0] != 7*time.Second {
		t.Fatalf("slept = %v, want [7s]", slept)
	}
}

func TestExecutionTimeout_NaNAndOverflowSafe(t *testing.T) {
	cases := []struct {
		name string
		val  interface{}
		want time.Duration
	}{
		{"json_number", json.Number("12.5"), 12500 * time.Millisecond},
		{"nan_float", math.NaN(), 0},
		{"inf_float", math.Inf(1), 0},
		{"overflow_float", 1e30, 0},
		{"nan_string", "NaN", 0},
		{"inf_string", "Inf", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := &Workflow{Settings: map[string]interface{}{ExecutionTimeoutSetting: tc.val}}
			if got := executionTimeout(wf); got != tc.want {
				t.Fatalf("executionTimeout(%v) = %v, want %v", tc.val, got, tc.want)
			}
		})
	}
}

func TestExpression_CollectionsAndNumericCoercion(t *testing.T) {
	engine := NewExpressionEngine()
	ctx := ExpressionContext{
		JSON: map[string]interface{}{
			"csv":  "alpha,beta,gamma",
			"tags": []interface{}{"go", 42, "wf"},
			"id":   float64(12345678),
			"num":  json.Number("99"),
		},
		Env: map[string]string{"API_HOST": "example.com"},
	}

	tests := []struct {
		expr string
		want string
	}{
		{`{{ $env["API_HOST"] }}`, "example.com"},
		{`{{ index (split "," $json.csv) 1 }}`, "beta"},
		{`{{ len (split "," $json.csv) }}`, "3"},
		{`{{ len $json.missing }}`, "0"},
		{`{{ len $env }}`, "1"},
		{`{{ join " | " $json.tags }}`, "go | 42 | wf"},
		{`{{ join "," $json.missing }}`, ""},
		{`{{ $json.id | contains "12345678" }}`, "true"},
		{`{{ toInt $json.num }}`, "99"},
		{`{{ toFloat $json.num }}`, "99"},
		{`{{ toBool $json.num }}`, "true"},
	}
	for _, tc := range tests {
		got, err := engine.EvaluateString(tc.expr, ctx)
		if err != nil {
			t.Errorf("EvaluateString(%q) error: %v", tc.expr, err)
			continue
		}
		if got != tc.want {
			t.Errorf("EvaluateString(%q) = %q, want %q", tc.expr, got, tc.want)
		}
	}
}

func TestScheduleFirePlan_ConcurrentFireSerialized(t *testing.T) {
	var fired atomic.Int32
	tm := NewTriggerManager(nil, nil, nil, func(_, _ string, _ []Item) {
		fired.Add(1)
	}, zerolog.Nop())

	plan := tm.newScheduleFirePlan("wf-1", "n-1", schedulePolicy{overlap: OverlapSkip})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plan.fire(scheduleItems(time.Now(), false))
		}()
	}
	wg.Wait()
	if fired.Load() != 8 {
		t.Fatalf("fired = %d, want 8 (no active DB runs)", fired.Load())
	}
}
