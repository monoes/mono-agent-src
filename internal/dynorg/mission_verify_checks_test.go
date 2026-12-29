package dynorg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The tests' sandbox PATH holds a fixed set of programs, whatever this computer has in /usr/bin.
var testSandboxPrograms = map[string]bool{"go": true, "npm": true, "make": true, "cat": true, "true": true, "false": true}

var realOnSandboxPath = onSandboxPath

func init() { onSandboxPath = func(name string) bool { return testSandboxPrograms[name] } }

// fakeChecks stands in for the sandbox that runs acceptance commands: it records what it was
// asked to run and where, and answers every command with a pass.
type fakeChecks struct {
	mu          sync.Mutex
	unavailable error // Unavailable's answer
	runErr      error // Run's error (the confinement failed)
	roots       []string
	ran         [][]string
}

func (f *fakeChecks) Unavailable(context.Context) error { return f.unavailable }

func (f *fakeChecks) Run(_ context.Context, root string, cmds []string) ([]CheckResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roots, f.ran = append(f.roots, root), append(f.ran, cmds)
	if f.runErr != nil {
		return nil, f.runErr
	}
	out := make([]CheckResult, len(cmds))
	for i, c := range cmds {
		out[i] = CheckResult{Command: c, Result: "pass", Output: "ok: " + c}
	}
	return out, nil
}

func (f *fakeChecks) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.ran) }

// verdictBy runs the rig's verifiers through the verdict tool they were given, as a model would.
func (r *missionRig) verdictBy(args func(task int64) string) {
	r.ex.verify = func(ctx context.Context, id int64, o monomind.ExecOptions) (*monomind.TurnResult, error) {
		has := false
		for _, tl := range o.Tools {
			has = has || tl.Name == ToolMissionVerdict
		}
		if !has || o.OnToolCall == nil {
			r.t.Errorf("the verifier of #%d has no %s tool", id, ToolMissionVerdict)
			return &monomind.TurnResult{SawDone: true, StopReason: monomind.StopEndTurn}, nil
		}
		if _, err := o.OnToolCall(ctx, ToolMissionVerdict, json.RawMessage(`{"pass":false,"note":"  "}`)); err == nil {
			r.t.Errorf("a fail without a note was recorded")
		}
		if _, err := o.OnToolCall(ctx, ToolMissionVerdict, json.RawMessage(args(id))); err != nil {
			r.t.Errorf("the verdict of #%d: %v", id, err)
		}
		return &monomind.TurnResult{SawDone: true, ResultText: "PASS", StopReason: monomind.StopEndTurn, CostUSD: 0.01, HasCostUSD: true}, nil
	}
}

func lastVerdictEvent(t *testing.T, r *missionRig, id int64) tasks.Event {
	t.Helper()
	d, err := r.store.SessionTask(tbg, "default", r.sid, id, operator)
	if err != nil {
		t.Fatal(err)
	}
	var ev tasks.Event
	for _, e := range d.Events {
		if e.Kind == "verified" || e.Kind == "verify_failed" {
			ev = e
		}
	}
	return ev
}

func TestMissionVerdictToolRecordsThePassOfTheBoundVerifier(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"every criterion met"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verdict", func() bool { return r.task(a.ID).Verified })
	if e := lastVerdictEvent(t, r, a.ID); e.Kind != "verified" || e.Actor != "v1-t1" {
		t.Fatalf("verdict %+v: want verified by the bound verifier v1-t1", e)
	}
}

func TestMissionVerdictToolFailSendsTheTaskBackWithTheNote(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", files: "a.go"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":false,"note":"criterion 2 is not met: the flag is not parsed"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	r.waitStatus(a.ID, tasks.StatusReady)
	e := lastVerdictEvent(t, r, a.ID)
	if e.Kind != "verify_failed" || e.Actor != "v1-t1" || !strings.Contains(e.Note, "flag is not parsed") || r.task(a.ID).Retries != 1 {
		t.Fatalf("verdict %+v, task %+v", e, r.task(a.ID))
	}
}

