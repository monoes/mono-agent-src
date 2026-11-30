package mcp

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/workflow"
)

// seedMCPWorkflow saves trigger.manual -> one node and returns its id.
func seedMCPWorkflow(t *testing.T, s *Server, nodeType, config string, active bool) string {
	t.Helper()
	rt, err := s.runtime()
	if err != nil {
		t.Fatal(err)
	}
	id := "wf-" + strings.ReplaceAll(nodeType, ".", "-")
	doc := `{"id":"` + id + `","name":"` + id + `","nodes":[` +
		`{"id":"` + id + `-t","type":"trigger.manual","name":"Start"},` +
		`{"id":"` + id + `-n","type":"` + nodeType + `","name":"Step","config":` + config + `}],` +
		`"connections":[{"id":"` + id + `-c","source":"` + id + `-t","target":"` + id + `-n"}]}`
	wf, err := parseWorkflowBytes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	wf.ProfileID = testProfile
	ctx := context.Background()
	if err := rt.store.CreateWorkflow(ctx, &wf); err != nil {
		t.Fatal(err)
	}
	if err := rt.store.SaveWorkflowNodes(ctx, wf.ID, wf.Nodes); err != nil {
		t.Fatal(err)
	}
	if err := rt.store.SaveWorkflowConnections(ctx, wf.ID, wf.Connections); err != nil {
		t.Fatal(err)
	}
	if active {
		if err := rt.store.SetWorkflowActive(workflow.WithApproval(ctx), wf.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	return wf.ID
}

// dry_run checks an inactive draft and starts nothing; running it says what to do instead.
func TestWorkflowRunDryRunAndInactiveDraft(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.set", `{}`, false)

	text, err := callNamed(t, s, "workflow_run", map[string]interface{}{"id": id, "dry_run": true})
	if err != nil || !strings.Contains(text, `"DRY_RUN"`) || !strings.Contains(text, `"plan"`) || !strings.Contains(text, id+"-n") {
		t.Fatalf("dry_run: %v\n%s", err, text)
	}
	_, err = callNamed(t, s, "workflow_run", map[string]interface{}{"id": id})
	if err == nil || !strings.Contains(err.Error(), "dry_run: true") || !strings.Contains(err.Error(), "workflow activate "+id) {
		t.Fatalf("running a draft: %v", err)
	}
	var runs int
	if err := s.rt.db.DB.QueryRow(`SELECT COUNT(*) FROM workflow_executions`).Scan(&runs); err != nil || runs != 0 {
		t.Fatalf("%d executions (%v)", runs, err)
	}
}

// detach returns at once with a run left for the daemon, which no engine of
// this server takes; a browser workflow is not handed over.
func TestWorkflowRunDetach(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	testhome.SetHome(t, t.TempDir()) // no daemon heartbeat
	id := seedMCPWorkflow(t, s, "core.set", `{}`, true)
	text, err := callNamed(t, s, "workflow_run", map[string]interface{}{"id": id, "detach": true})
	if err != nil || !strings.Contains(text, `"daemon_running": false`) || !strings.Contains(text, `"QUEUED"`) {
		t.Fatalf("detach: %v\n%s", err, text)
	}
	time.Sleep(3500 * time.Millisecond) // past the resume loop's first tick
	var status string
	var pid int
	if err := s.rt.db.DB.QueryRow(`SELECT status, COALESCE(pid,0) FROM workflow_executions WHERE workflow_id=?`, id).Scan(&status, &pid); err != nil {
		t.Fatal(err)
	}
	if status != "QUEUED" || pid != 0 {
		t.Fatalf("the detached run is %s, pid %d: want it left for the daemon", status, pid)
	}

	for _, nodeType := range []string{"browser.jev", "gemini.generate_text"} {
		browser := seedMCPWorkflow(t, s, nodeType, `{}`, true)
		text, err = callNamed(t, s, "workflow_run", map[string]interface{}{"id": browser, "detach": true})
		if err == nil || !strings.Contains(err.Error(), "uses no browser") {
			t.Fatalf("detaching %s: %v\n%s", nodeType, err, text)
		}
	}
}

// notifications/cancelled ends a workflow_run's wait: no response for it, and
// the server goes on serving.
func TestCancelledNotificationEndsTheWait(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	id := seedMCPWorkflow(t, s, "core.wait", `{"duration":40}`, true)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- s.Serve(context.Background(), inR, outW); outW.Close() }()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	send := func(line string) {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	send(callToolReq(7, "workflow_run", map[string]interface{}{"id": id, "timeout_seconds": 50}))
	rt, err := s.runtime()
	if err != nil {
		t.Fatal(err)
	}
	running := func() (n int) {
		_ = rt.db.DB.QueryRow(`SELECT COUNT(*) FROM workflow_executions WHERE workflow_id=? AND status='RUNNING'`, id).Scan(&n)
		return n
	}
	for deadline := time.Now().Add(10 * time.Second); running() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
	}
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`)
	send(request(8, "ping", nil))
	select {
	case line := <-lines:
		if !strings.Contains(line, `"id":8`) {
			t.Fatalf("response = %s, want only the ping's", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no response to the ping")
	}
	if running() != 1 {
		t.Error("cancelling the call must leave the run going")
	}
	start := time.Now()
	inW.Close()
	for line := range lines {
		t.Errorf("a response to the cancelled call: %s", line)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	// Uncancelled, the wait holds the server open for the whole post-EOF grace.
	if took := time.Since(start); took >= postEOFGrace {
		t.Errorf("Serve took %s after EOF: the wait was not ended", took)
	}
}
