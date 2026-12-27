package nodes

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"

	"github.com/monoes/mono-agent/internal/action"
	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
	_ "modernc.org/sqlite"
)

type cappedSendSource struct{}

func (cappedSendSource) Load(a, t string) ([]byte, error) {
	if a != "acme" || t != "capped_send" {
		return nil, fmt.Errorf("not found %s/%s", a, t)
	}
	return []byte(`{"actionType":"capped_send","automation":"acme","sideEffects":"message",
	  "steps":[{"id":"send","type":"call_bot_method","methodName":"send","args":["{{item.username}}"],
	    "sideEffect":true,"onError":{"action":"mark_failed"}}],
	  "loops":[{"id":"each","iterator":"selectedListItems","steps":["send"],"maxItems":"2"}]}`), nil
}
func (cappedSendSource) List() ([]string, error) { return []string{"acme/capped_send"}, nil }
func (cappedSendSource) Package(string) action.PackageContext {
	return confirmedPkg{outPkg{native: "acme"}}
}

func newStaticDataTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE workflow_static_data (
		workflow_id TEXT NOT NULL,
		node_id     TEXT NOT NULL DEFAULT '',
		key         TEXT NOT NULL,
		value       TEXT NOT NULL,
		updated_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (workflow_id, node_id, key)
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestBrowserNode_LoopCapSurfacesUnprocessedAndResumesAcrossRuns verifies
// browser-1: when a loop hits maxItems, BrowserNode surfaces loop_cap_reached
// (with unprocessed indexes and targets) in its output and persists progress
// across executions so the next run of the same target list continues from the
// cap boundary instead of repeating the first N targets.
func TestBrowserNode_LoopCapSurfacesUnprocessedAndResumesAcrossRuns(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	bot := &flakyBot{}
	action.SetDefSource(cappedSendSource{})
	prevSP, prevBR := globalSessionProvider, globalBotRegistry
	SetGlobalSessionProvider(pageProvider{})
	SetGlobalBotRegistry(botRegistry{bot: bot})
	t.Cleanup(func() {
		action.SetDefSource(nil)
		SetGlobalSessionProvider(prevSP)
		SetGlobalBotRegistry(prevBR)
	})

	db := newStaticDataTestDB(t)
	baseCtx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
	node := NewBrowserNode("acme", "capped_send")
	cfg := sendConfig("a", "b", "c", "d", "e")

	// Run 1: processes a, b; hits cap 2; leaves c, d, e unprocessed.
	ctx1 := workflow.WithNodeState(baseCtx, nil)
	in1 := workflow.NodeInput{
		WorkflowID:  "wf-cap",
		ExecutionID: "exec-1",
		NodeID:      "node-1",
		Items:       []workflow.Item{workflow.NewItem(map[string]interface{}{"batch": 1})},
	}
	out1, err := node.Execute(ctx1, in1, cfg)
	if err != nil {
		t.Fatalf("run 1: %v", err)
	}
	if !reflect.DeepEqual(bot.sent, []string{"a", "b"}) {
		t.Fatalf("run 1 sent = %v, want [a b]", bot.sent)
	}
	cap1, ok := out1[0].Items[0].JSON["loop_cap_reached"].(map[string]interface{})
	if !ok {
		t.Fatalf("run 1 output missing loop_cap_reached: %#v", out1[0].Items[0].JSON)
	}
	if cap1["unprocessed_count"] != 3 || !reflect.DeepEqual(cap1["unprocessed_indexes"], []int{2, 3, 4}) ||
		!reflect.DeepEqual(cap1["unprocessed_targets"], []interface{}{"c", "d", "e"}) {
		t.Fatalf("run 1 loop_cap_reached = %#v", cap1)
	}

	// Run 2 (new execution, fresh per-execution node state): resumes at c, d.
	ctx2 := workflow.WithNodeState(baseCtx, nil)
	in2 := workflow.NodeInput{
		WorkflowID:  "wf-cap",
		ExecutionID: "exec-2",
		NodeID:      "node-1",
		Items:       []workflow.Item{workflow.NewItem(map[string]interface{}{"batch": 2})},
	}
	out2, err := node.Execute(ctx2, in2, cfg)
	if err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if !reflect.DeepEqual(bot.sent, []string{"a", "b", "c", "d"}) {
		t.Fatalf("run 2 sent = %v, want [a b c d]", bot.sent)
	}
	cap2, ok := out2[0].Items[0].JSON["loop_cap_reached"].(map[string]interface{})
	if !ok {
		t.Fatalf("run 2 output missing loop_cap_reached: %#v", out2[0].Items[0].JSON)
	}
	if cap2["unprocessed_count"] != 1 || !reflect.DeepEqual(cap2["unprocessed_indexes"], []int{4}) ||
		!reflect.DeepEqual(cap2["unprocessed_targets"], []interface{}{"e"}) {
		t.Fatalf("run 2 loop_cap_reached = %#v", cap2)
	}

	// Run 3: finishes e; no cap reached; clears saved progress.
	ctx3 := workflow.WithNodeState(baseCtx, nil)
	in3 := workflow.NodeInput{
		WorkflowID:  "wf-cap",
		ExecutionID: "exec-3",
		NodeID:      "node-1",
		Items:       []workflow.Item{workflow.NewItem(map[string]interface{}{"batch": 3})},
	}
	out3, err := node.Execute(ctx3, in3, cfg)
	if err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if !reflect.DeepEqual(bot.sent, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("run 3 sent = %v, want [a b c d e]", bot.sent)
	}
	if _, hasCap := out3[0].Items[0].JSON["loop_cap_reached"]; hasCap {
		t.Fatalf("run 3 should not report loop_cap_reached after finishing all targets: %#v", out3[0].Items[0].JSON)
	}

	// Run 4: now that the previous full pass finished, a fresh run starts at a, b again.
	bot.sent = nil
	ctx4 := workflow.WithNodeState(baseCtx, nil)
	in4 := workflow.NodeInput{
		WorkflowID:  "wf-cap",
		ExecutionID: "exec-4",
		NodeID:      "node-1",
		Items:       []workflow.Item{workflow.NewItem(map[string]interface{}{"batch": 4})},
	}
	if _, err := node.Execute(ctx4, in4, cfg); err != nil {
		t.Fatalf("run 4: %v", err)
	}
	if !reflect.DeepEqual(bot.sent, []string{"a", "b"}) {
		t.Fatalf("run 4 sent = %v, want [a b] after full pass cleared progress", bot.sent)
	}
}