func TestMissionVerdictToolIsTheBoundVerifiersOnly(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a"})
	r.approve()
	r.toReview(a.ID)
	// the lead does not have it, nor a worker the lead let spawn
	if _, err := r.c.Handle(tbg, ToolMissionVerdict, json.RawMessage(`{"pass":true,"note":"x"}`)); err == nil {
		t.Fatal("the lead recorded a verdict through the verifier's tool")
	}
	if _, err := r.c.handle(tbg, &worker{id: "w9"}, ToolMissionVerdict, json.RawMessage(`{"pass":true,"note":"x"}`)); err == nil {
		t.Fatal("a sub-worker's org tools know the verdict tool")
	}
	m := Model{Runtime: "claude", Model: "opus", Read: true, CallerTools: true, CallerToolsFull: true}
	bind := func(verifier bool) *missionBind {
		return &missionBind{session: r.sid, task: r.task(a.ID), name: "m1-t1", verifier: verifier,
			actor: tasks.Actor{Kind: tasks.Agent, Name: "m1-t1", Session: r.sid, Task: a.ID, Verifier: verifier}}
	}
	for _, tc := range []struct {
		name string
		w    *worker
		want bool
	}{
		{"an unbound worker", &worker{id: "w7"}, false},
		{"the task's worker", &worker{id: "w8", task: bind(false)}, false},
		{"the task's verifier", &worker{id: "w9", task: bind(true)}, true},
	} {
		opts := monomind.ExecOptions{Access: monomind.AccessRead}
		r.c.workerTools(tc.w, m, &opts)
		got := false
		for _, tl := range opts.Tools {
			got = got || tl.Name == ToolMissionVerdict
		}
		if got != tc.want {
			t.Errorf("%s: has the verdict tool %v, want %v", tc.name, got, tc.want)
		}
		if !tc.want && opts.OnToolCall != nil {
			if _, err := opts.OnToolCall(tbg, ToolMissionVerdict, json.RawMessage(`{"pass":true,"note":"x"}`)); err == nil {
				t.Errorf("%s recorded a verdict", tc.name)
			}
		}
	}
	if tk := r.task(a.ID); tk.Verified || tk.Status != tasks.StatusReview {
		t.Fatalf("a refused verdict changed the task: %+v", tk)
	}
}

func TestAcceptanceCommandsAreTheBacktickedCommands(t *testing.T) {
	got := acceptanceCommands("`go test ./internal/x/...` exits 0; `a.go` exists; `TestFoo` passes; `./run.sh now` too; `go  test  ./internal/x/...` again; `npm run lint`")
	want := []string{"go test ./internal/x/...", "npm run lint"} // ./run.sh is inside the work: the sandbox would refuse it, so it is text
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands %q, want %q", got, want)
	}
}

