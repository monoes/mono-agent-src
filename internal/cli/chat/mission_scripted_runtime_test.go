package chat

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	taskcli "github.com/monoes/mono-agent/internal/cli/task"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/storage"
)

// A scripted runtime: the test binary itself stands in for monomind when scriptedRuntimeEnv names a folder (TestMain
// hands over to runScriptedRuntime before any test runs). It is the only fake of the mission end-to-end test. The app
// starts it exactly as it starts the real runner, with the real arguments, the real tools file and the real stdio
// bridge, and it answers the way a model would: the lead calls only the tools its tools file lists, a worker records
// its evidence with the same `task artifact` command a worker's shell runs, and a verifier records its verdict with
// the mission_verdict tool it was given. Every reply is fixed by the script; nothing here reaches a model or the network.

const (
	scriptedRuntimeEnv = "CHAT_SCRIPTED_RUNTIME" // the script's folder
	scriptedDBEnv      = "CHAT_SCRIPTED_DB"      // the database a worker's `task` command opens
	scriptedFailMark   = "FAILS-ONCE"            // an acceptance with this word fails its first verification
	scriptedLeadCost   = 0.02
	scriptedWorkerCost = 0.01
	scriptedVerifyCost = 0.003
)

var (
	scriptedVerifyRE = regexp.MustCompile(`verifying task #(\d+)`)
	scriptedTaskRE   = regexp.MustCompile(`doing task #(\d+)`)
)

// writeScriptedRuntime makes the scripted runtime the monomind of the test: a wrapper that runs this test binary with
// the script's folder and the database named. plan is what the lead plans when it has no mission yet.
func writeScriptedRuntime(t *testing.T, dbPath string, plan any) (bin, dir string) {
	t.Helper()
	skipWithoutShell(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	b, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "monomind")
	// The stand-in reads the same file keyring as the test (runInOwnProcess): the keychain they share.
	script := fmt.Sprintf("#!/bin/sh\n%s='%s' %s='%s' %s='%s' %s='%s' exec '%s' \"$@\"\n", scriptedRuntimeEnv, dir, scriptedDBEnv, dbPath,
		fileKeyringEnv, os.Getenv(fileKeyringEnv), passphraseFileEnv, os.Getenv(passphraseFileEnv), self)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(monomind.EnvOverride, bin)
	return bin, dir
}

// scriptedRuns reads the runs the scripted runtime made, in order: "lead", "worker_N", "verifier_N".
func scriptedRuns(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "runs.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// The keychain. The app signs the record of a worker's process with a key that only opens with the profile's key in
// the keychain, and a worker's `task` command checks it: the test and the stand-in must share one keychain, as the
// app and a real worker do. The test's package mocks the keychain in memory, one per process, so the test runs in a
// process of its own (runInOwnProcess) on the file keyring of its scratch home, which every process of it reads.
const (
	fileKeyringEnv    = "MONOAGENT_ALLOW_FILE_KEYRING"
	passphraseFileEnv = "MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE"
	scriptedChildEnv  = "CHAT_SCRIPTED_E2E_CHILD"
)

// runInOwnProcess runs the calling test again in a new process of this test binary, with the file keyring, and
// reports whether it did: the caller returns then, and its body runs in the child.
func runInOwnProcess(t *testing.T) bool {
	t.Helper()
	if os.Getenv(scriptedChildEnv) == "1" {
		return false
	}
	skipWithoutShell(t)
	pass := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(pass, []byte("scripted end-to-end passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), scriptedChildEnv+"=1", fileKeyringEnv+"=1", passphraseFileEnv+"="+pass)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the test in its own process: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "record: ") {
			t.Log(strings.TrimSpace(line)) // the run's record, for whoever reads the log
		}
	}
	return true
}

// runScriptedRuntime is the stand-in's main: the handshake, the ranking and agent exec.
func runScriptedRuntime() int {
	args := os.Args[1:]
	switch {
	case len(args) > 0 && args[0] == "--version":
		fmt.Println(`{"v":1,"version":"9.0.0","min_caller":"1.0.0","capabilities":["agent-exec","agent-scan","org-json-v1"]}`)
		return 0
	case len(args) > 0 && args[0] == "pick":
		fmt.Println(`{"agents":{"confident":false,"ranked":[]},"skills":{"confident":false,"ranked":[]}}`)
		return 0
	case len(args) > 1 && args[0] == "agent" && args[1] == "exec":
		if err := scriptedExec(args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "scripted runtime:", err)
			if f, ferr := os.OpenFile(filepath.Join(os.Getenv(scriptedRuntimeEnv), "errors.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
				fmt.Fprintln(f, err)
				f.Close()
			}
			return 1
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "unsupported:", strings.Join(args, " "))
	return 2
}

// scriptedTurn is one run of the stand-in: its stream out, the caller's frames in.
type scriptedTurn struct {
	dir   string
	in    *bufio.Reader
	tools map[string]bool
	calls int
}

func scriptedExec(args []string) error {
	files := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--prompt-file", "--system-file", "--tools-file":
			b, err := os.ReadFile(args[i+1])
			if err != nil {
				return err
			}
			files[args[i]] = string(b)
		}
	}
	s := &scriptedTurn{dir: os.Getenv(scriptedRuntimeEnv), in: bufio.NewReaderSize(os.Stdin, 1<<20), tools: toolNames(files["--tools-file"])}
	text := files["--prompt-file"] + "\n" + files["--system-file"]
	s.emit(map[string]any{"v": 1, "type": "start", "runtime": "claude", "cwd": "/w", "pid": os.Getpid(), "access": "full"})
	if m := scriptedVerifyRE.FindStringSubmatch(text); m != nil {
		return s.verifier(m[1], text)
	}
	if m := scriptedTaskRE.FindStringSubmatch(text); m != nil {
		return s.worker(m[1])
	}
	return s.lead()
}

