package org

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/nodes/control"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// engineRig runs a workflow through workflow.RunExecution with the real
// execution store, pausing and resuming it as a daemon does. Its fake
// monomind names every started run run-1, run-2, … and leaves it running.
type engineRig struct {
	t     *testing.T
	ctx   context.Context
	dir   string
	root  string // the profile's project folder
	store *workflow.SQLiteWorkflowStore
	wf    *workflow.Workflow
}

// emitItems emits n items, each with its own task.
type emitItems struct{ n int }

func (e emitItems) Type() string { return "test.emit" }

func (e emitItems) Execute(context.Context, workflow.NodeInput, map[string]interface{}) ([]workflow.NodeOutput, error) {
	items := make([]workflow.Item, e.n)
	for i := range items {
		items[i] = workflow.NewItem(map[string]interface{}{"task": "task-" + strconv.Itoa(i)})
	}
	return []workflow.NodeOutput{{Handle: "main", Items: items}}, nil
}

func newEngineRig(t *testing.T) *engineRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if _, err := db.DB.Exec(`INSERT INTO profiles (id, name, root_dir) VALUES ('default', 'default', ?)
		ON CONFLICT(id) DO UPDATE SET root_dir = excluded.root_dir`, root); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "monomind")
	script := `#!/bin/sh
d='` + dir + `'
if [ "$1" = "--version" ]; then echo '{"v":1,"version":"2.20.0","min_caller":"1.0.0","capabilities":["agent-exec","agent-scan","org-json-v1"]}'; exit 0; fi
case "$2" in
status) cat "$d/status.json" ;;
report) cat "$d/report-$5.json" ;;
run) { printf '%s' "$*" | tr '\n' ' '; echo; } >> "$d/starts"; n=$(($(wc -l < "$d/starts")))
  printf '{"v":1,"name":"sec","status":"running","run":"run-%s"}' "$n" > "$d/status.json" ;;
inbox) echo delivered ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(monomind.EnvOverride, bin)
	monomind.ResetCapabilityCache()
	t.Cleanup(monomind.ResetCapabilityCache)
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db.DB), "default")
	r := &engineRig{t: t, ctx: ctx, dir: dir, root: root, store: workflow.NewSQLiteWorkflowStore(db.DB)}
	r.status("", "never run", "")
	return r
}

func (r *engineRig) status(run, status, closedBy string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, "status.json"), []byte(statusJSON(run, status, closedBy)), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// startLines are the `org run` calls, one line each.
func (r *engineRig) startLines() []string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "starts"))
	s := strings.TrimSpace(string(b))
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// end ends run as closedBy, in org status and in its report.
func (r *engineRig) end(run, status, closedBy string) {
	r.t.Helper()
	r.status(run, status, closedBy)
	body := `{"v":1,"org":"sec","run":"` + run + `","closed_by":"` + closedBy + `"}`
	if err := os.WriteFile(filepath.Join(r.dir, "report-"+run+".json"), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *engineRig) complete(run string) { r.end(run, "stopped", "org-complete") }
func (r *engineRig) crash(run string)    { r.end(run, "crashed", "crash-handler") }
func (r *engineRig) stopByHand(run string) {
	r.end(run, "stopped", "")
}

// completeCurrent ends the last started run as completed.
func (r *engineRig) completeCurrent() { r.complete("run-" + strconv.Itoa(len(r.startLines()))) }

func wfNode(id, typ string, config map[string]interface{}) workflow.WorkflowNode {
	return workflow.WorkflowNode{ID: id, Type: typ, Name: id, Config: config}
}

func orgRunConfig(extra ...interface{}) map[string]interface{} {
	m := map[string]interface{}{"org_name": "sec"}
	for i := 0; i < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	return m
}

var retryTwice = map[string]interface{}{"max_retries": 2, "initial_delay": 0.01}

// flow saves the workflow trigger → nodes, wired by edges "from>to" or
// "from:handle>to".
func (r *engineRig) flow(nodes []workflow.WorkflowNode, edges ...string) {
	r.t.Helper()
	r.wf = &workflow.Workflow{ID: "wf", Name: "wf", ProfileID: "default",
		Nodes: append([]workflow.WorkflowNode{wfNode("t", "trigger.manual", nil)}, nodes...)}
	for i, e := range edges {
		from, to, _ := strings.Cut(e, ">")
		from, handle, ok := strings.Cut(from, ":")
		if !ok {
			handle = "main"
		}
		r.wf.Connections = append(r.wf.Connections, workflow.WorkflowConnection{
			ID: fmt.Sprint("c", i), SourceNodeID: from, SourceHandle: handle, TargetNodeID: to, TargetHandle: "main"})
	}
	db := vault.DBFromContext(r.ctx)
	if _, err := db.Exec(`INSERT INTO workflows (id, name) VALUES ('wf', 'wf')`); err != nil {
		r.t.Fatal(err)
	}
	if err := r.store.CreateExecution(r.ctx, &workflow.WorkflowExecution{
		ID: "exec-1", WorkflowID: "wf", Status: "RUNNING", ProfileID: "default", TriggerType: "trigger.manual"}); err != nil {
		r.t.Fatal(err)
	}
}

// run runs the execution until it next pauses or ends.
func (r *engineRig) run() error {
	r.t.Helper()
	exec, err := r.store.GetExecution(r.ctx, "exec-1")
	if err != nil || exec == nil {
		r.t.Fatalf("execution: %v", err)
	}
	reg := workflow.NewNodeTypeRegistry()
	RegisterAll(reg)
	reg.Register(workflow.LoopNodeType, func() workflow.NodeExecutor { return &control.SplitInBatchesNode{} })
	reg.Register("test.emit", func() workflow.NodeExecutor { return emitItems{n: 2} })
	dag, err := workflow.BuildDAG(r.wf.Nodes, r.wf.Connections)
	if err != nil {
		r.t.Fatal(err)
	}
	return workflow.RunExecution(r.ctx, exec, r.wf, dag, reg, r.store, nil, workflow.NewExpressionEngine(), zerolog.Nop())
}

func (r *engineRig) wantPause(starts int) {
	r.t.Helper()
	if err := r.run(); !errors.Is(err, workflow.ErrExecutionPaused) {
		r.t.Fatalf("want a pause, got err=%v (starts %d)", err, len(r.startLines()))
	}
	if got := len(r.startLines()); got != starts {
		r.t.Fatalf("starts = %d, want %d", got, starts)
	}
}

func (r *engineRig) wantFailure(starts int, parts ...string) {
	r.t.Helper()
	err := r.run()
	if err == nil || errors.Is(err, workflow.ErrExecutionPaused) {
		r.t.Fatalf("want a failure, got err=%v (starts %d)", err, len(r.startLines()))
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			r.t.Fatalf("err = %v, want it to mention %q", err, p)
		}
	}
	if got := len(r.startLines()); got != starts {
		r.t.Fatalf("starts = %d, want %d", got, starts)
	}
}

// finishEachRun completes each started run and resumes until the execution
// ends, and returns how many runs were started.
func (r *engineRig) finishEachRun() int {
	r.t.Helper()
	for i := 0; i < 20; i++ {
		err := r.run()
		if errors.Is(err, workflow.ErrExecutionPaused) {
			r.completeCurrent()
			continue
		}
		if err != nil {
			r.t.Fatalf("run failed: %v (starts %v)", err, r.startLines())
		}
		return len(r.startLines())
	}
	r.t.Fatalf("still paused after 20 resumes (starts %v)", r.startLines())
	return 0
}

// --- retries ---

func oneRun(config map[string]interface{}) func(*engineRig) {
	return func(r *engineRig) { r.flow([]workflow.WorkflowNode{wfNode("o", "org.run", config)}, "t>o") }
}

func TestEngineOrgRunRetryStartsANewRun(t *testing.T) {
	for name, fail := range map[string]func(*engineRig){
		"crashed":                  func(r *engineRig) { r.crash("run-1") },
		"ended by the watchdog":    func(r *engineRig) { r.end("run-1", "stopped", "idle-watchdog") },
		"failed and then replaced": func(r *engineRig) { r.end("run-1", "stopped", "idle-watchdog"); r.complete("run-x") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newEngineRig(t)
			oneRun(orgRunConfig("retry_policy", retryTwice))(r)
			r.wantPause(1)
			fail(r)
			r.wantPause(2)
			r.complete("run-2")
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEngineOrgRunStoppedByHandIsNotRetried(t *testing.T) {
	r := newEngineRig(t)
	oneRun(orgRunConfig("retry_policy", retryTwice))(r)
	r.wantPause(1)
	r.stopByHand("run-1")
	r.wantFailure(1, "without completing")
}

// A killed run has no closed_by either: `org status` shows it stopped, and its
// runtime record still says running. It is retried, unlike a hand stop.
func TestEngineOrgRunRetriesAKilledRun(t *testing.T) {
	r := newEngineRig(t)
	oneRun(orgRunConfig("retry_policy", retryTwice))(r)
	r.wantPause(1)
	dir := filepath.Join(r.root, ".monomind", "orgs", "sec")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(`{"status":"running","pid":2147480000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r.status("run-1", "running", "")
	r.wantPause(2)
}

