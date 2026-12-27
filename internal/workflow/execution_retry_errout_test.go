package workflow

import (
	"context"
	"testing"
)

// A node that routes its failure to the "error" output (http.request on an
// HTTP 500, a failed command) is retried per retry_policy like one that
// returns an error, and routes the last attempt's error items when every
// attempt failed.
func TestExecuteWithRetry_ErrorOutputIsRetried(t *testing.T) {
	noSleep(t)
	errItem := []Item{NewItem(map[string]interface{}{"status": 500, "body": "boom"})}
	okItem := []Item{NewItem(map[string]interface{}{"status": 200})}
	calls := 0
	flaky := funcExecutor(func(context.Context, NodeInput) ([]NodeOutput, error) {
		calls++
		if calls <= 2 {
			return []NodeOutput{{Handle: "error", Items: errItem}}, nil
		}
		return []NodeOutput{{Handle: "main", Items: okItem}}, nil
	})
	out, err := executeWithRetry(context.Background(), flaky, NodeInput{}, map[string]interface{}{}, RetryPolicy{MaxRetries: 3, InitialDelay: 1})
	if err != nil || calls != 3 || len(out) != 1 || out[0].Handle != "main" {
		t.Fatalf("flaky: calls=%d out=%v err=%v; want success on the 3rd attempt", calls, out, err)
	}

	calls = 0
	down := funcExecutor(func(context.Context, NodeInput) ([]NodeOutput, error) {
		calls++
		return []NodeOutput{{Handle: "error", Items: errItem}}, nil
	})
	out, err = executeWithRetry(context.Background(), down, NodeInput{}, map[string]interface{}{}, RetryPolicy{MaxRetries: 2, InitialDelay: 1})
	if err != nil || calls != 3 || len(out) != 1 || out[0].Handle != "error" {
		t.Fatalf("down: calls=%d out=%v err=%v; want 3 attempts, then the error items routed", calls, out, err)
	}

	calls = 0
	if _, err := executeWithRetry(context.Background(), down, NodeInput{}, map[string]interface{}{}, RetryPolicy{}); err != nil || calls != 1 {
		t.Fatalf("no policy: calls=%d err=%v; want one attempt", calls, err)
	}
}

func TestExecuteWithRetry_ErrorOutputPartialRetryOnlyFailedItems(t *testing.T) {
	noSleep(t)
	counts := map[string]int{}
	in := NodeInput{
		Items: []Item{
			NewItem(map[string]interface{}{"id": "a"}),
			NewItem(map[string]interface{}{"id": "b"}),
			NewItem(map[string]interface{}{"id": "c"}),
		},
	}

	// Item "c" fails on attempt 1 and succeeds on attempt 2; "a" and "b" must only run once.
	flakyBatch := funcExecutor(func(_ context.Context, inp NodeInput) ([]NodeOutput, error) {
		var mainOut, errOut []Item
		var failedIdx []int
		for i, it := range inp.Items {
			id := it.JSON["id"].(string)
			counts[id]++
			if id == "c" && counts[id] == 1 {
				errOut = append(errOut, NewItem(map[string]interface{}{"id": id, "status": 503}))
				failedIdx = append(failedIdx, i)
			} else {
				mainOut = append(mainOut, NewItem(map[string]interface{}{"id": id, "status": 200}))
			}
		}
		var outs []NodeOutput
		if len(mainOut) > 0 {
			outs = append(outs, NodeOutput{Handle: "main", Items: mainOut})
		}
		if len(errOut) > 0 {
			outs = append(outs, NodeOutput{Handle: "error", Items: errOut, FailedIndexes: failedIdx})
		}
		return outs, nil
	})
	out, err := executeWithRetry(context.Background(), flakyBatch, in, map[string]interface{}{}, RetryPolicy{MaxRetries: 2, InitialDelay: 1})
	if err != nil {
		t.Fatalf("flakyBatch err = %v", err)
	}
	if counts["a"] != 1 || counts["b"] != 1 || counts["c"] != 2 {
		t.Fatalf("counts = %v, want a:1 b:1 c:2", counts)
	}
	if len(out) != 1 || out[0].Handle != "main" || len(out[0].Items) != 3 {
		t.Fatalf("out = %+v, want 3 main items", out)
	}

	// Item "c" fails on every attempt: "a" and "b" run once, final output has main(2) + error(1).
	counts = map[string]int{}
	permBatch := funcExecutor(func(_ context.Context, inp NodeInput) ([]NodeOutput, error) {
		var mainOut, errOut []Item
		var failedIdx []int
		for i, it := range inp.Items {
			id := it.JSON["id"].(string)
			counts[id]++
			if id == "c" {
				errOut = append(errOut, NewItem(map[string]interface{}{"id": id, "status": 503}))
				failedIdx = append(failedIdx, i)
			} else {
				mainOut = append(mainOut, NewItem(map[string]interface{}{"id": id, "status": 200}))
			}
		}
		var outs []NodeOutput
		if len(mainOut) > 0 {
			outs = append(outs, NodeOutput{Handle: "main", Items: mainOut})
		}
		if len(errOut) > 0 {
			outs = append(outs, NodeOutput{Handle: "error", Items: errOut, FailedIndexes: failedIdx})
		}
		return outs, nil
	})
	out, err = executeWithRetry(context.Background(), permBatch, in, map[string]interface{}{}, RetryPolicy{MaxRetries: 2, InitialDelay: 1})
	if err != nil {
		t.Fatalf("permBatch err = %v", err)
	}
	if counts["a"] != 1 || counts["b"] != 1 || counts["c"] != 3 {
		t.Fatalf("counts = %v, want a:1 b:1 c:3", counts)
	}
	if len(out) != 2 || out[0].Handle != "main" || len(out[0].Items) != 2 || out[1].Handle != "error" || len(out[1].Items) != 1 {
		t.Fatalf("out = %+v, want main(2) + error(1)", out)
	}
}
