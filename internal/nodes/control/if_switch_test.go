package control

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestIfNode_NumericComparisonsFloat64VsInt(t *testing.T) {
	node := &IfNode{}

	// "all" mode: JSON float64 status=200 compared with int literal 200.
	out, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{{JSON: map[string]interface{}{"status": float64(200)}}},
	}, map[string]interface{}{
		"condition": "{{ eq $json.status 200 }}",
		"mode":      "all",
	})
	if err != nil {
		t.Fatalf("Execute (all): %v", err)
	}
	if len(out[0].Items) != 1 || len(out[1].Items) != 0 {
		t.Fatalf("all mode: true=%d false=%d, want 1/0", len(out[0].Items), len(out[1].Items))
	}

	// "per_item" mode: JSON float64 age compared with int literal 18.
	out, err = node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{
			{JSON: map[string]interface{}{"age": float64(25)}},
			{JSON: map[string]interface{}{"age": float64(15)}},
		},
	}, map[string]interface{}{
		"condition": "{{ gt $json.age 18 }}",
		"mode":      "per_item",
	})
	if err != nil {
		t.Fatalf("Execute (per_item): %v", err)
	}
	if len(out[0].Items) != 1 || out[0].Items[0].JSON["age"] != float64(25) {
		t.Fatalf("per_item true branch = %v, want age=25", out[0].Items)
	}
	if len(out[1].Items) != 1 || out[1].Items[0].JSON["age"] != float64(15) {
		t.Fatalf("per_item false branch = %v, want age=15", out[1].Items)
	}
}

func TestIfNode_InvalidConditionFailsNode(t *testing.T) {
	node := &IfNode{}
	for _, mode := range []string{"all", "per_item"} {
		t.Run("syntax_"+mode, func(t *testing.T) {
			_, err := node.Execute(context.Background(), workflow.NodeInput{
				Items: []workflow.Item{{JSON: map[string]interface{}{"status": "active"}}},
			}, map[string]interface{}{
				"condition": "{{ $json.status == 'active' }}",
				"mode":      mode,
			})
			if err == nil {
				t.Fatalf("expected error for invalid syntax in mode=%s, got nil", mode)
			}
			if !strings.HasPrefix(err.Error(), "if condition error:") {
				t.Errorf("error %q should have prefix \"if condition error:\"", err)
			}
		})

		t.Run("non_bool_no_leak_"+mode, func(t *testing.T) {
			_, err := node.Execute(context.Background(), workflow.NodeInput{
				Items: []workflow.Item{{JSON: map[string]interface{}{"secret": "TOP-SECRET-VALUE"}}},
			}, map[string]interface{}{
				"condition": "{{ $json.secret }}",
				"mode":      mode,
			})
			if err == nil {
				t.Fatalf("expected error for non-boolean result in mode=%s, got nil", mode)
			}
			if strings.Contains(err.Error(), "TOP-SECRET-VALUE") {
				t.Errorf("error %q leaked evaluated item value", err)
			}
		})
	}
}

func TestSwitchNode_InvalidExpressionFailsNode(t *testing.T) {
	node := &SwitchNode{}
	_, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{{JSON: map[string]interface{}{"status": "open"}}},
	}, map[string]interface{}{
		"field": "{{ $json.status == 'open' }}",
		"cases": []interface{}{"open", "closed"},
	})
	if err == nil {
		t.Fatal("expected error for invalid switch expression, got nil")
	}
	if !strings.HasPrefix(err.Error(), "switch expression error:") {
		t.Errorf("error %q should have prefix \"switch expression error:\"", err)
	}
}