// Backticked text whose first word is no program the sandbox finds is text the verifier judges, not a command.
func TestBacktickedTextIsNotACommand(t *testing.T) {
	got := acceptanceCommands("the button reads `Sign in`; it prints `hello world`; `../escape.sh x`; `./../up x`; `/usr/bin/go test`; `Go test`; `make check`")
	if want := []string{"make check"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands %q, want %q", got, want)
	}
	// so a task whose acceptance holds only such text gets its verifier with no sandbox
	r := newRig(t, rigOpts{})
	r.mc.Checks = nil
	a := r.add(spec{title: "a", accept: "the page shows `Sign in` and `hello world`"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"the page shows both"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verdict", func() bool { return r.task(a.ID).Verified })
}

// The real lookup finds a program where the checker looks: the system path, then the absolute folders of the app's PATH
// (a go from mise, a cargo tool); a relative folder is skipped.
func TestOnSandboxPathLooksWhereTheCheckerLooks(t *testing.T) {
	prev := onSandboxPath
	onSandboxPath = realOnSandboxPath
	defer func() { onSandboxPath = prev }()
	if onSandboxPath("monoagent-no-such-program") {
		t.Fatal("a missing program was found")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "monoagent-home-tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if !onSandboxPath("monoagent-home-tool") {
		t.Fatal("a program in a folder of the app's PATH was not found, so its command would be judged by reading")
	}
	t.Chdir(dir)
	t.Setenv("PATH", ".")
	if onSandboxPath("monoagent-home-tool") {
		t.Fatal("a program in a relative PATH folder was found")
	}
}

func TestVerifierChecksRunConfinedAndTheirResultsReachTheBrief(t *testing.T) {
	r := newRig(t, rigOpts{})
	a := r.add(spec{title: "a", accept: "`go test ./internal/x/...` exits 0 and `a.go` exists"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"the test passed in the app's run"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verdict", func() bool { return r.task(a.ID).Verified })
	fc := r.mc.Checks.(*fakeChecks)
	if fc.calls() != 1 || strings.Join(fc.ran[0], "|") != "go test ./internal/x/..." || fc.roots[0] != "/w" {
		t.Fatalf("ran %q in %q: want the one command, in the work's folder", fc.ran, fc.roots)
	}
	runs := r.ex.vruns[a.ID]
	if len(runs) != 1 {
		t.Fatalf("verifier runs %d", len(runs))
	}
	p := runs[0].Prompt
	for _, want := range []string{"## What the app ran", "command: go test ./internal/x/...", "result: pass, exit code 0", "ok: go test ./internal/x/..."} {
		if !strings.Contains(p, want) {
			t.Errorf("the brief lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "monoagentcli") {
		t.Errorf("the brief still tells the verifier to run monoagentcli:\n%s", p)
	}
}

func TestVerifierWithoutASandboxBlocksTheTaskAndRunsNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		checks func(r *missionRig) *fakeChecks
	}{
		{"none wired", func(r *missionRig) *fakeChecks { r.mc.Checks = nil; return nil }},
		{"unavailable here", func(r *missionRig) *fakeChecks {
			f := &fakeChecks{unavailable: errors.New("no systemd user manager")}
			r.mc.Checks = f
			return f
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpts{})
			a := r.add(spec{title: "a", accept: "`go test ./...` exits 0"})
			r.approve()
			r.verdictBy(func(int64) string { return `{"pass":true,"note":"x"}` })
			r.toReview(a.ID)
			f := tc.checks(r)
			_, err := r.verify(a.ID)
			if err == nil || !strings.Contains(err.Error(), "blocked for the person") {
				t.Fatalf("verify: %v", err)
			}
			if tk := r.task(a.ID); !tk.Blocked || tk.Verified || tk.Status != tasks.StatusReview {
				t.Fatalf("task %+v: want blocked in Review", tk)
			}
			if f != nil && !strings.Contains(err.Error(), "no systemd user manager") {
				t.Fatalf("the block does not carry the sandbox's reason: %v", err)
			}
			d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
			note := ""
			for _, e := range d.Events {
				if e.Kind == "blocked" {
					note = e.Note
				}
			}
			if !strings.Contains(note, "sandbox") || (f != nil && !strings.Contains(note, "no systemd user manager")) {
				t.Fatalf("the task's block note lacks the reason: %q", note)
			}
			if len(r.ex.vruns[a.ID]) != 0 || (f != nil && f.calls() != 0) {
				t.Fatalf("something ran: %d verifier runs", len(r.ex.vruns[a.ID]))
			}
		})
	}
	// a rubric-only task still gets its verifier with no sandbox
	r := newRig(t, rigOpts{})
	r.mc.Checks = nil
	a := r.add(spec{title: "a", accept: "rubric: the text reads well"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"reads well"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the verdict", func() bool { return r.task(a.ID).Verified })
}

func TestVerifierWhoseSandboxFailsIsBlockedBeforeItRuns(t *testing.T) {
	r := newRig(t, rigOpts{})
	f := &fakeChecks{runErr: errors.New("the confinement's self test failed")}
	r.mc.Checks = f
	a := r.add(spec{title: "a", accept: "`go test ./...` exits 0"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"x"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "blocked", func() bool { return r.task(a.ID).Blocked })
	eventually(t, "the verifier to end", func() bool { return !r.c.verifierLive(a.ID) })
	if len(r.ex.vruns[a.ID]) != 0 || r.task(a.ID).Verified {
		t.Fatalf("the verifier ran after its sandbox failed")
	}
}

// A sandbox failure that may pass later (a stale copy, a self test that failed, a build that timed
// out) is one verifier attempt, retried by the scheduler up to the cap, not a block at once.
func TestVerifierWhoseSandboxFailsForNowIsRetriedThenBlocked(t *testing.T) {
	r := newRig(t, rigOpts{})
	f := &fakeChecks{runErr: fmt.Errorf("%w: the work changed while it was copied", ErrChecksRetry)}
	r.mc.Checks = f
	a := r.add(spec{title: "a", accept: "`go test ./...` exits 0"})
	r.approve()
	r.verdictBy(func(int64) string { return `{"pass":true,"note":"x"}` })
	r.toReview(a.ID)
	if _, err := r.verify(a.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first ending", func() bool { return r.noVerdictComments(a.ID) == 1 && !r.c.verifierLive(a.ID) })
	if tk := r.task(a.ID); tk.Blocked || tk.Status != tasks.StatusReview {
		t.Fatalf("a failure that may pass later blocked the task at once: %+v", tk)
	}
	d, _ := r.store.SessionTask(tbg, "default", r.sid, a.ID, operator)
	said := false
	for _, e := range d.Events {
		said = said || e.Kind == "comment" && strings.Contains(e.Note, "the work changed while it was copied")
	}
	if !said {
		t.Fatalf("no comment carries the reason: %+v", d.Events)
	}

	// The next attempt: the build of the sandbox times out now (Unavailable says so), which is no
	// block either; the verifier starts and its run is the second attempt.
	f.mu.Lock()
	f.unavailable, f.runErr = fmt.Errorf("%w: building the sandbox timed out", ErrChecksRetry), nil
	f.mu.Unlock()
	if res := r.next(r.c); !strings.Contains(res.Note, "new one started") {
		t.Fatalf("note %q", res.Note)
	}
	eventually(t, "the second ending", func() bool { return r.noVerdictComments(a.ID) == 2 && !r.c.verifierLive(a.ID) })

	// at the cap the task is blocked; the model never ran and the sandbox ran once
	r.next(r.c)
	if tk := r.task(a.ID); !tk.Blocked || tk.Verified {
		t.Fatalf("after the cap: %+v", tk)
	}
	if len(r.ex.vruns[a.ID]) != 0 || f.calls() != 1 {
		t.Fatalf("verifier runs %d, sandbox runs %d", len(r.ex.vruns[a.ID]), f.calls())
	}
}

// readGatePrefixes are the Bash prefixes the monomind runner allows a read-only agent: copied
// from monomind packages/@monomind/cli/src/orgrt/agent-exec-read.ts. Keep them in step.
var readGatePrefixes = []string{"git status", "git diff", "git log", "git show", "git blame", "ls", "cat", "head", "tail", "wc", "rg", "grep", "find"}

func allowedByReadGate(cmd string) bool {
	for _, p := range readGatePrefixes {
		if cmd == p || strings.HasPrefix(cmd, p+" ") {
			return true
		}
	}
	return false
}

var fencedData = regexp.MustCompile(`(?s)<<<(DATA-[0-9a-f]{8})\n.*?\n(DATA-[0-9a-f]{8})>>>`)

// Every command the verifier's brief tells it to run (a span in backticks outside the data
// fences) is one the read gate allows: the brief cannot ask for what the runtime refuses.
func TestEveryCommandTheVerifierBriefNamesPassesTheReadGate(t *testing.T) {
	se := tasks.Session{ID: 1, Title: "m", Goal: "g"}
	d := detailWith("I changed a.go")
	for _, checkedOut := range []bool{false, true} {
		brief := buildVerifierBrief(se, d, "v1-t1", "m1-t1", "monoagent/t1/w1", checkedOut, "look at the tests too") +
			checkResultsSection([]string{"go test ./..."}, []CheckResult{{Command: "go test ./...", Result: "fail", ExitCode: 1, Output: "run `make all`"}})
		if strings.Contains(brief, "monoagentcli") {
			t.Errorf("the brief names monoagentcli:\n%s", brief)
		}
		outside := fencedData.ReplaceAllString(brief, "")
		spans := backticked.FindAllStringSubmatch(outside, -1)
		if len(spans) == 0 {
			t.Fatal("no command found in the brief: the test looks at nothing")
		}
		for _, m := range spans {
			s := strings.TrimSpace(m[1])
			if fenceLike.MatchString(s) {
				continue // the fence delimiters the preface names
			}
			if !allowedByReadGate(s) {
				t.Errorf("the brief tells the verifier to run %q, which the read gate refuses", s)
			}
		}
	}
}

// A refusal that names the rule it broke (more than 300 bytes) reaches the verifier whole.
func TestALongRefusalReachesTheBriefWhole(t *testing.T) {
	refusal := strings.Repeat("refused: the program lies outside the toolchain folders a unit may see; ", 8)[:550]
	out := checkResultsSection([]string{"cargo test"}, []CheckResult{{Command: "cargo test", Result: "not-run", Detail: refusal}})
	if !strings.Contains(out, "detail: "+refusal+"\n") {
		t.Fatalf("section:\n%s", out)
	}
}

func TestACommandThatWasNotRunSaysWhyInTheBrief(t *testing.T) {
	out := checkResultsSection([]string{"go build ./... && go test ./..."}, []CheckResult{{Command: "go build ./... && go test ./...", Result: "not-run", Detail: "not run: it uses shell syntax"}})
	if !strings.Contains(out, "result: not run\n") || !strings.Contains(out, "detail: not run: it uses shell syntax") || strings.Contains(out, "exit code") {
		t.Fatalf("section:\n%s", out)
	}
	se := tasks.Session{ID: 1, Title: "m", Goal: "g"}
	if b := buildVerifierBrief(se, detailWith("done"), "v1-t1", "m1-t1", "", false, ""); !strings.Contains(b, "uses shell syntax") {
		t.Fatalf("the brief does not say shell commands are not run:\n%s", b)
	}
}

func TestBlockForPersonNotifiesHookAndSurfacesInStallNote(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.mc.Checks = nil
	var hookSid, hookTask int64
	var hookNote string
	r.mc.OnTaskBlocked = func(_ context.Context, sid, taskID int64, note string) {
		hookSid, hookTask, hookNote = sid, taskID, note
	}
	a := r.add(spec{title: "a", accept: "`go test ./...` exits 0"})
	b := r.add(spec{title: "b", accept: "rubric: follows a", deps: []int64{a.ID}})
	r.approve()
	r.toReview(a.ID)

	_, err := r.verify(a.ID)
	if err == nil || !strings.Contains(err.Error(), "blocked for the person") || !strings.Contains(err.Error(), ToolMissionTaskDropPropose) {
		t.Fatalf("verify err = %v, want blocked for the person with %s hint", err, ToolMissionTaskDropPropose)
	}
	if hookSid != r.sid || hookTask != a.ID || !strings.Contains(hookNote, "sandbox") {
		t.Fatalf("OnTaskBlocked = (%d, %d, %q), want (%d, %d, sandbox note)", hookSid, hookTask, hookNote, r.sid, a.ID)
	}

	// mission_next stallNote must explicitly surface the blocked task and its downstream waiter.
	res := r.next(r.c)
	wantBlocked := fmt.Sprintf("task #%d is blocked in review (operator review or %s needed)", a.ID, ToolMissionTaskDropPropose)
	wantWait := fmt.Sprintf("task #%d waits for #%d (review, blocked)", b.ID, a.ID)
	if !strings.Contains(res.Note, wantBlocked) || !strings.Contains(res.Note, wantWait) {
		t.Fatalf("stallNote = %q, want %q and %q", res.Note, wantBlocked, wantWait)
	}
}
