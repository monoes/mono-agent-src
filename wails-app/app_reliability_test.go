//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// TestConfirmCloseDialogHonorsOSAnswers exercises the real confirmCloseDialog
// (not a stub of confirmCloseDialog) so argument-order regressions into
// dialogConfirmed are caught on every OS.
func TestConfirmCloseDialogHonorsOSAnswers(t *testing.T) {
	oldRun, oldOS := dialogRun, dialogGOOS
	t.Cleanup(func() { dialogRun, dialogGOOS = oldRun, oldOS })

	cases := []struct {
		goos   string
		choice string
		want   bool
	}{
		{"darwin", "Quit", true},
		{"darwin", "Cancel", false},
		{"darwin", "", false},
		{"linux", "Yes", true},
		{"linux", "No", false},
		{"windows", "Yes", true},
		{"windows", "No", false},
	}
	for _, tc := range cases {
		dialogGOOS = tc.goos
		dialogRun = func(context.Context, wailsruntime.MessageDialogOptions) (string, error) {
			return tc.choice, nil
		}
		if got := confirmCloseDialog(context.Background(), "1 run is still in progress."); got != tc.want {
			t.Errorf("confirmCloseDialog(%s, %q) = %v, want %v", tc.goos, tc.choice, got, tc.want)
		}
	}
}

func TestCLIStderrStripsCobraUsageAndHelpHints(t *testing.T) {
	cobraDump := strings.Join([]string{
		`{"level":"warn","msg":"advisory"}`,
		`{"level":"trace","msg":"trace noise"}`,
		`Error: unknown flag: --bogus`,
		`Usage:`,
		`  monoagentcli workflow list [flags]`,
		``,
		`Flags:`,
		`  -h, --help   help for list`,
		``,
		`Run 'monoagentcli workflow list --help' for usage.`,
	}, "\n")
	if got, want := cliStderr([]byte(cobraDump)), "Error: unknown flag: --bogus"; got != want {
		t.Fatalf("cliStderr(cobraDump) = %q, want %q", got, want)
	}

	hintOnly := "missing profile id\nRun 'monoagentcli profile get --help' for usage.\n"
	if got, want := cliStderr([]byte(hintOnly)), "missing profile id"; got != want {
		t.Fatalf("cliStderr(hintOnly) = %q, want %q", got, want)
	}

	// JSON error payloads on stderr (e.g. duplicate_application) must pass through untouched.
	jsonErr := `{"code":"duplicate_application","error":"already tracked"}`
	if got := cliStderr([]byte(jsonErr)); got != jsonErr {
		t.Fatalf("cliStderr(jsonErr) = %q, want %q", got, jsonErr)
	}
}

func TestDecodeCLIOutputHandlesEmptyAndBadJSON(t *testing.T) {
	var target map[string]any
	if err := decodeCLIOutput("monoagentcli status", nil, &target); err == nil || !strings.Contains(err.Error(), "empty output") {
		t.Fatalf("empty output err = %v, want empty output", err)
	}
	if err := decodeCLIOutput("monoagentcli status", []byte("   \n\t "), &target); err == nil || !strings.Contains(err.Error(), "empty output") {
		t.Fatalf("whitespace output err = %v, want empty output", err)
	}
	if err := decodeCLIOutput("monoagentcli status", []byte("not json at all"), &target); err == nil || !strings.Contains(err.Error(), "unexpected output") {
		t.Fatalf("bad JSON err = %v, want unexpected output", err)
	}
	// nil target succeeds even when stdout is empty (void commands).
	if err := decodeCLIOutput("monoagentcli delete", nil, nil); err != nil {
		t.Fatalf("nil result err = %v, want nil", err)
	}
	if err := decodeCLIOutput("monoagentcli status", []byte(`{"ok":true}`), &target); err != nil || target["ok"] != true {
		t.Fatalf("valid JSON = %v, %v", target, err)
	}
}

