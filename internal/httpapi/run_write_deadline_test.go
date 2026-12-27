package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/workflow"
)

// TestRunRouteExtendsWriteDeadlineBeyondServerWriteTimeout verifies that
// POST /profiles/{profile}/workflows/{id}/run extends the HTTP connection's
// write deadline past http.Server.WriteTimeout so long waits (up to 600s) do
// not lose their response.
func TestRunRouteExtendsWriteDeadlineBeyondServerWriteTimeout(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServer(t, true)
	s.writeTimeout = 150 * time.Millisecond
	tok := testToken(t, s, "default")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wf := &workflow.Workflow{
		ProfileID: "default",
		ID:        "wf-slow",
		Name:      "slow",
		IsActive:  true,
		Nodes: []workflow.WorkflowNode{
			{ID: "t", Type: "trigger.manual", Name: "Start"},
			{ID: "c", Type: "core.code", Name: "Sleep", Config: map[string]interface{}{
				"code": `const until = Date.now() + 450; while (Date.now() < until) {} return [{ json: { ok: true } }];`,
			}},
		},
		Connections: []workflow.WorkflowConnection{
			{SourceNodeID: "t", SourceHandle: "main", TargetNodeID: "c", TargetHandle: "main"},
		},
	}
	if err := s.rt.store.CreateWorkflow(workflow.WithApproval(ctx), wf); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvDone := make(chan error, 1)
	go func() { srvDone <- s.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		<-srvDone
	})

	req, err := http.NewRequest(http.MethodPost,
		"http://"+ln.Addr().String()+"/profiles/default/workflows/wf-slow/run",
		bytes.NewReader([]byte(`{"timeout_seconds": 5}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")

	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("POST /run failed (write deadline not extended?): %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		ExecutionID string `json:"execution_id"`
		Status      string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "SUCCESS" || body.ExecutionID == "" {
		t.Errorf("response = %+v, want SUCCESS with execution_id", body)
	}
}
