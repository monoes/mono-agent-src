package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/i18n"
	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/workflow"
)

// version/buildDate are set via -ldflags in release builds (see
// .github/workflows/release.yml); empty in a plain `go build`.
var (
	version   = ""
	buildDate = ""
)

// getVersion/getBuildDate resolve version/buildDate lazily via sync.Once
// rather than an unconditional `init()`, which used to shell out to `git
// describe` on EVERY invocation regardless of subcommand — including a bare
// `--help` — costing up to several seconds on a cold cache. monoagentcli is
// spawned as a subprocess repeatedly by the Wails app (each chat message,
// each agent scan, each org observe call), so that fixed per-invocation tax
// was a real, compounding source of UI latency in dev builds. The lookup is
// gone entirely: it ran git in the inherited cwd, so a repository there could
// steer it (its local config) and nothing bounded its time or output. Release
// builds and `make` bake the version in via ldflags; an unstamped build says "dev".
var (
	versionOnce sync.Once
	buildOnce   sync.Once
)

func getVersion() string {
	versionOnce.Do(func() {
		if version != "" {
			return
		}
		version = "dev"
	})
	return version
}

func getBuildDate() string {
	buildOnce.Do(func() {
		if buildDate == "" {
			buildDate = time.Now().UTC().Format("2006-01-02T15:04:05Z")
		}
	})
	return buildDate
}

