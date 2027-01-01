package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/agenttokens"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/procbind"
)

// `coder host`: the process that keeps coder sessions going when the app and
// the terminal that started them are gone. One host serves a database; it takes
// the sessions' commands from the database (`coder sessions send|stop|…`), runs
// each turn as a detached `chat --conversation` process, and re-attaches to the
// turns still running when it starts. Stopping the host leaves the turns
// running; see docs/mastermind/plans/2026-10-26-coder-session-host.md.

const hostInfoFile = coderhost.HostInfoFile

// hostInfo is what a running host writes next to its lock.
type hostInfo struct {
	PID       int    `json:"pid"`
	Stamp     string `json:"stamp"`
	Instance  string `json:"instance"`
	StartedAt string `json:"startedAt"`
	// ChildTokens says this host mints a mission child's task token (coder_host_childtoken.go). A host without it
	// (one built earlier) is not one a lead may hand a child session to.
	ChildTokens bool `json:"childTokens,omitempty"`
	// RunGate is the version of the dispatch gate's binding rules this host runs (runGateVersion): a host built before the
	// default-on binding publishes none, and reads an unset setting as OFF at dispatch (see StaleHostReason).
	RunGate int `json:"runGate,omitempty"`
	// DesktopKeeper says this host keeps the desktop grant of an open-ended run (a host built before it cannot).
	DesktopKeeper bool `json:"desktopKeeper,omitempty"`
	// Binding is the peer-credential binding services the host runs, per profile: counts and states only (never a
	// token, hash, generation or key). `coder host status` shows it to the operator and to no one else.
	Binding []coderhost.BindingStatus `json:"binding,omitempty"`
	// Held lists the sessions whose bound turn recovery cannot confirm gone (or whose tokens it cannot end), with the cause, by session.
	// Operator-only in `coder host status`, like Binding.
	Held map[string]string `json:"held,omitempty"`
	// Pursuit is the switch-on state of the pursuit loop (the host flag, the judge pin, the per-wake cap): pins and
	// dollars only. `task session pursuit status` reads it from here.
	Pursuit *coderhost.PursuitHostInfo `json:"pursuit,omitempty"`
	// Acceptance is the host's probe of the sandbox for mission acceptance commands (chat_mission_checks.go): a hint for
	// turns, never a confinement.
	Acceptance *acceptanceSandbox `json:"acceptanceSandbox,omitempty"`
	// Profile is the id of the profile the host was started for (its --profile), whose open-ended runs its gate governs (#1878):
	// `doomsday start` for another profile restarts the host for that one (ForeignHostReason). Empty when the flag names no one
	// profile, and in a host built before.
	Profile string `json:"profile,omitempty"`
}

// hostProfile is the profile the host governs, as an id: the --profile it was started with, resolved as the open-ended gate
// resolves it. "" when it names no one profile.
func hostProfile(cfg *Deps, db *sql.DB) string {
	if cfg.ProfileID == nil {
		return ""
	}
	p := cfg.ProfileID()
	if p == "" || cfg.ResolveProfileID == nil {
		return p
	}
	id, err := cfg.ResolveProfileID(db, p)
	if err != nil {
		return ""
	}
	return id
}

// lockHostProcessAtStart is the host's own access list at the start of `coder host run`. A variable only so a test can
// replace it: nothing in production assigns it.
var lockHostProcessAtStart = procbind.LockSelf

func hostDir(cfg *Deps) string {
	return coderhost.HostDir(clicore.ExpandPath(cfg.DBPath()))
}

// verifierForbidden are the folders no goal check may use as the project (coderhost.DefaultForbidden): the person's home folder
// itself, credential folders under it, system trees, other users' homes and the host's state, which always includes the real
// ~/.monoagent even when the database path points elsewhere.
func verifierForbidden(cfg *Deps) coderhost.ForbiddenFolders {
	home, _ := os.UserHomeDir()
	return coderhost.DefaultForbidden(home, filepath.Dir(clicore.ExpandPath(cfg.DBPath())))
}

func hostLockPath(cfg *Deps) string { return filepath.Join(hostDir(cfg), "host.lock") }

// hostRunning says whether a host holds the lock right now.
func hostRunning(cfg *Deps) bool {
	release, err := daemonhb.LockFile(hostLockPath(cfg))
	if err == nil {
		release()
		return false
	}
	return errors.Is(err, daemonhb.ErrHeld)
}

