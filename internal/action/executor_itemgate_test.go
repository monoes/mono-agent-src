package action

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A loop that sends to items it found while running asks the gate about
// each: the item it refuses is skipped and said so, the others go on.
func TestExecuteLoopItemGateSkipsRefusedItems(t *testing.T) {
	ae, _, _ := newLoopTestExecutor(t, 0)
	ae.SetVariable("foundPosts", []interface{}{
		map[string]interface{}{"author": "ada"}, map[string]interface{}{"author": "stop-me"}, map[string]interface{}{"author": "bob"},
	})
	var asked []string
	ae.ItemGate = func(_ context.Context, item interface{}) (string, error) {
		a := item.(map[string]interface{})["author"].(string)
		asked = append(asked, a)
		if a == "stop-me" {
			return "Sam Stop is marked do-not-contact", nil
		}
		return "", nil
	}
	steps := []StepDef{{ID: "send", Type: "log", Value: "to {{item.author}}", SideEffect: true}}
	loop := LoopDef{ID: "posts", Iterator: "foundPosts", IndexVar: "i", Steps: []string{"send"}}
	if err := ae.executeLoop(context.Background(), loop, steps); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "ada,stop-me,bob" {
		t.Fatalf("asked %v", asked)
	}
	if got := ae.execCtx.GetStepResult("send"); got == nil || got.Data != "to bob" {
		t.Fatalf("the last item did not go: %v", got)
	}
	res := ae.execCtx.ExtractedItems
	if len(res) != 1 || res[0]["skipped"] != true || !strings.Contains(res[0]["message"].(string), "Sam Stop is marked do-not-contact") {
		t.Fatalf("records = %v", res)
	}
}

// A step that sends nothing, a caller's own target list and a gate that
// cannot answer are each handled: nothing is asked, or the loop stops.
func TestExecuteLoopItemGateScope(t *testing.T) {
	asked := 0
	gate := func(context.Context, interface{}) (string, error) { asked++; return "no", nil }
	items := []interface{}{map[string]interface{}{"author": "ada"}}

	ae, _, _ := newLoopTestExecutor(t, 0)
	ae.SetVariable("foundPosts", items)
	ae.ItemGate = gate
	read := []StepDef{{ID: "s", Type: "log", Value: "x"}}
	if err := ae.executeLoop(context.Background(), LoopDef{ID: "l", Iterator: "foundPosts", IndexVar: "i", Steps: []string{"s"}}, read); err != nil || asked != 0 {
		t.Fatalf("a read-only loop asked the gate: %d %v", asked, err)
	}

	ae, _, _ = newLoopTestExecutor(t, 0)
	ae.SetVariable("selectedListItems", items)
	ae.ItemGate = gate
	send := []StepDef{{ID: "s", Type: "log", Value: "x", SideEffect: true}}
	if err := ae.executeLoop(context.Background(), LoopDef{ID: "l", Iterator: "selectedListItems", IndexVar: "i", Steps: []string{"s"}}, send); err != nil || asked != 0 {
		t.Fatalf("a caller's target list was asked again: %d %v", asked, err)
	}

	ae, _, _ = newLoopTestExecutor(t, 0)
	ae.SetVariable("foundPosts", items)
	ae.ItemGate = func(context.Context, interface{}) (string, error) { return "", errors.New("db down") }
	err := ae.executeLoop(context.Background(), LoopDef{ID: "l", Iterator: "foundPosts", IndexVar: "i", Steps: []string{"s"}}, send)
	if err == nil || !strings.Contains(err.Error(), "db down") || ae.execCtx.GetStepResult("s") != nil {
		t.Fatalf("err = %v, want the loop to stop before sending", err)
	}
}
