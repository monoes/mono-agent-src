package action

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestValidateAndClampNumericInputs(t *testing.T) {
	def := &ActionDef{
		ActionType: "send_dms",
		Platform:   "TIKTOK",
		Inputs: &InputDef{
			Optional: []json.RawMessage{
				json.RawMessage(`{"name":"maxMessagesPerRun","type":"number","default":5,"min":1,"max":20}`),
			},
		},
	}

	t.Run("clamps above max", func(t *testing.T) {
		ae := NewActionExecutor(context.Background(), nil, nil, nil, nil, nil, zerolog.Nop())
		ae.SetVariable("maxMessagesPerRun", 500)
		if err := ae.validateRequiredInputs(def); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, _ := ae.execCtx.GetVariable("maxMessagesPerRun")
		if got != 20 {
			t.Fatalf("expected clamped value 20, got %v (%T)", got, got)
		}
	})

	t.Run("clamps below min", func(t *testing.T) {
		ae := NewActionExecutor(context.Background(), nil, nil, nil, nil, nil, zerolog.Nop())
		ae.SetVariable("maxMessagesPerRun", 0)
		if err := ae.validateRequiredInputs(def); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, _ := ae.execCtx.GetVariable("maxMessagesPerRun")
		if got != 1 {
			t.Fatalf("expected clamped value 1, got %v (%T)", got, got)
		}
	})

	t.Run("rejects unparseable text", func(t *testing.T) {
		ae := NewActionExecutor(context.Background(), nil, nil, nil, nil, nil, zerolog.Nop())
		ae.SetVariable("maxMessagesPerRun", "abc")
		err := ae.validateRequiredInputs(def)
		if err == nil || !strings.Contains(err.Error(), "must be a number") {
			t.Fatalf("expected numeric validation error, got %v", err)
		}
	})
}

func TestSideEffectLoopRejectsInvalidOrNonPositiveCap(t *testing.T) {
	sideEffectSteps := []StepDef{
		{ID: "send", Type: "log", Value: "sending", SideEffect: true},
	}

	cases := []struct {
		name   string
		capVal interface{}
	}{
		{"zero", 0},
		{"negative", -5},
		{"unparseable", "abc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ae, _, _ := newLoopTestExecutor(t, 0)
			ae.SetVariable("selectedListItems", loopTestItems(10))
			ae.SetVariable("cap", tc.capVal)

			loop := LoopDef{
				ID:       "send_loop",
				Iterator: "selectedListItems",
				IndexVar: "reachedIndex",
				Steps:    []string{"send"},
				MaxItems: "{{cap}}",
			}
			err := ae.executeLoop(context.Background(), loop, sideEffectSteps)
			if err == nil {
				t.Fatalf("expected error for side-effect loop with cap=%v, got nil", tc.capVal)
			}
		})
	}
}
