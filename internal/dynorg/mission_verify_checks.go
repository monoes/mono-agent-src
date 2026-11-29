package dynorg

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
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

var (
	backticked = regexp.MustCompile("`([^`\n]+)`")
	// bareProgram is a program named by itself, not by a path into the project.
	bareProgram = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_+.-]*$`)
)

// acceptanceCommands are the commands in backticks of an acceptance text: a span of two or more
// words whose first is a bare program name (`go test ./...`, `npm test`). A single word (a file,
// a test name) is not a command. Duplicates are dropped; at most maxAcceptanceCommands.
func acceptanceCommands(acceptance string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range backticked.FindAllStringSubmatch(acceptance, -1) {
		cmd := strings.Join(strings.Fields(m[1]), " ")
		f := strings.Fields(cmd)
		if len(f) < 2 || !bareProgram.MatchString(f[0]) || strings.Contains(f[0], "..") || seen[cmd] {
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
	if why == nil {
		return nil
	}
	return c.blockForPerson(ctx, mc, sid, t.ID, why)
}

// blockForPerson blocks the task for the person because its commands cannot be run confined.
func (c *Conductor) blockForPerson(ctx context.Context, mc *MissionRun, sid, taskID int64, why error) error {
	note := fmt.Sprintf("the acceptance commands of this task cannot be run in a sandbox here (%s), so the app ran none of them and no verifier judges it: the person checks it",
		boundText(why.Error(), 300))
	if _, err := mc.Store.BlockSessionTask(ctx, mc.ProfileID, sid, taskID, note, missionActor()); err != nil {
		return err
	}
	c.notice("mission.verify", fmt.Sprintf("Task #%d waits for you: %s.", taskID, note), chatevents.SeverityWarning)
	return fmt.Errorf("task #%d is blocked for the person: %s", taskID, note)
}

// verifierChecks runs the acceptance commands of a verifier's task before its first run and
// returns the prompt with their results. ok false: the sandbox failed, the task was blocked for
// the person (unless the run was stopped meanwhile), and the verifier must not run.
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
		if ctx.Err() == nil {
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
			fmt.Fprintf(&body, "   detail: %s\n", boundText(oneLine(d), 300))
		}
		if o := strings.TrimSpace(r.Output); o != "" {
			body.WriteString("   output:\n" + boundText(o, maxCheckOutput) + "\n")
		} else {
			body.WriteString("   output: (none)\n")
		}
	}
	return "\n## What the app ran\n\nThe app ran these acceptance commands in a sandboxed throwaway copy of the work. " + f.preface() + f.wrap(body.String())
}
