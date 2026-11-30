package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type runResultView struct {
	ExecutionID string `json:"execution_id"`
	Ran         bool   `json:"ran"`
	Running     bool   `json:"running"`
	DryRun      bool   `json:"dry_run"`
	Note        string `json:"note"`
	Output      string `json:"output"`
}

// run_workflow answers with the execution id of a run that is still going,
// passes the input on, and dry_run starts nothing.
func TestRunWorkflowReturnsTheExecutionAndTakesInput(t *testing.T) {
	db := newMonoagentTestDB(t)
	seedWorkflowWithNode(t, db, "wf-1", "node-1", `{}`)
	mt := NewMonoagentTools(db.DB, "fake-bin", "default")

	var detached, waited []string
	stubRunDetached(t, func(_ context.Context, _ time.Duration, _ string, args ...string) ([]byte, bool, error) {
		detached = args
		return []byte("log line\nExecution started: exec-42\n"), false, nil
	})
	stubRunSelfExec(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		waited = args
		return []byte("plan"), nil
	})

	// The session gate covers a dry run too.
	if _, err := mt.Execute("run_workflow", `{"workflow_id":"wf-1","dry_run":true}`); err == nil || waited != nil {
		t.Fatalf("a dry run without the runs opt-in: err = %v, argv %v", err, waited)
	}
	mt.SetAllowRuns(true)

	out, err := mt.Execute("run_workflow", `{"workflow_id":"wf-1","confirm":true,"input":{"topic":"a b"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var res runResultView
	mustJSON(t, out, &res)
	if res.ExecutionID != "exec-42" || !res.Running || res.Ran || !strings.Contains(res.Note, "workflow cancel exec-42 --profile default") {
		t.Fatalf("a run still going: %s", out)
	}
	if i := slices.Index(detached, "--input"); i < 0 || detached[i+1] != `{"topic":"a b"}` {
		t.Fatalf("argv %v lacks the input", detached)
	}

	detached = nil
	out, err = mt.Execute("run_workflow", `{"workflow_id":"wf-1","dry_run":true,"confirm":true}`)
	if err != nil {
		t.Fatal(err)
	}
	res = runResultView{}
	mustJSON(t, out, &res)
	if !res.DryRun || res.Ran || res.Output != "plan" || detached != nil || !slices.Contains(waited, "--dry-run") {
		t.Fatalf("dry run: %s (ran %v, waited %v)", out, detached, waited)
	}
}

// The started process is marked as the chat's, outlives the wait and is
// stopped when the turn is.
func TestRunDetachedOutlivesTheWaitAndStopsWithTheTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake monoagentcli is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-cli.sh")
	// Like the CLI, it ends on an interrupt.
	script := "#!/bin/sh\ntrap 'exit 130' INT\necho \"Execution started: e1 caller=$MONOAGENT_AI_CALLER\"\nsleep \"$1\" & wait $!\necho done > \"$2\"\necho finished\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	waitFor := func(p string) bool {
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if exists(p) {
				return true
			}
		}
		return false
	}

	quick := filepath.Join(dir, "quick")
	out, finished, err := runDetached(context.Background(), 10*time.Second, bin, "0", quick)
	if err != nil || !finished || !strings.Contains(string(out), "finished") || !strings.Contains(string(out), "caller=chat") {
		t.Fatalf("a run that ends in time: %q %v %v", out, finished, err)
	}

	slow := filepath.Join(dir, "slow")
	out, finished, err = runDetached(context.Background(), 500*time.Millisecond, bin, "1", slow)
	if err != nil || finished || !strings.Contains(string(out), "Execution started: e1") || exists(slow) {
		t.Fatalf("a run longer than the wait: %q %v %v", out, finished, err)
	}
	if !waitFor(slow) {
		t.Fatal("the run did not go on after the wait")
	}

	stopped := filepath.Join(dir, "stopped")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	if _, _, err := runDetached(ctx, 10*time.Second, bin, "2", stopped); err == nil {
		t.Fatal("a stopped turn returned no error")
	}
	time.Sleep(2500 * time.Millisecond)
	if exists(stopped) {
		t.Fatal("the run of a stopped turn went on")
	}
}
