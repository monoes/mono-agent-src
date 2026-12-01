package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/missionpursuit/verifier"
	"github.com/monoes/mono-agent/internal/missionpursuit/verifier/sdconfine"
)

// The sandbox a mission verifier's acceptance commands run in (issue #1819: the app runs them, the verifier's shell is not
// widened, and where no sandbox is available the task waits for the person).
//
// The coder host probes once, in the background when it starts, whether the systemd confiner (sdconfine) can be built on this
// computer, and publishes the answer in host.json. That answer is a HINT only. A turn is a process of its own, so it cannot use
// the host's confiner: a turn whose host says "ok" still builds and self-tests its own confiner, on the first verifier that has
// command criteria, and caches it for the rest of the turn. A forged "ok" therefore changes nothing (the turn's own build and
// self test decide), and a forged "unavailable" can only block a task for the person. A turn with no running host, and any turn
// off Linux, gets no sandbox: the task is blocked for the person and nothing is run.

// The states of the host's probe.
const (
	sandboxProbing     = "probing"
	sandboxOK          = "ok"
	sandboxUnavailable = "unavailable"
)

// acceptanceSandbox is the host's probe in host.json.
type acceptanceSandbox struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// acceptanceScratch is the private folder the probes and the checks make their working areas in.
func acceptanceScratch(cfg *Deps) string {
	return filepath.Join(filepath.Dir(clicore.ExpandPath(cfg.DBPath())), "scratch", "acceptance")
}

// buildConfiner is sdconfine.New with its scratch folder made private; a variable so tests never start a unit.
var buildConfiner = func(ctx context.Context, scratch string) (verifier.Confiner, error) {
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(scratch, 0o700); err != nil {
		return nil, err
	}
	// The program a command names may be installed under the home (go from mise): the confiner shows its folder read-only,
	// never the home itself, its secret folders or the app's database folder (the folder that holds scratch/acceptance).
	home, _ := os.UserHomeDir()
	dbDir := filepath.Dir(filepath.Dir(scratch))
	cctx, cancel := context.WithTimeout(ctx, confinerBuildTimeout)
	defer cancel()
	c, err := sdconfine.New(cctx, sdconfine.Config{ScratchBase: scratch, Home: home, Protect: []string{dbDir}, GoModCache: sdconfine.UserGoModCache(os.Getenv, home),
		GoModCacheWithheld: sdconfine.PrivateModules(os.Getenv, home)})
	if err != nil {
		if ctx.Err() == nil && cctx.Err() != nil {
			// A slow computer now, not an answer about this one: the caller tries again later.
			return nil, fmt.Errorf("building the sandbox took longer than %s: %w (%v)", confinerBuildTimeout, context.DeadlineExceeded, err)
		}
		return nil, err
	}
	return c, nil
}

// confinerBuildTimeout bounds one build and self test of the confiner.
const confinerBuildTimeout = 2 * time.Minute

// hostSandboxProbe is the host's one probe and its answer.
type hostSandboxProbe struct {
	mu  sync.Mutex
	cur acceptanceSandbox
}

// startAcceptanceProbe starts the host's probe in the background (off Linux it answers at once).
func startAcceptanceProbe(ctx context.Context, scratch string, logf func(string, ...any)) *hostSandboxProbe {
	p := &hostSandboxProbe{cur: acceptanceSandbox{State: sandboxProbing}}
	if runtime.GOOS != "linux" {
		p.cur = acceptanceSandbox{State: sandboxUnavailable, Reason: "project commands are only confined on Linux"}
		return p
	}
	build, retry := buildConfiner, probeRetry // read once here: a probe that outlives its caller never reads the seams again
	go func() {
		// The probe runs the canaries a check runs before its commands (SelfTest), so it says ok only where a check can run.
		// A failure is probed again every probeRetry: a self test that failed once (a slow or busy computer) does not take
		// the checks away until the host restarts.
		for {
			next := acceptanceSandbox{State: sandboxOK}
			conf, err := build(ctx, scratch)
			if err == nil {
				err = conf.SelfTest(ctx)
			}
			if err != nil {
				next = acceptanceSandbox{State: sandboxUnavailable, Reason: boundReason(err.Error())}
				logf("coder host: no sandbox for mission acceptance commands: %s", next.Reason)
			}
			p.mu.Lock()
			p.cur = next
			p.mu.Unlock()
			if err == nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
		}
	}()
	return p
}

// probeRetry is how long the host waits before probing a sandbox that failed again; a variable for tests.
var probeRetry = 10 * time.Minute

func (p *hostSandboxProbe) status() *acceptanceSandbox {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.cur
	return &s
}

func boundReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// sameSandbox says whether two published probes say the same.
func sameSandbox(a, b *acceptanceSandbox) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// withAcceptanceChecks gives a mission run the turn's sandbox for acceptance commands (nil run: no mission).
func withAcceptanceChecks(m *dynorg.MissionRun, cfg *Deps) *dynorg.MissionRun {
	if m != nil {
		m.Checks = turnAcceptanceChecks(cfg)
	}
	return m
}