// HostRunningAt is hostRunning for the database at dbPath that changes nothing: with no lock file there is no host, and
// the file is not created to find out (hostRunning's lock attempt creates it). The doctor row of the open mode reads it.
func HostRunningAt(dbPath string) bool {
	cfg := &Deps{DBPath: func() string { return dbPath }}
	if _, err := os.Stat(hostLockPath(cfg)); err != nil {
		return false
	}
	return hostRunning(cfg)
}

// HostPIDAt is the pid the running host published for the database at dbPath (ok false when it published none).
func HostPIDAt(dbPath string) (int, bool) {
	h, ok := readHostInfo(&Deps{DBPath: func() string { return dbPath }})
	return h.PID, ok && h.PID > 0
}

func readHostInfo(cfg *Deps) (hostInfo, bool) {
	raw, state := coderhost.ReadHostInfoFile(clicore.ExpandPath(cfg.DBPath())) // bounded, plain file only: a pipe cannot hang status or stop
	var h hostInfo
	if state != coderhost.HostInfoOK || json.Unmarshal(raw, &h) != nil {
		return hostInfo{}, false
	}
	if h.Pursuit != nil {
		clean := coderhost.SanitizeHostPursuit(*h.Pursuit)
		h.Pursuit = &clean
	}
	return h, true
}

// hostExecutable is this binary's path. After an in-place upgrade Linux reports
// the replaced file as "<path> (deleted)"; the new one is at <path>.
func hostExecutable() (string, error) {
	exe, err := os.Executable()
	return strings.TrimSuffix(exe, " (deleted)"), err
}