// A run that failed but has not stopped yet is not joined by the retry.
func TestEngineOrgRunRetryDoesNotJoinTheFailedRun(t *testing.T) {
	r := newEngineRig(t)
	oneRun(orgRunConfig("retry_policy", retryTwice))(r)
	r.wantPause(1)
	r.end("run-1", "running", "idle-watchdog")
	r.wantFailure(1, "has not stopped yet")
}

// max_retries bounds the new runs of one node, across its pauses too.
func TestEngineOrgRunRetriesAreBoundedAcrossResumes(t *testing.T) {
	r := newEngineRig(t)
	oneRun(orgRunConfig("retry_policy", retryTwice))(r)
	for starts := 1; starts <= 3; starts++ {
		r.wantPause(starts)
		r.crash("run-" + strconv.Itoa(starts))
	}
	r.wantFailure(3)
}

// A resume runs every item again: a failed item on_error let pass stays
// failed and is not started again.
func TestEngineOrgRunResumeDoesNotRestartAFailedItem(t *testing.T) {
	r := newEngineRig(t)
	r.flow([]workflow.WorkflowNode{
		wfNode("e", "test.emit", nil),
		wfNode("o", "org.run", orgRunConfig("execute_once_per_item", true, "on_error", "continue")),
	}, "t>e", "e>o")
	r.wantPause(1)
	r.crash("run-1")
	r.wantPause(2)
	r.complete("run-2")
	_ = r.run() // the node ran with one tolerated item failure
	if got := len(r.startLines()); got != 2 {
		t.Fatalf("starts = %d, want 2: %v", got, r.startLines())
	}
}

