package control

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestRemoveDuplicatesPassesThroughMissingAndNullKeys(t *testing.T) {
	node := &RemoveDuplicatesNode{}
	in := workflow.NodeInput{
		Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"id": 1, "email": "a@x.com"}),
			workflow.NewItem(map[string]interface{}{"id": 2}), // missing email
			workflow.NewItem(map[string]interface{}{"id": 3, "email": nil}),
			workflow.NewItem(map[string]interface{}{"id": 4, "email": "a@x.com"}),
		},
	}

	for _, keep := range []string{"first", "last"} {
		out, err := node.Execute(context.Background(), in, map[string]interface{}{
			"field": "email",
			"keep":  keep,
		})
		if err != nil {
			t.Fatalf("keep=%s err=%v", keep, err)
		}
		items := out[0].Items
		if len(items) != 3 {
			t.Fatalf("keep=%s len=%d, want 3 (2 unkeyed + 1 keyed): %+v", keep, len(items), items)
		}
		wantFirstID := 1
		if keep == "last" {
			wantFirstID = 4
		}
		if items[0].JSON["id"] != wantFirstID || items[1].JSON["id"] != 2 || items[2].JSON["id"] != 3 {
			t.Fatalf("keep=%s got ids [%v %v %v], want [%d 2 3]", keep, items[0].JSON["id"], items[1].JSON["id"], items[2].JSON["id"], wantFirstID)
		}
	}
}

func TestRemoveDuplicatesFailsWhenNoItemHasField(t *testing.T) {
	node := &RemoveDuplicatesNode{}
	in := workflow.NodeInput{
		Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"id": 1}),
			workflow.NewItem(map[string]interface{}{"id": 2, "email": nil}),
		},
	}
	if _, err := node.Execute(context.Background(), in, map[string]interface{}{"field": "email"}); err == nil {
		t.Fatal("expected error when no item has the deduplication field")
	}
}

func TestRemoveDuplicatesDistinguishesNumberAndString(t *testing.T) {
	node := &RemoveDuplicatesNode{}
	in := workflow.NodeInput{
		Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"code": 1}),
			workflow.NewItem(map[string]interface{}{"code": "1"}),
		},
	}
	out, err := node.Execute(context.Background(), in, map[string]interface{}{"field": "code"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out[0].Items) != 2 {
		t.Fatalf("len=%d, want 2 (1 and \"1\" must stay distinct)", len(out[0].Items))
	}
}
