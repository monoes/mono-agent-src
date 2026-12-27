package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestConcurrentWorkflowConnectPreservesAllEdges(t *testing.T) {
	s := newTestServer(t)
	rt, err := s.runtime()
	if err != nil {
		t.Fatal(err)
	}
	ctx := withProfile(context.Background(), "default")
	wf := &workflow.Workflow{
		ID:        "wf-conc",
		Name:      "Concurrent Connect",
		ProfileID: "default",
		Nodes: []workflow.WorkflowNode{
			{ID: "src", WorkflowID: "wf-conc", Type: "trigger.manual", Name: "Start"},
		},
	}
	const n = 8
	for i := 0; i < n; i++ {
		wf.Nodes = append(wf.Nodes, workflow.WorkflowNode{
			ID:         fmt.Sprintf("dst-%d", i),
			WorkflowID: "wf-conc",
			Type:       "core.no_op",
			Name:       fmt.Sprintf("Step %d", i),
		})
	}
	if err := rt.store.CreateWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			args, _ := json.Marshal(map[string]string{
				"workflow_id": "wf-conc",
				"from":        "src",
				"to":          fmt.Sprintf("dst-%d", i),
			})
			if _, err := toolWorkflowConnect(ctx, s, args); err != nil {
				errs <- fmt.Errorf("connect %d: %w", i, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	got, err := rt.store.GetWorkflow(ctx, "wf-conc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Connections) != n {
		t.Fatalf("stored %d connections, want %d", len(got.Connections), n)
	}
}
