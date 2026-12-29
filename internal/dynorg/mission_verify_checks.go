package dynorg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/doomsday/finish"
	"github.com/monoes/mono-agent/internal/tasks"
)

// A verifier is read only, and its shell is not widened to commands the lead wrote. So the app
// runs the acceptance commands of the task itself, before the verifier starts: each command in
// backticks, without a shell, in a throwaway copy of the work (the verifier's checkout of the
// executor's branch, else the chat folder), confined by MissionRun.Checks (no network, a time
// limit, an output cap). The results go into the verifier's brief as data. Where no sandbox is
// available nothing is run: the task is blocked for the person, who checks it.

// AcceptanceRunner runs acceptance commands confined.
type AcceptanceRunner interface {
	// Unavailable says why commands cannot be run confined on this computer now; nil when they can.
	Unavailable(ctx context.Context) error
	// Run runs each command, without a shell, in a throwaway copy of root, confined: no network,
	// a time limit and an output cap per command. A command that could not be run is a result
	// ("error"); an error means the confinement itself failed, and the results are not used.
	Run(ctx context.Context, root string, commands []string) ([]CheckResult, error)
}

// CheckResult is what one acceptance command measured.
type CheckResult struct {
	Command  string
	Result   string // pass, fail, error, timeout, oversize, tainted, or not-run (Detail says why, e.g. it uses shell syntax)
	ExitCode int
	Output   string // trimmed stdout and stderr
	Detail   string
}

// maxAcceptanceCommands caps the commands run for one verifier (the goal checker's cap).
const maxAcceptanceCommands = 16

// maxCheckOutput bounds the output of one command in the brief.
const maxCheckOutput = 2000

// errNoSandbox is why nothing is run when no AcceptanceRunner is wired.
var errNoSandbox = errors.New("no sandbox for project commands is set up on this computer")

// ErrChecksRetry marks a failure of the sandbox that may pass later (its build timed out, the work
// changed while it was copied, its self test failed): the verifier's run ends without a verdict and
// counts as one attempt, and the scheduler tries again up to MissionRun.MaxVerifyAttempts.
var ErrChecksRetry = errors.New("the sandbox could not run the commands this time")