// openHostLog rotates host.log if it has grown past DaemonLogMaxBytes and
// opens it for append.
func openHostLog(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	logPath := filepath.Join(dir, "host.log")
	_, _ = logging.RotateDaemonLog(logPath)
	return os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

// startHostProcess starts `coder host run` detached; a variable so tests do not
// start a real one.
var startHostProcess = func(cfg *Deps) error {
	exe, err := hostExecutable()
	if err != nil {
		return err
	}
	logFile, err := openHostLog(hostDir(cfg))
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := hostCommand(exe, cfg)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := prepareHostStart(cmd); err != nil {
		return err
	}
	return clicore.DetachStart(cmd)
}

// accountHomeDir returns the OS user's home directory from the system user database (never $HOME).
// A variable so tests can replace it deterministically.
var accountHomeDir = account.SystemHome

// isOperatorCaller says whether cfg's caller is the operator's own terminal. A nil cfg or unwired
// OperatorRefusal fails closed (not the operator).
func isOperatorCaller(cfg *Deps) bool {
	if cfg == nil {
		return false
	}
	return clicore.OperatorRefusal(cfg.OperatorRefusal) == ""
}

// hostCommand is the command that runs the detached host. A host started from a session's shell
// must not carry that session's identity, and a host started from a non-operator process takes its
// runner config-location variables from the OS account rather than from its starter (#1899).
func hostCommand(exe string, cfg *Deps) *exec.Cmd {
	cmd := exec.Command(exe, "--db-path", cfg.DBPath(), "--profile", cfg.ProfileID(), "coder", "host", "run")
	cmd.Env = hostProcessEnv(os.Environ(), isOperatorCaller(cfg))
	return cmd
}

// hostProcessEnv is the environment the detached host starts with: a host started from a session's
// shell must not carry that session's identity. When operator is false (the caller is not the
// operator's own terminal), runner config-location variables are taken from the OS account instead
// of the starter's environment (#1899).
func hostProcessEnv(env []string, operator bool) []string {
	out := withoutEnv(env, coderhost.SessionTokenEnv, agenttokens.EnvMissionToken)
	if operator {
		return out
	}
	return hostAccountConfigEnv(out, runtime.GOOS, accountHomeDir)
}

// hostAccountConfigEnv replaces runner config-location variables in env with the OS account's own
// defaults for goos: it strips HOME and the runner config-dir overrides (plus Windows profile
// directory variables on Windows) and, when homeFn returns the OS account's home directory, sets
// the account home variables from it. When homeFn fails or returns "", the stripped variables stay
// absent so the starter's values never reach the host.
func hostAccountConfigEnv(env []string, goos string, homeFn func() (string, error)) []string {
	drop := []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"}
	if goos == "windows" {
		drop = append(drop, "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA")
	}
	out := withoutEnvOS(env, goos, drop...)
	if homeFn == nil {
		return out
	}
	home, err := homeFn()
	if err != nil || home == "" {
		return out
	}
	if goos != "windows" {
		return append(out, "HOME="+home)
	}
	out = append(out, "HOME="+home, "USERPROFILE="+home)
	if len(home) >= 2 && home[1] == ':' {
		out = append(out, "HOMEDRIVE="+home[:2], "HOMEPATH="+home[2:])
	}
	base := strings.TrimRight(home, `\/`)
	return append(out,
		"APPDATA="+base+`\AppData\Roaming`,
		"LOCALAPPDATA="+base+`\AppData\Local`,
	)
}

// EnsureHost is ensureHost for the open-ended mode, which needs the host before its run exists (the host makes the run's process
// group on macOS).
func EnsureHost(cfg *Deps) error { return ensureHost(cfg) }

// ensureHost starts the host when none is running and waits for it to take its lock.
func ensureHost(cfg *Deps) error {
	_, err := ensureHostStarted(cfg)
	return err
}

// ensureHostStarted is ensureHost that also says whether it started a host.
func ensureHostStarted(cfg *Deps) (bool, error) {
	if hostRunning(cfg) {
		return false, nil
	}
	if err := requireCoderEnabled(cfg); err != nil {
		return false, err
	}
	if err := startHostProcess(cfg); err != nil {
		return false, fmt.Errorf("starting the coder host: %w", err)
	}
	for i := 0; i < 60; i++ {
		if hostRunning(cfg) {
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false, fmt.Errorf("the coder host did not start; see %s", filepath.Join(hostDir(cfg), "host.log"))
}

// requireCoderEnabled refuses with the coder-disabled error while coder mode is off: no host starts for it.
func requireCoderEnabled(cfg *Deps) error {
	db, err := cfg.OpenDB()
	if err != nil {
		return err
	}
	defer db.Close()
	s, err := loadCoderSettings(db.DB)
	if err != nil {
		return err
	}
	if !s.Enabled {
		return errCoderDisabled()
	}
	return nil
}

func newCoderHostCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "host",
		Short: "The process that keeps coder sessions running after the app closes",
		Long: "The coder host runs the turns of coder sessions as detached processes and takes commands for them " +
			"from the database (`coder sessions send`, `stop`, `pause`, `resume`). It starts by itself on the first " +
			"`coder sessions send`. Stopping it does not stop a running turn; the next host picks the turn up. " +
			"The host and the turns it starts keep the environment of the terminal that started the host.",
	}
	cmd.AddCommand(newCoderHostRunCmd(cfg), newCoderHostStatusCmd(cfg), newCoderHostStopCmd(cfg), newCoderHostRestartCmd(cfg), newCoderHostPursuitCmd(cfg))
	return cmd
}

// hostBuilt is a test seam: it sees the host just built, before it runs, so a test can prove which launcher the
// production wiring installs.
var hostBuilt func(h *coderhost.Host)

// HostBuilt, when set by a build that extends the host (an optional engine linked in by a build tag), sees the real host just built,
// with its store and database, before it runs. It is nil in every default build: nothing changes unless something sets it. The host
// serves every profile of the database (a session carries its own ProfileID), so a hook that needs a profile reads it from the
// session or command it is asked about.
var HostBuilt func(st *coderhost.Store, h *coderhost.Host, db *sql.DB)

// HostStopped, when set by a build that extends the host, is called once after the host's Run returned and its own helper
// goroutines have ended, before the command returns (and so before the deferred database close). An extension that started
// background work from HostBuilt joins it here, so nothing of it writes after the database is closed. It is nil in every
// default build.
var HostStopped func()

// hostStopWait is how long the host waits for HostStopped before it exits without it: the same grace a stopped turn gets.
var hostStopWait = hostTurnGrace

// retentionSweepEvery is how often the host runs the sweep of the retained v2 rows after the first one at its start.
var retentionSweepEvery = time.Hour

// purgeRetainedEvery runs procbind.PurgeRetained now and then every interval until ctx is done. A failure is logged
// and never ends the host or the loop.
func purgeRetainedEvery(ctx context.Context, db *sql.DB, logf func(string, ...any), interval time.Duration) {
	run := func() {
		p, err := procbind.PurgeRetained(ctx, db)
		if err != nil {
			logf("coder host: the retention sweep of the binding tables stopped early: %v", err)
		}
		if p.Total() > 0 {
			logf("coder host: the retention sweep removed %d row(s) of the binding tables", p.Total())
		}
	}
	run()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func newCoderHostRunCmd(cfg *Deps) *cobra.Command {
	var poll time.Duration
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the host in the foreground (sessions start it themselves)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := clicore.RequireOperator(cfg.RequireOperator, "run the coder host, which starts full-access turns"); err != nil {
				return err
			}
			// the host locks its own access list (Windows) before it creates or opens anything; the binding host
			// repeats it as a backstop when a service starts
			if err := lockHostProcessAtStart(); err != nil {
				return fmt.Errorf("the coder host could not lock its own process, so it does not start: %w", err)
			}
			if err := os.MkdirAll(hostDir(cfg), 0o700); err != nil {
				return err
			}
			// A `host status` or `sessions list` probes by taking the lock for a
			// moment, so a held lock is retried briefly before it counts as a host.
			var release func()
			var err error
			for i := 0; i < 10; i++ {
				if release, err = daemonhb.LockFile(hostLockPath(cfg)); !errors.Is(err, daemonhb.ErrHeld) {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if errors.Is(err, daemonhb.ErrHeld) {
				return clicore.InvalidInput("a coder host is already running for this database")
			} else if err != nil {
				return err
			}
			defer release()
			// host.json first: `host stop` and `host status` read it as soon as the lock is held.
			ownStamp := stampOf(os.Getpid())
			if ownStamp == "" {
				return fmt.Errorf("cannot read this process's start time, so `host stop` and a later host could not tell it from another process; not starting")
			}
			info := hostInfo{PID: os.Getpid(), Stamp: ownStamp, Instance: "host-" + uuid.NewString()[:8], StartedAt: time.Now().UTC().Format(time.RFC3339), ChildTokens: true, RunGate: runGateVersion, DesktopKeeper: true}
			raw, _ := json.Marshal(info)
			infoPath := filepath.Join(hostDir(cfg), hostInfoFile)
			if err := os.WriteFile(infoPath+".tmp", raw, 0o600); err != nil { // renamed into place: a reader never sees half of it
				return err
			}
			if err := os.Rename(infoPath+".tmp", infoPath); err != nil {
				return err
			}
			defer os.Remove(infoPath) // while the lock is still held (defers run last-in first-out)
			turnsDir := filepath.Join(hostDir(cfg), "turns")
			sweepPrompts(turnsDir, time.Hour)
			sweepTurnLogs(turnsDir, 7*24*time.Hour)
			db, err := cfg.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()
			// The gates of the operator-only commands check this database whatever database they are pointed at.
			// A failure is logged, not fatal: the gates then do what they did before the registry.
			// The entry also records the host's own provider destinations (a gateway, a proxy): its turns keep
			// those values for the runner and no other (monomind.ScrubDestinations).
			if unregister, rerr := coderhost.RegisterHostDBWith(cfg.DBPath(), monomind.OwnDestinations()); rerr != nil {
				// a platform that never reads ancestry has no registry by design; only a fault is printed
				if !errors.Is(rerr, coderhost.ErrRegistryUnsupported) {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s turn registry: %v; the operator gates will check only the database a command names\n", time.Now().Format(time.RFC3339), rerr)
				}
			} else {
				defer unregister()
			}
			exe, err := hostExecutable()
			if err != nil {
				return err
			}
			logf := hostLogf(cmd.ErrOrStderr())
			store := coderhost.NewStore(db.DB)
			children := newChildTokenMinter(db.DB)
			RegisterChildTokenMinter(children) // this launcher mints a child's task token: the gate may open (still off until a mode is set)
			binding := &coderhost.BindingHost{DB: db.DB, Binder: procbind.NewBinder(time.Now), Logf: logf}
			defer binding.Shutdown() // revokes every registration and closes every socket
			legacyLauncher := &execLauncher{bin: exe, child: children, dbPath: cfg.DBPath(), instance: info.Instance, logDir: filepath.Join(hostDir(cfg), "turns"), logf: logf,
				tokens: store.IssueSessionToken, revoke: store.RevokeSessionTokensErr, revokeTurn: store.RevokeTurnSessionTokensErr, onProcess: store.RecordTurnProcess, bind: func(p, c, turn string, pid int, stamp string) error {
					if store.HostInsideTurn() {
						return coderhost.ErrHostInsideTurn
					}
					return store.BindSessionToken(p, c, turn, pid, stamp)
				}}
			// The same launcher with peer-credential binding on. The gate sends a turn here only when the setting is on and
			// nothing is in the way; newBoundLaunch also points the stores that end tokens at the registry, so a revocation
			// ends the live entry.
			boundCopy := *legacyLauncher
			boundCopy.bound = newBoundLaunch(db.DB, binding, binding.Binder, store, children)
			var boundLauncher coderhost.Launcher = &boundCopy
			if boundCopy.bound == nil {
				boundLauncher = nil
			}
			h := &coderhost.Host{
				Store: store, ChildTokens: children,
				L:                    &gatedLauncher{db: db.DB, svc: binding, logf: logf, inner: legacyLauncher, bound: boundLauncher, insideTurn: store.HostInsideTurnErr},
				Poll:                 poll,
				Logf:                 logf,
				RequireConversations: true,
				TitleOf:              func(profileID, id string) (string, error) { return chatOwnTitle(db.DB, profileID, id) },
			}
			// The pursuit loop is on by default and idles until a judge pin exists, unless the operator turned it off (see coder_host_pursuit.go); read once, here.
			pursuit, pursuitInfo := pursuitFromEnv(os.Getenv, db.DB)
			// the goal checks are off too unless MONOAGENT_PURSUIT_VERIFIER is set (and the loop is on); nothing is built otherwise
			attachVerifier(cmd.Context(), os.Getenv, pursuit, &pursuitInfo, filepath.Join(filepath.Dir(clicore.ExpandPath(cfg.DBPath())), "scratch", "checks"), verifierForbidden(cfg))
			h.Pursuit = pursuit
			self, _ := os.Executable() // "" when unknown; see monoagentInvocation
			h.SteerCommand = func(profileID string) string { return monoagentInvocation(self, profileID, cfg.DBPath()) }
			info.Pursuit = &pursuitInfo
			info.Profile = hostProfile(cfg, db.DB)
			sandbox := startAcceptanceProbe(cmd.Context(), acceptanceScratch(cfg), logf)
			info.Acceptance = sandbox.status()
			if pursuitInfo.Reason != "" {
				logf("coder host: %s", pursuitInfo.Reason)
			}
			// host.json is display-only: if it cannot be written the status says "unavailable", the loop is unaffected
			if raw, merr := json.Marshal(info); merr != nil {
				logf("coder host: the pursuit status could not be encoded for host.json: %v", merr)
			} else if werr := os.WriteFile(infoPath+".tmp", raw, 0o600); werr != nil {
				logf("coder host: the pursuit status could not be written to host.json (the status commands will say it is unavailable): %v", werr)
			} else if rerr := os.Rename(infoPath+".tmp", infoPath); rerr != nil {
				logf("coder host: the pursuit status could not be moved into host.json (the status commands will say it is unavailable): %v", rerr)
			}
			if hostBuilt != nil {
				hostBuilt(h)
			}
			if HostBuilt != nil {
				HostBuilt(h.Store, h, db.DB)
			}
			if meshEnabled() {
				h.Mesh = &coderhost.HubMesh{StartHub: func(ctx context.Context) error { return startMeshHub(ctx, hostDir(cfg)) }, Logf: logf}
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			// Where no signal reaches the host (Windows), `host stop` sets an event the host made for itself, and the host
			// leaves through the same path as on SIGTERM.
			if endWatch, werr := watchHostStop(ctx, info.Instance, stop); werr != nil {
				logf("coder host: no stop event (%v); `host stop` will have to end this host by force", werr)
			} else {
				defer endWatch()
			}
			// The retention sweep of the v2 tables (procbind.PurgeRetained) runs at the start and then about once an hour.
			// It reads no key and never fails the host: an error is logged and the host carries on.
			purged := make(chan struct{})
			go func() {
				defer close(purged)
				purgeRetainedEvery(ctx, db.DB, logf, retentionSweepEvery)
			}()
			// the services' state is republished into the host info file when it changes
			published := make(chan struct{})
			go func() {
				defer close(published)
				publishBindingStatus(ctx, &info, infoPath, binding, h.Held, sandbox.status)
			}()
			logf("coder host %s started (pid %d)", info.Instance, info.PID)
			err = h.Run(ctx)
			stop()
			<-purged    // the sweep does not outlive the host
			<-published // no write of the info file after the deferred remove
			if HostStopped != nil {
				// an extension joins what it started from HostBuilt before the database closes, but a seam of it that ignores
				// its context must not hold the host open: after hostStopWait the host logs it and exits without it
				stopped := make(chan struct{})
				go func() {
					defer close(stopped)
					defer func() {
						if r := recover(); r != nil { // the host is not taken down by an extension's shutdown
							logf("coder host: the extension's shutdown (HostStopped) panicked (%T)", r)
						}
					}()
					HostStopped()
				}()
				select {
				case <-stopped:
				case <-time.After(hostStopWait):
					logf("coder host: the extension's shutdown (HostStopped) did not finish within %s; exiting without it", hostStopWait)
				}
			}
			logf("coder host stopped; running turns keep going")
			return err
		},
	}
	cmd.Flags().DurationVar(&poll, "poll", 500*time.Millisecond, "How often the host makes a full pass over its sessions; a newly queued command is noticed sooner")
	return cmd
}

func hostStatus(cfg *Deps) map[string]any {
	st := map[string]any{"running": hostRunning(cfg)}
	if why := coderhost.RegistryStatus(); why != "" {
		st["turnRegistry"] = why // the operator gates then check only the database a command names
	}
	if info, ok := readHostInfo(cfg); ok && st["running"] == true {
		st["pid"], st["instance"], st["startedAt"] = info.PID, info.Instance, info.StartedAt
		// the binding services' state is the operator's: an agent is not told what is registered
		if len(info.Binding) > 0 && clicore.RequireOperator(cfg.RequireOperator, "see the binding services of the coder host") == nil {
			st["binding"] = info.Binding
		}
		if len(info.Held) > 0 && clicore.RequireOperator(cfg.RequireOperator, "see the held sessions of the coder host") == nil {
			st["held"] = info.Held
		}
		if info.Pursuit != nil {
			st["pursuit"] = coderhost.SanitizeHostPursuit(*info.Pursuit)
		}
	}
	return st
}

// bindingPublishEvery is how often the binding services' state is compared with what was last published.
var bindingPublishEvery = 2 * time.Second

// publishBindingStatus rewrites the host info file (atomically) whenever the binding services' state, the held sessions
// (held, nil for none) or the acceptance sandbox probe (sandbox, nil for none) change, until ctx is done.
func publishBindingStatus(ctx context.Context, info *hostInfo, infoPath string, binding *coderhost.BindingHost, held func() map[string]string, sandbox func() *acceptanceSandbox) {
	last := ""
	t := time.NewTicker(bindingPublishEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := binding.Status()
		var heldNow map[string]string
		if held != nil {
			heldNow = held()
		}
		var sb *acceptanceSandbox
		if sandbox != nil {
			sb = sandbox()
		}
		cur, _ := json.Marshal([]any{now, heldNow, sb})
		if string(cur) == last || (last == "" && len(now) == 0 && len(heldNow) == 0 && sameSandbox(sb, info.Acceptance)) {
			continue
		}
		last = string(cur)
		info.Binding, info.Held, info.Acceptance = now, heldNow, sb
		raw, err := json.Marshal(info)
		if err != nil {
			continue
		}
		if os.WriteFile(infoPath+".tmp", raw, 0o600) == nil {
			_ = os.Rename(infoPath+".tmp", infoPath)
		}
	}
}

func newCoderHostStatusCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Whether the coder host is running",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st := hostStatus(cfg)
			if cfg.JSONOutput() {
				return printQueueJSON(cmd, st)
			}
			if st["running"] == true {
				fmt.Fprintf(cmd.OutOrStdout(), "running  pid %v  since %v\n", st["pid"], st["startedAt"])
				if p, ok := st["pursuit"].(coderhost.PursuitHostInfo); ok {
					fmt.Fprintln(cmd.OutOrStdout(), pursuitStatusLine(p))
				}
				if b, ok := st["binding"].([]coderhost.BindingStatus); ok {
					for _, x := range b {
						fmt.Fprintf(cmd.OutOrStdout(), "binding service  profile %s  running %v  start %d  registrations: %d pending, %d active, %d revoked\n", x.Profile, x.Running, x.Start, x.Pending, x.Active, x.Revoked)
					}
				}
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), notRunningText)
			}
			return nil
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

// notRunningText is what `coder host status` prints for a host that is not running: the next step, not just the fact.
const notRunningText = "not running\n" +
	"  next: it starts by itself on the first `coder sessions send`; to start it now run `coder host run`.\n" +
	"  To let a mission's pursuit run, start it with " + envPursuitJudge + "=<runtime/model> set (`task session pursuit readiness ID` lists what else is missing)"

func newCoderHostStopCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the host; running turns keep going and the next host picks them up",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := clicore.RequireOperator(cfg.RequireOperator, "stop the coder host"); err != nil {
				return err
			}
			res, err := stopRunningHost(cfg, cmd)
			if err != nil {
				return err
			}
			return printQueueJSON(cmd, res)
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