// hostSandboxHint reads the running host's probe; running false: no host runs.
func hostSandboxHint(cfg *Deps) (h acceptanceSandbox, running bool) {
	if !hostRunning(cfg) {
		return acceptanceSandbox{}, false
	}
	info, ok := readHostInfo(cfg)
	if !ok || info.Acceptance == nil {
		return acceptanceSandbox{State: sandboxProbing}, true // no answer yet: the turn's own build decides
	}
	return *info.Acceptance, true
}

// turnAcceptanceChecks is the turn's dynorg.AcceptanceRunner: nil off Linux (the task is then blocked for the person).
func turnAcceptanceChecks(cfg *Deps) dynorg.AcceptanceRunner {
	if runtime.GOOS != "linux" {
		return nil
	}
	return &turnChecks{hint: func() (acceptanceSandbox, bool) { return hostSandboxHint(cfg) }, scratch: acceptanceScratch(cfg), build: buildConfiner}
}

// turnChecks builds the turn's confiner on first use and caches it, or the reason it could not be built. A build that
// timed out is not cached: it is an attempt that may pass later (dynorg.ErrChecksRetry), and the next check builds again.
type turnChecks struct {
	hint    func() (acceptanceSandbox, bool)
	scratch string
	build   func(ctx context.Context, scratch string) (verifier.Confiner, error)

	mu    sync.Mutex
	built bool
	k     *verifier.Checker
	err   error
	runMu sync.Mutex // one check at a time: the checker refuses a second (ErrBusy)
}

func (t *turnChecks) Unavailable(ctx context.Context) error {
	h, running := t.hint()
	switch {
	case !running:
		return errors.New("no coder host is running, so this turn has no sandbox for project commands")
	case h.State == sandboxUnavailable:
		return fmt.Errorf("the coder host found no sandbox for project commands: %s", h.Reason)
	}
	_, err := t.checker(ctx)
	return err
}

func (t *turnChecks) checker(ctx context.Context) (*verifier.Checker, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.built {
		conf, err := t.build(ctx, t.scratch)
		if err != nil && ctx.Err() != nil {
			return nil, err // cancelled: not an answer about this computer, so it is not cached
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %s", dynorg.ErrChecksRetry, boundReason(err.Error()))
		}
		t.built = true
		if err != nil {
			t.err = fmt.Errorf("no sandbox for project commands here: %s", boundReason(err.Error()))
		} else if t.k, err = verifier.NewMachine(verifier.MachineConfig{ScratchBase: t.scratch, Confiner: conf, ProgramPath: os.Getenv("PATH")}); err != nil {
			t.err = err
		}
	}
	return t.k, t.err
}

// shellSyntaxNote is the result of a command that is not run because it needs a shell.
const shellSyntaxNote = "not run: it uses shell syntax (a pipe, &&, ;, a redirection, $, a glob or backquotes), and the app runs commands without a shell"

func (t *turnChecks) Run(ctx context.Context, root string, cmds []string) ([]dynorg.CheckResult, error) {
	k, err := t.checker(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dynorg.CheckResult, len(cmds))
	var crit []verifier.Criterion
	at := map[string]int{}
	for i, c := range cmds {
		out[i].Command = c
		if _, err := verifier.SplitArgv(c); err != nil {
			out[i].Result, out[i].Detail = "not-run", shellSyntaxNote
			continue
		}
		id := fmt.Sprintf("c%d", i+1)
		at[id] = i
		crit = append(crit, verifier.Criterion{ID: id, Kind: "command", Spec: c})
	}
	if len(crit) == 0 {
		return out, nil
	}
	t.runMu.Lock()
	res, err := k.RunMachine(ctx, root, crit)
	t.runMu.Unlock()
	if err != nil {
		return nil, err
	}
	switch {
	case res.Outcome == verifier.OutcomeStale, res.Outcome == verifier.OutcomeCannotCheck && res.Reason == verifier.ReasonNoConfinement:
		// The work changed while it was copied (a writer was busy), or the confinement's self test failed this time: an
		// attempt that may pass later, not a block for the person.
		return nil, fmt.Errorf("%w: %s", dynorg.ErrChecksRetry, res.Message())
	case res.Outcome == verifier.OutcomeCannotCheck, res.Outcome == verifier.OutcomeAbandoned:
		return nil, fmt.Errorf("the commands were not run in the sandbox: %s", res.Message())
	}
	for _, c := range res.Criteria {
		i, ok := at[c.ID]
		if !ok {
			continue
		}
		out[i].Result, out[i].ExitCode, out[i].Detail = c.Result, c.ExitCode, c.Detail
		out[i].Output = strings.TrimSpace(strings.TrimSpace(c.Stdout) + "\n" + strings.TrimSpace(c.Stderr))
	}
	return out, nil
}
