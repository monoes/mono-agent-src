//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// gui-backend-2: cliCommandContext sets graceful cancel (SIGTERM) + WaitDelay
// so a timed-out CLI whose grandchild inherits stderr returns instead of
// blocking past its deadline.
func TestCLICommandContextReturnsWhenGrandchildHoldsStderr(t *testing.T) {
	origGrace := healthGracePeriod
	healthGracePeriod = 300 * time.Millisecond
	t.Cleanup(func() { healthGracePeriod = origGrace })

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	// Child spawns a background sleep that inherits stderr, then waits.
	cmd := cliCommandContext(ctx, "sh", "-c", "sleep 30 & wait")
	if cmd.Cancel == nil {
		t.Fatal("cliCommandContext did not set cmd.Cancel")
	}
	if cmd.WaitDelay != healthGracePeriod {
		t.Fatalf("cmd.WaitDelay = %v, want %v", cmd.WaitDelay, healthGracePeriod)
	}

	start := time.Now()
	_, err := cmd.Output()
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("cmd.Output blocked for %v past deadline (grandchild held pipe open)", elapsed)
	}
}

// gui-backend-2: DoomsdaySuggestCriteria gives the app context more time than
// the --timeout passed to the CLI so the CLI's own clean timeout lands first.
func TestDoomsdaySuggestCriteriaDeadlineExceedsCLITimeout(t *testing.T) {
	a := newTestApp(t)
	var gotMargin time.Duration
	var gotReqTimeout time.Duration
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			t.Fatal("expected context deadline")
		}
		gotMargin = time.Until(dl) - req.Timeout
		gotReqTimeout = req.Timeout
		return `{"criteria":[{"kind":"rubric","text":"Done"}]}`, nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("Ship v2", "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	if resp.Source != "ai" {
		t.Fatalf("source = %q, want ai", resp.Source)
	}
	if gotReqTimeout != suggestCriteriaTimeout {
		t.Fatalf("req.Timeout = %v, want %v", gotReqTimeout, suggestCriteriaTimeout)
	}
	if gotMargin < suggestCriteriaGrace/2 {
		t.Fatalf("context deadline margin over req.Timeout = %v, want >= %v", gotMargin, suggestCriteriaGrace/2)
	}
}

// gui-backend-3: beforeClose only prompts when active work runs exist (deduped
// by *exec.Cmd), ignoring passive event tails and agent validation.
func TestBeforeClosePromptsOnlyWhenActiveWork(t *testing.T) {
	orig := confirmCloseDialog
	t.Cleanup(func() { confirmCloseDialog = orig })

	prompts := 0
	allowQuit := false
	var lastMsg string
	confirmCloseDialog = func(_ context.Context, msg string) bool {
		prompts++
		lastMsg = msg
		return allowQuit
	}

	a := &App{runningCmds: map[string]*exec.Cmd{}}
	if a.beforeClose(context.Background()) {
		t.Fatal("beforeClose prevented close with no running commands")
	}
	if prompts != 0 {
		t.Fatalf("prompts = %d, want 0", prompts)
	}

	// Passive tails / agent validation should not block closing.
	a.runningCmds["orgevents:acme"] = &exec.Cmd{}
	a.runningCmds[agentValidateKey] = &exec.Cmd{}
	if a.beforeClose(context.Background()) {
		t.Fatal("beforeClose prevented close for passive commands")
	}
	if prompts != 0 {
		t.Fatalf("prompts = %d, want 0", prompts)
	}

	// One workflow tracked under both workflow ID and execution ID counts as 1 run.
	wfCmd := &exec.Cmd{}
	a.runningCmds["wf-1"] = wfCmd
	a.runningCmds["exec-1"] = wfCmd
	if !a.beforeClose(context.Background()) {
		t.Fatal("beforeClose allowed close when user cancelled")
	}
	if prompts != 1 || !strings.Contains(lastMsg, "1 run is still in progress") {
		t.Fatalf("prompts=%d msg=%q", prompts, lastMsg)
	}

	// Second distinct run → plural message; user confirms Quit → allows close.
	a.runningCmds["orgrun:acme"] = &exec.Cmd{}
	allowQuit = true
	if a.beforeClose(context.Background()) {
		t.Fatal("beforeClose prevented close after user confirmed Quit")
	}
	if prompts != 2 || !strings.Contains(lastMsg, "2 runs are still in progress") {
		t.Fatalf("prompts=%d msg=%q", prompts, lastMsg)
	}
}

// gui-backend-3: updater defers auto-quit and returns a restart notice while
// workflow/org runs are active.
func TestAppSelfUpdateDefersQuitWhenWorkActive(t *testing.T) {
	cli := fakeCLI(t, `echo '{"success":true,"new_version":"v9.9.9","restart":"quit"}'`)
	quits := 0
	res := runAppUpdateWithBusy(
		context.Background(), cli, "/opt/MonoAgent/MonoAgent", "v1.2.3",
		func(string) {},
		func() { quits++ },
		func() bool { return true },
	)
	if !res.Success || res.NewVersion != "v9.9.9" {
		t.Fatalf("res = %+v", res)
	}
	if quits != 0 {
		t.Fatalf("quit called %d times while work is active, want 0", quits)
	}
	if res.Notice == "" || !strings.Contains(strings.ToLower(res.Notice), "in progress") {
		t.Fatalf("expected busy notice, got %q", res.Notice)
	}
}