// stopRunningHost stops the running host, if any, and says what happened: {stopped, pid, forced?, forcedReason?}, or
// {stopped:false, reason} when none runs. A forced end is also said on stderr.
func stopRunningHost(cfg *Deps, cmd *cobra.Command) (map[string]any, error) {
	info, ok := readHostInfo(cfg)
	if !hostRunning(cfg) || !ok {
		return map[string]any{"stopped": false, "reason": "no host is running"}, nil
	}
	if info.PID <= 1 || info.Stamp == "" || stampOf(info.PID) != info.Stamp {
		return nil, clicore.InvalidInput("host.json names a process that is not the host any more; remove %s", filepath.Join(hostDir(cfg), hostInfoFile))
	}
	forcedWhy, err := stopHost(cfg, info)
	if forcedWhy != "" { // said whether or not the end succeeded: the host's own cleanup did not run
		fmt.Fprintf(cmd.ErrOrStderr(), "forced (%s); the host's own cleanup did not run\n", forcedWhy)
	}
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(hostStopSettle); hostRunning(cfg) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	res := map[string]any{"stopped": !hostRunning(cfg), "pid": info.PID}
	if forcedWhy != "" {
		res["forced"] = true
		res["forcedReason"] = forcedWhy
	}
	return res, nil
}