func main() {
	// Report-then-repanic: files a crash report as a side effect, then
	// re-panics so the process still crashes with the original trace and
	// exit behavior a user would otherwise see — this only observes, it
	// never swallows the panic.
	defer func() {
		if r := recover(); r != nil {
			reportCrash(r, debug.Stack())
			panic(r)
		}
	}()

	if at, err := time.Parse(time.RFC3339, buildDate); err == nil { // a stamped build only: a dev build has no floor
		account.SetBuildFloor(at)
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// agentLogFilter keeps reply tokens out of the log lines of a process that is not the user's own terminal
// (an agent, the chat's runs, a workflow's process, a model's shell inside a coder turn: opgate.Refusal);
// a node's error can hold one. With no database open yet, every candidate is hidden
// (workflow.ReplyRedactor). The verdict is asked when a line is written, since the turn-aware gate is
// registered after the logger starts; once it is registered the answer is kept, so a log line does not
// open the registry again. The flag is read before the verdict is asked, so a kept answer always comes from
// the registered gate. The first ask runs inside the first log write, so while it runs other writers wait
// on the logger's lock (worst case: the registry's own waits, once per process); the "being asked" state
// only keeps a nested line of the ask itself from asking again, it is not deadlock protection. A verdict
// that panics hides the line and every later one (logVerdictHides).
func agentLogFilter() func(string) string {
	redact := workflow.NewReplyRedactor(context.Background(), nil).String
	var state atomic.Int32 // 0 not asked, 1 hide, 2 show, 3 being asked
	return func(line string) string {
		switch state.Load() {
		case 1, 3:
			return redact(line)
		case 2:
			return line
		}
		if !state.CompareAndSwap(0, 3) {
			return redact(line)
		}
		registered := gateRegistered.Load()
		hide, failed := logVerdictHides()
		next := int32(2)
		if hide {
			next = 1
		}
		if !registered && !failed {
			next = 0 // the marker alone has answered: ask again once the gate is registered
		}
		state.Store(next)
		if hide {
			return redact(line)
		}
		return line
	}
}

// logVerdictHides asks the turn-aware verdict for the log filter. A verdict that panics fails closed: the line
// is hidden (failed), and the filter keeps hiding rather than asking again inside every later log write.
func logVerdictHides() (hide, failed bool) {
	defer func() {
		if recover() != nil {
			hide, failed = true, true
		}
	}()
	return opgate.Refusal() != "", false
}

// exitCredFrame is the exit code of a turn whose credential frame was missing or malformed (EX_SOFTWARE).
const exitCredFrame = 70

// run is the command line without the process: it gates args on the monoes.me
// account (account_gate.go), executes them and returns the exit code, so a
// test can call it. Tests that call newRootCmd().Execute() skip the gate by
// design; the engine and the runners judge the account themselves.
func run(args []string, stdout, stderr io.Writer) int {
	// First of all: the coder host's mission token is read from its inherited pipe, which is then
	// closed, before the guard, a probe or any command can start a process.
	// Before even that, a turn launched with peer-credential binding on reads its typed credential frame, and a missing
	// or malformed one ends the process here: no flag, config, account check or database is touched without the
	// credentials the launch promised (coderhost/credframe_fd.go). Without the marker this does nothing.
	if err := coderhost.StashCredFrame(); err != nil {
		fmt.Fprintln(stderr, "monoagentcli: "+err.Error()+"; the turn was not started")
		return exitCredFrame
	}
	coderhost.StashMissionToken()
	// The limits-helper mode of the finishing's criteria (a no-op unless args have its exact shape): after the frame
	// and the token are read, before any command, and never from an init().
	runCriterionLimitsHelper(args)
	if args == nil {
		args = []string{} // cobra reads os.Args for a nil slice
	}
	// Client mode (client_mode.go) comes first: before the logger can open a --log-file, a guard, a
	// gate or a database exists.
	if inClientMode() {
		return runClientModeProcess(args, stdout, stderr)
	}
	// The root logger, before anything can log (see internal/logging).
	logging.SetLineFilter(agentLogFilter())
	logging.Init(chatLogArgs(args), os.Getenv, os.Stderr)

	// Locale must be resolved before newRootCmd() builds the command tree,
	// since cobra Short/Long/Example strings are evaluated once at
	// construction time, before flags are parsed. See internal/i18n and
	// docs/i18n.md.
	i18n.SetLocale(i18n.Detect(args))

	return runLocal(args, stdout, stderr)
}

// runLocal is run from the account guard on: the command against this machine's own state.
func runLocal(args []string, stdout, stderr io.Writer) int {
	// The guard is installed before anything of a command can run, and released after it has returned:
	// Require and CurrentStatus with no guard judge the enforcement date on the clock alone (the
	// clock-guard record is read only through a guard), and every gate site of this binary runs inside
	// a command. It is built before the signals are caught, so that the signals are let go before the
	// guard is released: deferred calls run last in, first out. release (the guard's Close) waits for a
	// refresh grant that monoes.me is still answering, up to the guard's call timeout, because a grant
	// that was sent is never abandoned (A20), and signal.NotifyContext keeps catching the signals
	// until its stop function runs. With the guard released first, a second Ctrl-C during that wait
	// would be swallowed and only SIGKILL would end the process.
	g, release := processGuard()
	defer release()

	// SIGHUP too: a CLI whose terminal or parent goes away must cancel, so
	// commands end what they started (monoes/mono-agent#235).
	ctx, cancel := notifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()

	root := newRunRoot()
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	applyClassification(root)

	// Not for `doomsday stop`: it is open signed out and must never reach monoes.me or the key store, however long it runs.
	if g != nil && !isSignedOutOnlyStop(root, args) {
		defer armLateRefresher(ctx, g)()
	}

	// The older login is adopted before the gate judges (spec D23), or a gated command would be refused first.
	adoptBeforeGate(ctx, args, stderr)

	// The gate comes before anything runs: no first-run check, no database.
	if err := gateCommand(ctx, root, args, g, stderr); err != nil {
		reportGateRefusal(args, err, stdout, stderr)
		return exitCodeFor(err)
	}
	if g != nil && cancelsOnRefusal(invocationClass(root, args)) {
		cancelWhenRefused(g, cancel)
	}
	if err := root.ExecuteContext(ctx); err != nil {
		reportCommandError(args, err, stdout, stderr)
		return exitCodeFor(err)
	}
	return 0
}

// reportCommandError prints a failed command's error on stderr and, when
// --json was passed, as {"error": …, "code": …} on stdout with the same
// exit code: "code" is the failure's class (jsonErrorCode) and an error that
// knows its machine-readable form adds its own fields (login_required, a
// hint, …). A reportedError already printed its JSON result (e.g. `org
// validate` on an invalid org, or withJSONErrors' own {"error"}), so nothing
// is added: stdout stays exactly one document.
func reportCommandError(args []string, err error, stdout, stderr io.Writer) {
	// A --profile that does not resolve reads as itself, without the
	// database-open prefix a command wrapped around it.
	var unresolved profileResolveError
	if errors.As(err, &unresolved) {
		err = unresolved.error
	}
	// A failure the command's own output showed (a human-mode run's
	// summary) is not repeated — unless a wrapper added to it (a hint).
	var shown clicore.Shown
	if !argsWantJSON(args) && errors.As(err, &shown) && shown.Error() == err.Error() {
		return
	}
	fmt.Fprintln(stderr, err)
	var reported reportedError
	if argsWantJSON(args) && !errors.As(err, &reported) {
		body := map[string]any{"error": err.Error()}
		if code := jsonErrorCode(err); code != "" {
			body["code"] = code
		}
		var fields jsonErrorFields
		if errors.As(err, &fields) {
			for k, v := range fields.JSONErrorFields() {
				if k != "error" {
					body[k] = v
				}
			}
		}
		b, _ := json.Marshal(body)
		fmt.Fprintln(stdout, string(b))
	}
}

// globalValueFlags are the root persistent flags that take a separate value
// argument (root.go). Boolean flags are absent on purpose: they never consume
// the next arg.
var globalValueFlags = map[string]bool{
	"--log-file": true, "--db-path": true, "--output-dir": true,
	"--config-dir": true, "--workers": true, "--profile": true, "--lang": true,
	"--log-level": true,
}

// valueFlagName reports whether arg is one of those flags, and returns its
// name when the value is still to come in the next arg ("" for `--flag=value`,
// which carries its own).
func valueFlagName(arg string) (string, bool) {
	if name, _, ok := strings.Cut(arg, "="); ok {
		return "", globalValueFlags[name]
	}
	return arg, globalValueFlags[arg]
}
