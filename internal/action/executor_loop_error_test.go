package action

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestExecuteDefFailsOnNonIterableLoopIterator(t *testing.T) {
	db := &capTestStorage{}
	ae := NewActionExecutor(context.Background(), nil, db, nil, nil, nil, zerolog.Nop())
	ae.SetVariable("prompts", "just-a-string")

	def := &ActionDef{
		ActionType: "batch_chat",
		Steps: []StepDef{
			{ID: "log_item", Type: "log", Value: "{{item}}"},
		},
		Loops: []LoopDef{
			{
				ID:       "prompt_loop",
				Iterator: "prompts",
				IndexVar: "idx",
				Steps:    []string{"log_item"},
			},
		},
	}
	act := &StorageAction{
		ID:             "act-non-iter",
		Type:           "batch_chat",
		TargetPlatform: "gemini",
	}

	res, err := ae.ExecuteDef(act, def)
	if err == nil {
		t.Fatalf("ExecuteDef returned nil error for non-iterable loop iterator (state updates: %v)", db.stateUpdates)
	}
	if !strings.Contains(err.Error(), "cannot be iterated") {
		t.Errorf("error = %v, want mention of 'cannot be iterated'", err)
	}
	if len(res.FailedItems) == 0 {
		t.Errorf("expected FailedItems to record loop error, got none")
	}
	if len(db.stateUpdates) == 0 || db.stateUpdates[len(db.stateUpdates)-1] != "FAILED" {
		t.Errorf("final persisted state = %v, want FAILED", db.stateUpdates)
	}
}

func TestExecuteDefFailsOnLoopItemGateError(t *testing.T) {
	db := &capTestStorage{}
	ae := NewActionExecutor(context.Background(), nil, db, nil, nil, nil, zerolog.Nop())
	ae.SetVariable("threads", []interface{}{map[string]interface{}{"handle": "alice"}})
	ae.ItemGate = func(context.Context, interface{}) (string, error) {
		return "", errors.New("db locked")
	}

	def := &ActionDef{
		ActionType: "auto_reply",
		Steps: []StepDef{
			{ID: "send_btn", Type: "log", Value: "replying to {{item.handle}}", SideEffect: true},
		},
		Loops: []LoopDef{
			{
				ID:       "reply_loop",
				Iterator: "threads",
				IndexVar: "idx",
				Steps:    []string{"send_btn"},
			},
		},
	}
	act := &StorageAction{
		ID:             "act-gate-err",
		Type:           "auto_reply",
		TargetPlatform: "linkedin",
	}

	res, err := ae.ExecuteDef(act, def)
	if err == nil {
		t.Fatalf("ExecuteDef returned nil error when ItemGate failed (state updates: %v)", db.stateUpdates)
	}
	if !strings.Contains(err.Error(), "db locked") {
		t.Errorf("error = %v, want mention of 'db locked'", err)
	}
	if len(res.FailedItems) == 0 {
		t.Errorf("expected FailedItems to record ItemGate error, got none")
	}
	if len(db.stateUpdates) == 0 || db.stateUpdates[len(db.stateUpdates)-1] != "FAILED" {
		t.Errorf("final persisted state = %v, want FAILED", db.stateUpdates)
	}
}

func TestRunActionBodyRecordsLoopError(t *testing.T) {
	db := &capTestStorage{}
	ae := NewActionExecutor(context.Background(), nil, db, nil, nil, nil, zerolog.Nop())
	ae.action = &StorageAction{ID: "act-nested", Type: "outer", TargetPlatform: "test"}
	ae.SetVariable("prompts", "not-a-slice")

	nested := &ActionDef{
		ActionType: "inner",
		Steps:      []StepDef{{ID: "log_item", Type: "log", Value: "{{item}}"}},
		Loops: []LoopDef{
			{
				ID:       "inner_loop",
				Iterator: "prompts",
				IndexVar: "idx",
				Steps:    []string{"log_item"},
			},
		},
	}

	_ = ae.runActionBody(context.Background(), nested)
	if !ae.execCtx.HasFailedItems() {
		t.Fatal("expected runActionBody to record a FailedItem for non-iterable loop error")
	}
	if !strings.Contains(ae.execCtx.FailedItems[0].Error.Error(), "cannot be iterated") {
		t.Errorf("recorded error = %v, want mention of 'cannot be iterated'", ae.execCtx.FailedItems[0].Error)
	}
}