// newCoderHostRestartCmd stops the running host (as `stop` does) and starts a new one in the background, so it reads the saved
// settings again (the pursuit's judge and switch are read once, at start). Running turns keep going and the new host picks them
// up. The app runs it after the person confirms.
func newCoderHostRestartCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Stop the host and start a new one in the background, so it reads the saved settings (you only)",
		Long: "Stops the running coder host, if any, and starts a new one in the background, so it reads the saved settings again " +
			"(the pursuit loop's judge and switch are read once, when the host starts). Running turns keep going and the new host " +
			"picks them up. Refused while an open-ended run is open whose turns run in a process group (as on macOS): the new host could not take them over, so the restart would stop the run; stop the run first. Refused inside a coder session or a mission task. --json gives {stopped, pid?, forced?, started, running}.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireMissionOperator(cfg, "restart the coder host"); err != nil {
				return err
			}
			if why := restartWouldStopARun(cfg); why != "" {
				return clicore.InvalidInput("the coder host was not restarted: %s", why)
			}
			res, err := stopRunningHost(cfg, cmd)
			if err != nil {
				return err
			}
			if hostRunning(cfg) {
				return fmt.Errorf("the coder host did not stop, so no new one was started (pid %v)", res["pid"])
			}
			started, err := ensureHostStarted(cfg)
			if err != nil {
				return err
			}
			res["started"], res["running"] = started, hostRunning(cfg)
			return printQueueJSON(cmd, res)
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

// meshEnabled says whether the host shows its sessions on monomind's mesh.
// MONOMIND_MESH_AUTOJOIN=0 is monomind's own switch for presence; MONOAGENT_MESH=0 is ours.
func meshEnabled() bool {
	return os.Getenv("MONOMIND_MESH_AUTOJOIN") != "0" && os.Getenv("MONOAGENT_MESH") != "0"
}

// startMeshHub starts monomind's hub: any `monomind mesh` command starts it on first
// use, and it keeps running by itself. Without monomind there is no mesh.
var startMeshHub = func(ctx context.Context, dir string) error {
	bin, err := monomind.Find()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := monomind.CommandContext(ctx, bin, "mesh", "who") // node and environment pinned as for every monomind call
	cmd.Dir = dir                                           // the host's own folder, not a project: no project's version files choose what runs
	return cmd.Run()
}