// toolNames reads the names in a tools file (a list of tool specs, or an object that holds one under "tools").
func toolNames(raw string) map[string]bool {
	var list []monomind.ToolSpec
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		var wrapped struct{ Tools []monomind.ToolSpec }
		_ = json.Unmarshal([]byte(raw), &wrapped)
		list = wrapped.Tools
	}
	out := map[string]bool{}
	for _, t := range list {
		out[t.Name] = true
	}
	return out
}

func (s *scriptedTurn) emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func (s *scriptedTurn) logRun(role string) {
	f, err := os.OpenFile(filepath.Join(s.dir, "runs.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, strings.ReplaceAll(role, " ", "_"))
		f.Close()
	}
}

// call makes one caller-tool round trip, as the runner does: the call out, the result in, and the result echoed on
// the stream. A tool the tools file does not list is never called: a model only sees the tools it was given.
func (s *scriptedTurn) call(name string, args any) (string, bool, error) {
	if !s.tools[name] {
		return "", false, fmt.Errorf("%s is not among the tools of this run", name)
	}
	s.calls++
	id := fmt.Sprintf("c%d", s.calls)
	s.emit(map[string]any{"v": 1, "type": "tool_call", "id": id, "name": name, "args": args})
	line, err := s.in.ReadString('\n')
	if err != nil {
		return "", false, fmt.Errorf("reading the result of %s: %w", name, err)
	}
	var frame struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		OK     bool   `json:"ok"`
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &frame); err != nil || frame.Type != "tool_result" || frame.ID != id {
		return "", false, fmt.Errorf("a bad frame for %s: %q", name, line)
	}
	s.emit(map[string]any{"v": 1, "type": "tool_result", "id": id, "ok": frame.OK, "result": map[string]string{"text": frame.Result.Text}})
	return frame.Result.Text, frame.OK, nil
}

func (s *scriptedTurn) end(text string, cost float64) error {
	s.emit(map[string]any{"v": 1, "type": "assistant", "text": text})
	s.emit(map[string]any{"v": 1, "type": "result", "subtype": "success", "is_error": false, "stop_reason": "end_turn", "text": text, "cost_usd": cost})
	s.emit(map[string]any{"v": 1, "type": "done", "exit_code": 0})
	return nil
}

// worker attaches new evidence to its task with the `task artifact` command its shell would run (the task binding the
// conductor put in its environment says who it is), then reports.
func (s *scriptedTurn) worker(task string) error {
	s.logRun("worker " + task)
	n := 0
	if b, err := os.ReadFile(filepath.Join(s.dir, "runs.log")); err == nil {
		n = strings.Count(string(b), "\n")
	}
	if err := scriptedTaskCLI(os.Getenv(scriptedDBEnv), "artifact", task, "--kind", "test", "--ref", "go test ./cmd run "+strconv.Itoa(n)); err != nil {
		return err
	}
	return s.end("Task "+task+" done: go test ./cmd passes.", scriptedWorkerCost)
}

// verifier records one verdict: a fail the first time it checks a task whose acceptance carries scriptedFailMark,
// a pass otherwise.
func (s *scriptedTurn) verifier(task, text string) error {
	s.logRun("verifier " + task)
	pass, note := true, "every criterion met"
	if strings.Contains(text, scriptedFailMark) {
		f, err := os.OpenFile(filepath.Join(s.dir, "failed-"+task), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			pass, note = false, "criterion 1 not met: the output has no version key"
		}
	}
	if _, ok, err := s.call("mission_verdict", map[string]any{"pass": pass, "note": note}); err != nil || !ok {
		return fmt.Errorf("the verdict on task %s was not recorded: %v", task, err)
	}
	return s.end("verdict recorded", scriptedVerifyCost)
}

// scriptedTaskCLI runs `monoagentcli task ARGS...` on the database at path in this process, the way a worker's shell
// runs it (the caller is whoever its environment says) or the operator types it.
func scriptedTaskCLI(path string, args ...string) error {
	d := taskcli.Deps{
		JSONOutput: func() bool { return true },
		ProfileID:  func() string { return "default" },
		OpenDB: func() (*storage.Database, error) {
			db, err := storage.NewDatabase(clicore.ExpandPath(path))
			if err != nil {
				return nil, err
			}
			return db, db.ApplyMigrations()
		},
		NotFound:     func(f string, a ...interface{}) error { return fmt.Errorf(f, a...) },
		InvalidInput: func(f string, a ...interface{}) error { return fmt.Errorf(f, a...) },
		WriteJSON: func(w io.Writer, v any) error {
			return json.NewEncoder(w).Encode(v)
		},
		WithJSONErrors: func(*cobra.Command) {},
		Getenv:         os.Getenv,
		NotOperator:    func() string { return "" },
		AddedBy:        func() string { return "" },
	}
	cmd := taskcli.NewCommand(d)
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	return cmd.Execute()
}
