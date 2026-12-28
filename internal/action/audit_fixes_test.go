package action

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browser"
	"github.com/rs/zerolog"
)

func TestAuditLoopPropagatesContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ae, _, _ := newLoopTestExecutor(t, 0)
	ae.handlers["cancel_me"] = func(ctx context.Context, step StepDef) (*StepResult, error) {
		cancel()
		return &StepResult{Success: false, StepID: step.ID, Error: ctx.Err()}, nil
	}
	ae.SetVariable("items", []interface{}{"only-one"})
	steps := []StepDef{{ID: "s1", Type: "cancel_me"}}
	loop := LoopDef{ID: "l1", Iterator: "items", Steps: []string{"s1"}}

	err := ae.executeLoop(ctx, loop, steps)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("executeLoop err = %v, want context.Canceled", err)
	}
	if reached := ae.reachedIndexByLoop["l1"]; reached != 0 {
		t.Fatalf("reachedIndexByLoop = %d, want 0 (cancelled item must not advance progress)", reached)
	}
}

func TestAuditLooksLikeConfigKey(t *testing.T) {
	if !looksLikeConfigKey("send_button") {
		t.Error("expected send_button to look like a configKey")
	}
	for _, css := range []string{"button[aria-label='Send']", "div > span", "a:hover", ".btn", "#id", "//div"} {
		if looksLikeConfigKey(css) {
			t.Errorf("looksLikeConfigKey(%q) = true, want false", css)
		}
	}
}

func TestAuditFindElementSelectorSetsVariableName(t *testing.T) {
	page := &fakeElemPage{found: &stubElem{}}
	ae := NewActionExecutor(context.Background(), page, nil, nil, nil, nil, zerolog.Nop())
	res, err := ae.stepFindElement(context.Background(), StepDef{
		ID:           "find1",
		Type:         "find_element",
		Selector:     "button.send",
		VariableName: "has_send",
	})
	if err != nil || !res.Success {
		t.Fatalf("stepFindElement: res=%+v err=%v", res, err)
	}
	v, ok := ae.execCtx.GetVariable("has_send")
	if !ok || v != true {
		t.Fatalf("VariableName has_send = (%v, %v), want (true, true)", v, ok)
	}
}

type fakeElemPage struct {
	browser.PageInterface
	found browser.ElementHandle
}

func (f *fakeElemPage) Element(_ string, _ time.Duration) (browser.ElementHandle, error) {
	return f.found, nil
}

type stubElem struct{ browser.ElementHandle }

func TestAuditFormatSelectorSummary(t *testing.T) {
	got := formatSelectorSummary([]string{"#a", "#b", "#c", "#d", "#e"})
	if !strings.Contains(got, "+1 more") {
		t.Errorf("formatSelectorSummary = %q, want truncation marker", got)
	}
}