// --- items and loops ---

func TestEngineOrgRunEachItemGetsItsOwnRun(t *testing.T) {
	r := newEngineRig(t)
	r.flow([]workflow.WorkflowNode{
		wfNode("e", "test.emit", nil),
		wfNode("o", "org.run", orgRunConfig("execute_once_per_item", true, "task", "{{$json.task}}")),
	}, "t>e", "e>o")
	if got := r.finishEachRun(); got != 2 {
		t.Fatalf("starts = %d, want 2: %v", got, r.startLines())
	}
	for i, line := range r.startLines() {
		if !strings.Contains(line, "task-"+strconv.Itoa(i)) {
			t.Errorf("start %d = %q, want task-%d", i, line, i)
		}
	}
}

// Two outer passes over an inner loop whose org.run takes both items of the
// batch: the second pass must not take the first one's runs.
func TestEngineOrgRunNestedLoopsStartEveryPass(t *testing.T) {
	r := newEngineRig(t)
	r.flow([]workflow.WorkflowNode{
		wfNode("e", "test.emit", nil),
		wfNode("outer", workflow.LoopNodeType, map[string]interface{}{"batch_size": 1}),
		wfNode("e2", "test.emit", nil),
		wfNode("inner", workflow.LoopNodeType, map[string]interface{}{"batch_size": 2}),
		wfNode("o", "org.run", orgRunConfig("execute_once_per_item", true)),
	}, "t>e", "e>outer", "outer:loop>e2", "e2>inner", "inner:loop>o", "o>inner", "inner:done>outer")
	if got := r.finishEachRun(); got != 4 {
		t.Fatalf("starts = %d, want 4 (2 outer passes × 2 items): %v", got, r.startLines())
	}
}

// --- exclusive ---

func TestEngineOrgRunExclusiveInALoop(t *testing.T) {
	r := newEngineRig(t)
	r.flow([]workflow.WorkflowNode{
		wfNode("e", "test.emit", nil),
		wfNode("s", workflow.LoopNodeType, map[string]interface{}{"batch_size": 1}),
		wfNode("o", "org.run", orgRunConfig("exclusive", true)),
	}, "t>e", "e>s", "s:loop>o", "o>s")
	r.wantPause(1)
	r.complete("run-1")
	// The operator starts a run before the second iteration.
	r.status("run-external", "running", "")
	r.wantFailure(1, "exclusive")
}

func TestEngineOrgRunExclusiveAfterAnotherNodeOfTheExecution(t *testing.T) {
	for name, first := range map[string]workflow.WorkflowNode{
		"org.run wait:false": wfNode("a", "org.run", orgRunConfig("wait", false)),
		"org.send":           wfNode("a", "org.send", orgRunConfig("message", "hello")),
	} {
		t.Run(name, func(t *testing.T) {
			r := newEngineRig(t)
			r.flow([]workflow.WorkflowNode{first, wfNode("b", "org.run", orgRunConfig("exclusive", true))}, "t>a", "a>b")
			starts := 1
			if first.Type == "org.send" {
				r.status("run-external", "running", "")
				starts = 0
			}
			r.wantFailure(starts, "exclusive")
		})
	}
}
