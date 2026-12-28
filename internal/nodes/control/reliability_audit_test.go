package control

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestSetNode_NestedAssignmentDoesNotMutateInputAndPreservesBinary(t *testing.T) {
	origNested := map[string]interface{}{"name": "Alice"}
	inItem := workflow.Item{
		JSON:   map[string]interface{}{"user": origNested},
		Binary: map[string][]byte{"file": []byte("hello")},
	}
	node := &SetNode{}
	outs, err := node.Execute(context.Background(), workflow.NodeInput{Items: []workflow.Item{inItem}}, map[string]interface{}{
		"include_input": true,
		"assignments": []interface{}{
			map[string]interface{}{"field": "user.role", "value": "admin", "type": "string"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, mutated := origNested["role"]; mutated {
		t.Fatalf("SetNode mutated original nested map in place: %v", origNested)
	}
	gotUser := outs[0].Items[0].JSON["user"].(map[string]interface{})
	if gotUser["name"] != "Alice" || gotUser["role"] != "admin" {
		t.Fatalf("unexpected output user map: %v", gotUser)
	}
	if string(outs[0].Items[0].Binary["file"]) != "hello" {
		t.Fatalf("SetNode dropped Binary when include_input=true: %v", outs[0].Items[0].Binary)
	}
}

func TestSetNode_NumberRejectsTrailingGarbage(t *testing.T) {
	node := &SetNode{}
	_, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{workflow.NewItem(map[string]interface{}{})},
	}, map[string]interface{}{
		"assignments": []interface{}{
			map[string]interface{}{"field": "n", "value": "123abc", "type": "number"},
		},
	})
	if err == nil {
		t.Fatal("expected error converting '123abc' to number, got nil")
	}
}

func TestSortNode_DatePreservesSubsecondPrecision(t *testing.T) {
	node := &SortNode{}
	items := []workflow.Item{
		workflow.NewItem(map[string]interface{}{"id": "b", "ts": "2026-01-01T00:00:00.500Z"}),
		workflow.NewItem(map[string]interface{}{"id": "a", "ts": "2026-01-01T00:00:00.100Z"}),
		workflow.NewItem(map[string]interface{}{"id": "c", "ts": "2026-01-01T00:00:00.900Z"}),
	}
	outs, err := node.Execute(context.Background(), workflow.NodeInput{Items: items}, map[string]interface{}{
		"field": "ts",
		"type":  "date",
		"order": "asc",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := []interface{}{outs[0].Items[0].JSON["id"], outs[0].Items[1].JSON["id"], outs[0].Items[2].JSON["id"]}
	if got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("sub-second sort order = %v, want [a b c]", got)
	}
}

func TestSplitInBatches_AcceptsStringBatchSize(t *testing.T) {
	node := &SplitInBatchesNode{}
	items := []workflow.Item{
		workflow.NewItem(map[string]interface{}{"i": 1}),
		workflow.NewItem(map[string]interface{}{"i": 2}),
		workflow.NewItem(map[string]interface{}{"i": 3}),
	}
	outs, err := node.Execute(context.Background(), workflow.NodeInput{Items: items}, map[string]interface{}{
		"batch_size": "2",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(outs[0].Items) != 2 {
		t.Fatalf("batch len = %d, want 2", len(outs[0].Items))
	}
}

func TestCompareDatasets_DeterministicOrder(t *testing.T) {
	node := &CompareDatasetsNode{}
	items := []workflow.Item{
		workflow.NewItem(map[string]interface{}{"id": "1", "v": "a"}),
		workflow.NewItem(map[string]interface{}{"id": "2", "v": "b"}),
		workflow.NewItem(map[string]interface{}{"id": "3", "v": "c"}),
		// Dataset B starts at index 3:
		workflow.NewItem(map[string]interface{}{"id": "4", "v": "d"}),
		workflow.NewItem(map[string]interface{}{"id": "5", "v": "e"}),
		workflow.NewItem(map[string]interface{}{"id": "6", "v": "f"}),
	}
	for run := 0; run < 20; run++ {
		outs, err := node.Execute(context.Background(), workflow.NodeInput{Items: items}, map[string]interface{}{
			"key_field": "id",
			"split_at":  3,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		added := outs[0].Items
		removed := outs[1].Items
		if len(added) != 3 || added[0].JSON["id"] != "4" || added[1].JSON["id"] != "5" || added[2].JSON["id"] != "6" {
			t.Fatalf("run %d: non-deterministic added order: %v", run, added)
		}
		if len(removed) != 3 || removed[0].JSON["id"] != "1" || removed[1].JSON["id"] != "2" || removed[2].JSON["id"] != "3" {
			t.Fatalf("run %d: non-deterministic removed order: %v", run, removed)
		}
	}
}