// TestChatHandleHostRaceAndPreStartStop verifies concurrent setHost/isHost
// and stopAll are race-free under -race, and that a turn stopped before
// launch does not spawn a subprocess.
func TestChatHandleHostRaceAndPreStartStop(t *testing.T) {
	var launched atomic.Int32
	sup := newChatSupervisor(
		func(_ context.Context, _ string, _ []string, _ io.Reader) (chatProcess, error) {
			launched.Add(1)
			return nil, io.EOF
		},
		nil,
		func() (string, error) { return "/nonexistent/cli", nil },
	)

	h, _, err := sup.admitWith("conv-race", "turn-1", "work", false, false)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			h.setHost(i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = h.isHost()
		}
	}()
	wg.Wait()
	sup.release("conv-race", "turn-1")

	// Pre-stopped handle must return without calling launcher.
	h2, _, err := sup.admitWith("conv-prestop", "turn-2", "work", false, false)
	if err != nil {
		t.Fatal(err)
	}
	h2.requestStop()
	if _, err := sup.startTurn(h2, "hello", false, false, nil); err == nil {
		t.Fatal("expected error starting pre-stopped turn")
	}
	if launched.Load() != 0 {
		t.Fatalf("launcher called %d times for pre-stopped turn, want 0", launched.Load())
	}
	sup.release("conv-prestop", "turn-2")
}

// TestStopRunningCmdsDeduplicatesSharedCmd verifies a workflow tracked under
// both workflowID and executionID only gets one process-group kill on shutdown.
func TestStopRunningCmdsDeduplicatesSharedCmd(t *testing.T) {
	sent := recordGroupKill(t)
	cmd := exec.Command("sleep", "30")
	setChatProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = waitChatProcess(cmd)
		close(done)
	}()

	a := &App{
		runningCmds: map[string]*exec.Cmd{
			"wf-1":   cmd,
			"exec-1": cmd,
		},
	}
	a.stopRunningCmds()
	<-done
	if got := sent(); len(got) != 1 {
		t.Fatalf("groupKill called %d times (%v), want 1 deduplicated signal", len(got), got)
	}
}

// TestRunNodeUntracksProcessGroupOnStartFailure ensures a failed cmd.Start
// does not leak an entry in chatGroupReaped or runningCmds.
func TestRunNodeUntracksProcessGroupOnStartFailure(t *testing.T) {
	t.Setenv("MONOAGENTCLI_BIN", filepath.Join(t.TempDir(), "does-not-exist"))
	a := &App{}
	a.selectForTest("work")
	before := countReapedEntries()
	res := a.RunNode(NodeRunRequest{NodeType: "core.set", Config: map[string]any{}})
	if res.Error == "" {
		t.Fatal("expected start failure error")
	}
	if after := countReapedEntries(); after != before {
		t.Fatalf("chatGroupReaped leaked %d entries on failed Start", after-before)
	}
	a.runningMu.Lock()
	remaining := len(a.runningCmds)
	a.runningMu.Unlock()
	if remaining != 0 {
		t.Fatalf("runningCmds leaked %d entries", remaining)
	}
}

func countReapedEntries() int {
	n := 0
	chatGroupReaped.Range(func(_, _ any) bool {
		n++
		return true
	})
	return n
}

func TestReadDocumentBoundedRejectsNonRegularAndOversized(t *testing.T) {
	dir := t.TempDir()
	if _, err := readDocumentBounded(dir, 1024); err == nil || !strings.Contains(err.Error(), "non-regular") {
		t.Fatalf("directory read err = %v, want non-regular error", err)
	}
	f := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(f, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readDocumentBounded(f, 1024); err != nil || string(got) != "hello world" {
		t.Fatalf("valid read = %q, %v", got, err)
	}
	if _, err := readDocumentBounded(f, 5); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized read err = %v, want too large", err)
	}
}

func TestFolderSyncerCancelsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ran atomic.Int32
	s := newFolderSyncer(ctx, func(context.Context) {
		ran.Add(1)
	})
	s.trigger()
	time.Sleep(30 * time.Millisecond)
	if ran.Load() != 0 {
		t.Fatalf("cancelled folderSyncer ran %d times, want 0", ran.Load())
	}
}

func TestBackgroundUpdateCheckRespectsContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{ctx: ctx}
	done := make(chan struct{})
	go func() {
		a.backgroundUpdateCheck()
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("backgroundUpdateCheck did not exit promptly when ctx was cancelled")
	}
}

// TestNilContextCLIBindingsDoNotPanic verifies bindings that build timeouts
// from App.ctx work safely when App.ctx is nil (e.g. before startup or in tests).
func TestNilContextCLIBindingsDoNotPanic(t *testing.T) {
	t.Setenv("MONOAGENTCLI_BIN", fakeCLI(t, `echo '{"id":"w1","inputs":[]}'`))
	a := &App{} // a.ctx intentionally nil
	a.selectForTest("work")
	raw := a.GetWorkflowTriggerInputs("w1")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("GetWorkflowTriggerInputs returned invalid JSON %q: %v", raw, err)
	}
	if parsed["id"] != "w1" {
		t.Fatalf("parsed = %v, want id=w1", parsed)
	}
}