var (
	backticked = regexp.MustCompile("`([^`\n]+)`")
	// bareProgram is a program named by itself, not by a path into the project.
	bareProgram = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_+.-]*$`)
)

// onSandboxPath says whether name is a program the sandbox's checker looks up: in the fixed system path (finish.SystemPath),
// then in the absolute folders of the app's PATH, as the checker does (a go from mise, a cargo tool). Whether a program
// found under the home may run is the sandbox's to say: a refusal comes back as the command's result, with the rule it
// broke. A variable for tests.
var onSandboxPath = func(name string) bool {
	path := finish.SystemPath + string(filepath.ListSeparator) + os.Getenv("PATH")
	for _, d := range filepath.SplitList(path) {
		if !filepath.IsAbs(d) || filepath.Clean(d) != d {
			continue // a relative folder would depend on where the app was started; the checker skips it too
		}
		if st, err := os.Stat(filepath.Join(d, name)); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

// acceptanceCommands are the commands in backticks of an acceptance text: a span of two or more
// words whose first is a program the sandbox's checker finds (onSandboxPath) (`go test ./...`, `npm test`). A single word
// (a file, a test name) is not a command, nor is text whose first word names no such program
// (`Sign in`, `hello world`), nor a program inside the work (`./check.sh all`: the sandbox runs only
// programs outside the subject): the verifier judges those by reading. Duplicates are dropped; at most maxAcceptanceCommands.
func acceptanceCommands(acceptance string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range backticked.FindAllStringSubmatch(acceptance, -1) {
		cmd := strings.Join(strings.Fields(m[1]), " ")
		f := strings.Fields(cmd)
		if len(f) < 2 || seen[cmd] || strings.Contains(f[0], "..") {
			continue
		}
		if !bareProgram.MatchString(f[0]) || !onSandboxPath(f[0]) {
			continue
		}
		seen[cmd] = true
		out = append(out, cmd)
		if len(out) == maxAcceptanceCommands {
			break
		}
	}
	return out
}

// checksUnavailable is why the mission cannot run acceptance commands confined now; nil when it can.
func (m *MissionRun) checksUnavailable(ctx context.Context) error {
	if m.Checks == nil {
		return errNoSandbox
	}
	return m.Checks.Unavailable(ctx)
}

// blockIfUncheckable blocks a task in Review for the person when its acceptance names a command
// and no sandbox can run it, and returns why; nil when the verifier may start. Nothing is run.
func (c *Conductor) blockIfUncheckable(ctx context.Context, mc *MissionRun, sid int64, d tasks.SessionTaskDetail) error {
	t := d.Task
	if t.Kind == tasks.KindEpic || t.Status != tasks.StatusReview || t.Blocked || t.Verified || lastHandBackKind(d) == "question" {
		return nil // not verifiable now: verifyPrepare says why
	}
	if len(acceptanceCommands(t.Acceptance)) == 0 {
		return nil
	}
	why := mc.checksUnavailable(ctx)
	if why == nil || errors.Is(why, ErrChecksRetry) {
		return nil // a failure that may pass later is the verifier's run to count (verifierChecks)
	}
	return c.blockForPerson(ctx, mc, sid, t.ID, why)
}

// notifyTaskBlocked surfaces a blocked task with an error-level chat notice and invokes
// MissionRun.OnTaskBlocked when wired so the host can raise a visible person/HIL item immediately.
func (c *Conductor) notifyTaskBlocked(ctx context.Context, mc *MissionRun, sid, taskID int64, note string) {
	c.notice("mission.verify", fmt.Sprintf("Task #%d is blocked and waits for you: %s.", taskID, note), chatevents.SeverityError)
	if mc != nil && mc.OnTaskBlocked != nil {
		mc.OnTaskBlocked(ctx, sid, taskID, note)
	}
}

// blockForPerson blocks the task for the person because its commands cannot be run confined.
func (c *Conductor) blockForPerson(ctx context.Context, mc *MissionRun, sid, taskID int64, why error) error {
	note := fmt.Sprintf("the acceptance commands of this task cannot be run in a sandbox here (%s), so the app ran none of them and no verifier judges it: the person checks it",
		boundText(why.Error(), 300))
	if _, err := mc.Store.BlockSessionTask(ctx, mc.ProfileID, sid, taskID, note, missionActor()); err != nil {
		return err
	}
	c.notifyTaskBlocked(ctx, mc, sid, taskID, note)
	return fmt.Errorf("task #%d is blocked for the person: %s (propose replacing it with rubric/artifact acceptance via %s, or wait for the operator)", taskID, note, ToolMissionTaskDropPropose)
}

// verifierChecks runs the acceptance commands of a verifier's task before its first run and
// returns the prompt with their results. ok false: the sandbox failed and the verifier must not
// run. A failure that may pass later (ErrChecksRetry) leaves the task in Review: the run ends
// without a verdict, which counts as one attempt, and the scheduler starts another up to
// MaxVerifyAttempts. Any other failure blocks the task for the person (unless the run was
// stopped meanwhile).
func (c *Conductor) verifierChecks(ctx context.Context, w *worker, prompt string) (string, bool) {
	mc, err := c.missions()
	if err != nil {
		return prompt, true
	}
	cmds := acceptanceCommands(w.task.task.Acceptance)
	if len(cmds) == 0 {
		return prompt, true
	}
	var res []CheckResult
	if err = mc.checksUnavailable(ctx); err == nil {
		res, err = mc.Checks.Run(ctx, c.workDir(w), cmds)
	}
	if err != nil {
		switch {
		case ctx.Err() != nil:
		case errors.Is(err, ErrChecksRetry):
			note := fmt.Sprintf("the acceptance commands were not run this time (%s); the scheduler tries again", boundText(err.Error(), 300))
			_, _ = mc.Store.SessionComment(context.WithoutCancel(ctx), mc.ProfileID, w.task.session, w.task.task.ID, note, w.task.actor)
			c.notice("mission.verify", fmt.Sprintf("Task #%d: %s.", w.task.task.ID, note), chatevents.SeverityWarning)
		default:
			_ = c.blockForPerson(context.WithoutCancel(ctx), mc, w.task.session, w.task.task.ID, err)
		}
		return prompt, false
	}
	return prompt + checkResultsSection(cmds, res), true
}

// checkResultsSection is the brief's section with what the app ran. Program output is data, so
// it is fenced; a command the runner returned no result for says so.
func checkResultsSection(cmds []string, res []CheckResult) string {
	got := map[string]CheckResult{}
	for _, r := range res {
		got[r.Command] = r
	}
	f := newFence()
	var body strings.Builder
	for i, cmd := range cmds {
		fmt.Fprintf(&body, "%d. command: %s\n", i+1, cmd)
		r, ok := got[cmd]
		if !ok {
			body.WriteString("   result: not run\n")
			continue
		}
		if r.Result == "not-run" {
			body.WriteString("   result: not run\n")
		} else {
			fmt.Fprintf(&body, "   result: %s, exit code %d\n", r.Result, r.ExitCode)
		}
		if d := strings.TrimSpace(r.Detail); d != "" {
			fmt.Fprintf(&body, "   detail: %s\n", boundText(oneLine(d), 600))
		}
		if o := strings.TrimSpace(r.Output); o != "" {
			body.WriteString("   output:\n" + boundText(o, maxCheckOutput) + "\n")
		} else {
			body.WriteString("   output: (none)\n")
		}
	}
	return "\n## What the app ran\n\nThe app ran these acceptance commands in a sandboxed throwaway copy of the work. " + f.preface() + f.wrap(body.String())
}