// gui-backend-3: CancelWorkflow sends SIGTERM to the workflow's process group
// rather than immediate SIGKILL.
func TestCancelWorkflowUsesGracefulGroupStop(t *testing.T) {
	sent := recordGroupKill(t)
	_, _ = fakeWorkflowCLI(t)
	a := workflowTestApp(t)

	if err := a.RunWorkflow("w1"); err != nil {
		t.Fatal(err)
	}
	var run *exec.Cmd
	for i := 0; i < 200 && run == nil; i++ {
		a.runningMu.Lock()
		run = a.runningCmds["e-run"]
		a.runningMu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if run == nil {
		t.Fatal("run not tracked by execution id")
	}
	if reapedChan(run) == nil {
		t.Fatal("workflow run was not started in a tracked process group")
	}
	if err := a.CancelWorkflow("e-run"); err != nil {
		t.Fatal(err)
	}
	if got := sent(); len(got) == 0 || got[0] != syscall.SIGTERM {
		t.Fatalf("group signals = %v, want SIGTERM first", got)
	}
}

// gui-backend-4: a workflow run that fails before starting an execution emits
// workflow:complete with the CLI's stderr message in the error field.
func TestRunWorkflowEarlyFailureCarriesStderrError(t *testing.T) {
	origEmit := eventsEmit
	t.Cleanup(func() { eventsEmit = origEmit })

	var mu sync.Mutex
	var completeEvents []map[string]interface{}
	eventsEmit = func(_ context.Context, name string, data ...interface{}) {
		if name == "workflow:complete" && len(data) > 0 {
			if m, ok := data[0].(map[string]interface{}); ok {
				mu.Lock()
				completeEvents = append(completeEvents, m)
				mu.Unlock()
			}
		}
	}

	t.Setenv("MONOAGENTCLI_BIN", fakeCLI(t, `
case "$*" in
  *"workflow get w1"*)
    echo '{"id":"w1","name":"Broken","is_active":true,"nodes":[],"connections":[]}'
    exit 0
    ;;
  *"workflow run w1"*)
    echo '2026/12/27 10:00:00 boot info' >&2
    echo 'Error: unknown node type "bogus.node"' >&2
    exit 1
    ;;
esac
exit 1
`))
	a := workflowTestApp(t)
	a.ctx = context.Background()

	if err := a.RunWorkflow("w1"); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(completeEvents)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(completeEvents) == 0 {
		t.Fatal("workflow:complete was never emitted")
	}
	ev := completeEvents[0]
	if ev["success"] != false {
		t.Fatalf("success = %v, want false", ev["success"])
	}
	if _, hasExec := ev["execution_id"]; hasExec {
		t.Fatalf("unexpected execution_id on pre-start failure: %+v", ev)
	}
	errStr, _ := ev["error"].(string)
	if !strings.Contains(errStr, `unknown node type "bogus.node"`) {
		t.Fatalf("error = %q, want stderr tail", errStr)
	}
}

// gui-backend-5: lineWriter handles lines well over bufio.Scanner's 64 KB
// default limit and delivers the final line (even without a trailing newline)
// after cmd.Wait drains the pipes.
func TestLineWriterHandlesLongLinesAndFinalLine(t *testing.T) {
	var lines []string
	w := &lineWriter{onLine: func(s string) { lines = append(lines, s) }}

	cmd := exec.Command("sh", "-c", `python3 -c 'import sys; sys.stdout.write("x"*200000 + "\nfinal-no-newline")'`)
	cmd.Stdout = w
	cmd.WaitDelay = healthGracePeriod
	if err := cmd.Run(); err != nil {
		t.Fatalf("cmd.Run: %v", err)
	}
	w.Flush()

	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	if len(lines[0]) != 200000 {
		t.Fatalf("line 0 len = %d, want 200000", len(lines[0]))
	}
	if lines[1] != "final-no-newline" {
		t.Fatalf("line 1 = %q, want %q", lines[1], "final-no-newline")
	}
}

// gui-backend-6: reserveRun atomically reserves a key so two concurrent starts
// cannot both pass the check, and releases the reservation on failure.
func TestReserveRunPreventsConcurrentStart(t *testing.T) {
	a := &App{runningCmds: map[string]*exec.Cmd{}}

	bind, release, ok := a.reserveRun("wf-1")
	if !ok {
		t.Fatal("first reserveRun returned ok=false, want true")
	}
	if _, _, ok2 := a.reserveRun("wf-1"); ok2 {
		t.Fatal("second concurrent reserveRun returned ok=true, want false")
	}

	// Binding a real cmd keeps the reservation active; releasing clears it.
	cmd := &exec.Cmd{}
	bind(cmd)
	a.runningMu.Lock()
	got := a.runningCmds["wf-1"]
	a.runningMu.Unlock()
	if got != cmd {
		t.Fatalf("runningCmds[wf-1] = %p, want %p", got, cmd)
	}

	release()
	if _, release2, ok3 := a.reserveRun("wf-1"); !ok3 {
		t.Fatal("reserveRun after release returned ok=false, want true")
	} else {
		release2()
	}
}
