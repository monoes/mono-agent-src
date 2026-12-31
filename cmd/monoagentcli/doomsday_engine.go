package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/monoes/mono-agent/internal/ai"
	chatcli "github.com/monoes/mono-agent/internal/cli/chat"
	doomsdaycli "github.com/monoes/mono-agent/internal/cli/doomsday"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/stop"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/mcp"
)

// This file wires the open-ended mode into every build; the mode itself is off until a charter starts a run
// (doomsday_gate_test.go holds the gates). Containment is the stop package's probe: where it fails (no cgroup v2
// delegation, macOS, Windows) the engine refuses to start.

func init() {
	// Depth limits as charter inputs: every tasks and coder-host store of this process reads the profile's open run, and
	// is what it always was while there is none.
	doomsdaycli.InstallDepthPolicies()
	// live_per_tree as a lowering of the tree's live-session limit (never a raise).
	doomsdaycli.InstallLivePolicy()
	// The lead-facing boss tools of the MCP server: each call installs the route on its own coder store, and the route
	// is the mode off whenever the profile has no running run (a build without the mode never sets this).
	mcp.SetBossRouteInstaller(bossRouteInstaller)
	// And its finish.begin: the boss starts the finish through the ops package's enforcement function, on the open run.
	mcp.SetBossFinishBeginner(bossFinishBeginner)
	// The strategy layer: its two session-callable operations as boss tools, and its read-only verbs.
	mcp.SetBossStrategyCaller(bossStrategyOp)
	// The boss's read-only reading of the strategy layer's finish-ready marker; the boss then calls finish.begin itself.
	mcp.SetBossFinishReadyReader(bossFinishReady)
	doomsdayStrategyReader = strategyReaderFor
	doomsdayStrategyReadReader = strategyReadOnlyReaderFor
	// `doomsday governor status`: the governor's read model (read-only).
	doomsdayExtra = governorGroupFor
	doomsdayEngine = func(cfg *globalConfig) doomsdaycli.Engine {
		db, err := initDB(cfg)
		if err != nil {
			return engineForOpenFailure(err)
		}
		doomsdayOwns(func() { db.Close() })
		w := doomsdayWiring(cfg, db.DB)
		// The CLI's own Stop: the line that says the marker is written, before the database step that may wait on a busy database.
		w.Progress = doomsdayProgress
		return w.FinishEngine()
	}
	doomsdayReadEngine = func(cfg *globalConfig) doomsdaycli.Engine {
		db, err := openReadDB(cfg) // the read verbs create and migrate nothing
		if err != nil {
			return engineForOpenFailure(err)
		}
		doomsdayOwns(func() { db.Close() })
		return doomsdayWiring(cfg, db).ReadEngine()
	}
	doomsdayChat = func(cfg *globalConfig, d *chatcli.Deps) {
		// The chat's mode selector asks the CHEAP check only: chat paths are reachable by agents, so they run no host step,
		// build no witness, start no unit and name no run. The real probe is the operator-gated `doomsday probe`.
		coderhost.SetOpenModeCheck(func() (bool, string) { return cheapOpenModeCheck(cfg) })
		// A conductor's merges go through the open run's gate and journal; the resolver reads the run on every
		// merge, so a run that starts or stops after the turn began is seen.
		d.DoomsdayMerge = func(db *sql.DB) func(ctx context.Context) (*dynorg.DoomsdayMerge, error) {
			// the gate is keyed by the profile's id, whichever way --profile named it
			hostCfg, err := hostConfigWithProfileID(cfg, db)
			if err != nil {
				fmt.Fprintf(os.Stderr, "coder host: %v\n", err)
			}
			return processHostGate(hostCfg, db).MergeFor
		}
		// The coder host gets the open run's dispatch gate: tickets for spawns, token mints and turn releases, the run
		// stamp, and the bound-mode requirement. With no open run the gate does nothing, so the host is what it was. A
		// gate whose launcher hooks cannot be installed still stands (the ticket is then taken around Start).
		chatcli.HostBuilt = func(st *coderhost.Store, h *coderhost.Host, db *sql.DB) {
			// A host started by hand with `--profile NAME` still carries the name here; every turn names its profile by id, and the
			// gate governs only the profile it is wired for: another profile's turn starts plainly, or is refused while that profile
			// has an open-ended run. Wire it for the id.
			hostCfg, err := hostConfigWithProfileID(cfg, db)
			if err != nil {
				fmt.Fprintf(os.Stderr, "coder host: %v (the open-ended mode's gate governs no profile's runs; a profile that has an open-ended run cannot start turns on this host)\n", err)
			}
			w := doomsdayWiring(hostCfg, db)
			// A run the host starts beside is known before the first dispatch (one read-only count, no key, nothing written).
			open := doomsdaycli.OpenRunPrecheck(db, hostCfg.ProfileID, processRunActivity(hostCfg.ProfileID), func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })(context.Background())
			// A running run whose unit is gone (a reboot) can start no turn: it is stopped here, before the host takes any
			// command, with the reason in its cause and in the chat (#1817). It is never resumed.
			if open {
				if d, ok, err := w.StopDeadRun(context.Background()); err != nil {
					fmt.Fprintf(os.Stderr, "coder host: the open-ended run's unit could not be checked or its run stopped: %v\n", err)
				} else if ok {
					fmt.Fprintf(os.Stderr, "coder host: %s\n", d)
				}
			}
			g := processHostGate(hostCfg, db)
			// The boss's typed operations (plan.approve, ask.answer, spend.grant) are enforced against the open run's
			// charter, witnessed; the route is the mode off whenever no run is running.
			w.InstallOps(st)
			// The desktop grant of a run (--desktop): the host names its turns to the helper, and the grant ends with the host.
			// Before the gate wraps the launcher.
			startDesktopKeeper(h, db)
			if err := g.Install(st, h); err != nil {
				fmt.Fprintf(os.Stderr, "coder host: the open-ended mode's launcher hooks could not be installed (turns are ticketed around their start instead): %v\n", err)
			}
			// The resource governor admits a turn before the gate takes its ticket; with no running run it is a plain call.
			governLauncher(hostCfg, st, h, db)
			// The strategy layer's host is ticked from this process; with no run open a tick reads and writes nothing.
			startStrategyLoop(hostCfg, db)
		}
		// The coder host joins the strategy loop after its Run returned, before the database closes.
		chatcli.HostStopped = func() {
			stopStrategyLoop()
			// the leaders the host holds for a session unit are let go with the host (it is the one that reaps them)
			hostGateMu.Lock()
			gates := make([]*doomsdaycli.HostGate, 0, len(hostGates))
			for _, g := range hostGates {
				gates = append(gates, g)
			}
			hostGateMu.Unlock()
			for _, g := range gates {
				g.ReleaseAllHolds()
			}
		}
		// Reconcile of worktrees resolves begun merges first and keeps the worktrees of unresolved ones (note
		// 13.3 section 5.1). A database that cannot be opened keeps every turn's worktree.
		dynorg.SetReconcileGuard(func(ctx context.Context, cwd string, active func(string) bool) func(string) bool {
			own := *cfg // initDB writes the resolved id into the config it is given: never the shared one, which other goroutines read
			db, err := initDB(&own)
			if err != nil {
				return func(string) bool { return true }
			}
			defer db.Close()
			r := doomsdayWiring(&own, db.DB).MergeRecovery()
			return r.GuardTurns(ctx, cwd, active)
		})
	}
}

// cheapOpenModeCheck is the availability the chat paths see: whether peer-credential binding is switched on in this profile (a
// run needs every turn's tokens bound to its process, so the mode is not offered while it is off), then whether this profile has a
// run that is not quiescent, from plain read-only queries. The answer carries no run, generation or charter id.
func cheapOpenModeCheck(shared *globalConfig) (bool, string) {
	own := *shared // openReadDB writes the resolved id into the config it is given: never the shared one, which other goroutines read
	cfg := &own
	stale := chatcli.StaleHostReason(cfg.DBPath, chatcli.StaleThenApp)
	db, err := openReadDB(cfg)
	if errors.Is(err, errNoReadableSchema) {
		// no database with the mode's tables: nothing stored, so the default applies
		if stale != "" {
			return false, "not available: " + stale
		}
		return true, "" // nothing stored: the default is on where the machine can run it, and a run goes unbound where it cannot
	}
	if err != nil {
		return false, "the open-ended mode's state cannot be read right now"
	}
	defer db.Close()
	st, err := chatcli.PeercredBindingState(db)
	if err != nil {
		return false, "the open-ended mode's state cannot be read right now"
	}
	if st.ExplicitOnBroken != "" {
		return false, "not available: peer-credential binding is switched on, but this machine cannot run it (" + st.ExplicitOnBroken + "); switch it off (coder set --peercred-binding off) to run unbound"
	}
	if !st.On && st.UnboundReason == "" { // off where the machine could run it: refused; off where it cannot: the run goes unbound
		return false, openModeBindingReason(st.Note)
	}
	if stale != "" {
		return false, "not available: " + stale
	}
	// The age comes from the charter row's created_at (written when the run opens); a run without one shows no age. Only the
	// count and one timestamp leave the query: no run, generation or charter id.
	var n int
	var started sql.NullInt64
	if err := db.QueryRow(`SELECT COUNT(*), MIN(c.created_at) FROM doomsday_runs r
		LEFT JOIN doomsday_charters c ON c.profile = r.profile AND c.generation = r.generation AND c.charter_id = r.charter_id
		WHERE r.profile = ? AND r.state <> 'quiescent'`, cfg.ProfileID).Scan(&n, &started); err != nil {
		return false, "the open-ended mode's state cannot be read right now"
	}
	if n > 0 {
		age := ""
		if started.Valid && started.Int64 > 0 {
			age = " (running for " + runAgeText(time.Since(time.Unix(started.Int64, 0))) + ")"
		}
		return false, coderhost.OpenRunActiveReason + age + ": only one runs at a time. End it with `monoagentcli --profile " +
			cfg.ProfileID + " doomsday stop` (only you can run it, not an agent) or the Stop run button in Chat mode"
	}
	return true, ""
}

// runAgeText is a run's age as a short phrase: "under a minute", "5m", "3h 20m", "2d 1h".
func runAgeText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
	days, h := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour)
	if h == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd %dh", days, h)
}

// unboundReason is why this profile's binding is off because the machine cannot run it ("" when on, or off by the operator's choice
// on a machine that could run it, or unreadable).
func unboundReason(db *sql.DB) string {
	st, err := chatcli.PeercredBindingState(db)
	if err != nil {
		return ""
	}
	return st.UnboundReason
}

// openModeBindingReason is why the mode is not offered while binding is off: "not available: <reason>" where the machine cannot run
// the service (the default is off there), the Settings pointer where the operator switched it off.
func openModeBindingReason(note string) string {
	if note != "" {
		return "not available: " + note
	}
	return openModeBindingOffReason
}

// openModeBindingOffReason is why the mode is not offered while the setting is off, and where to switch it on.
const openModeBindingOffReason = "peer-credential binding is off: switch it on in Settings, Coder, or with `coder set --peercred-binding on`; an open-ended run needs every turn's tokens bound to its process"

// doomsdayProgressOut is where the CLI's Stop prints its early progress line (a test swaps it).
var doomsdayProgressOut io.Writer = os.Stderr

// doomsdayProgress prints the line and can never fail or end the Stop it reports on. The marker is already durable when it runs, so
// a reader that went away (`stop 2>&1 | head -1`) must not kill the process with SIGPIPE before the intent, the revocation and the
// unit end: with SIGPIPE ignored the write fails with EPIPE, and that error is dropped.
func doomsdayProgress(m string) {
	signal.Ignore(syscall.SIGPIPE)
	_, _ = fmt.Fprintln(doomsdayProgressOut, m)
}

// engineForOpenFailure is the engine when the database cannot be opened. Nothing starts either way (fails closed), but
// a read verb must not call that "off": the database may be locked, corrupt or unmigratable while a run is live, so it
// gets doomsdaycli.Unreadable (an error result, non-zero exit). Client mode never opens the local database, so it is
// the mode off there.
func engineForOpenFailure(err error) doomsdaycli.Engine {
	if errors.Is(err, errClientModeDB) || errors.Is(err, errNoReadableSchema) {
		return doomsdaycli.Off{}
	}
	return doomsdaycli.Unreadable{Err: err}
}

var (
	hostGateMu sync.Mutex
	hostGates  = map[string]*doomsdaycli.HostGate{}
)

var (
	runActivityMu sync.Mutex
	runActivities = map[string]*doomsdaycli.RunActivity{}
)

// processRunActivity is the process's one record per profile of whether a run has been seen: the dispatch gate, the governor and
// the strategy loop share it, so a run any of them saw keeps all of them fail-closed when the run table becomes unreadable.
func processRunActivity(profile string) *doomsdaycli.RunActivity {
	runActivityMu.Lock()
	defer runActivityMu.Unlock()
	a := runActivities[profile]
	if a == nil {
		a = &doomsdaycli.RunActivity{}
		runActivities[profile] = a
	}
	return a
}

// processHostGate is the process's one HostGate per profile (merges and the coder host share it): two gates would hold
// two stop.Gate objects for one generation, and a Stop's close, outcome and hung-starter rule would miss the other's tickets.
func processHostGate(cfg *globalConfig, db *sql.DB) *doomsdaycli.HostGate {
	hostGateMu.Lock()
	defer hostGateMu.Unlock()
	if g, ok := hostGates[cfg.ProfileID]; ok {
		return g
	}
	w := doomsdayWiring(cfg, db)
	g := &doomsdaycli.HostGate{Store: w.Chained(), Fresh: w.Fresh(), Profile: w.Profile, RunDir: w.RunDir, Kernel: w.Kernel, Journal: doomsdaycli.MergeJournal(db, w.Store),
		UnitEnded: w.UnitEnded, Activity: processRunActivity(w.Profile),
		ForeignOpenRuns: doomsdaycli.OpenRunCount(db), DBFlag: chatcli.DBPathFlag(cfg.DBPath),
		BindingOn: func() (bool, error) { return chatcli.PeercredBindingOn(db) },
		Anchors:   stop.ServeAnchors,
		UnboundRun: func(ctx context.Context, profile string, gen int64) bool {
			return runStartedUnbound(ctx, db, profile, gen)
		},
		InstallHooks: func(st *coderhost.Store, h *coderhost.Host, hk doomsdaycli.Hooks) error {
			return chatcli.InstallRunHooks(st, h, chatcli.RunHooks{RunStamp: hk.RunStamp, BeforeRelease: hk.BeforeRelease, Place: hk.Place, PlaceRequired: hk.PlaceRequired, Adopt: hk.Adopt})
		}}
	hostGates[cfg.ProfileID] = g
	return g
}

// probeAt is stop.ProbeAt: a seam so a test can see which directories the wiring hands the self-tests.
var probeAt = stop.ProbeAt

// doomsdayWiring is the one construction of the engine's seams: the store over the profile's vault key, the run
// directory next to the database, the stop package's containment probe and kernel, real token revocation.
func doomsdayWiring(cfg *globalConfig, db *sql.DB) doomsdaycli.Wiring {
	w := doomsdayWiringReal(cfg, db)
	if doomsdayWiringHook != nil {
		doomsdayWiringHook(&w)
	}
	// The kernel every consumer of the wiring uses carries the witness as the session unit's leader ledger.
	return w.WithLedger()
}

// doomsdayWiringHook is nil in every shipped build. Only files behind development build tags set it: the e2estub tag (the
// stub-runtime end-to-end harness, doomsday_e2e_stub.go) to put fakes where the host's containment would be, and the devaccount
// tag (doomsday_anchor_devaccount.go) to keep the witness anchor in a file store instead of the login keychain.
var doomsdayWiringHook func(*doomsdaycli.Wiring)

func doomsdayWiringReal(cfg *globalConfig, db *sql.DB) doomsdaycli.Wiring {
	keys := doomsdaycli.VaultKeyer{DB: db, Profile: cfg.ProfileID}
	runDir := doomsdayRunDirPath(cfg)
	return doomsdaycli.Wiring{
		// The entry refuses a charter whose 13.4 constraints would only ever deny (ops.EntryCheck, under the host's own spend bounds).
		Store:   store.New(db, keys).WithEntryCheck(ops.EntryCheck(coderhost.SpendBounds())),
		Profile: cfg.ProfileID,
		Binding: func(context.Context) (bool, error) {
			st, err := chatcli.PeercredBindingState(db)
			if err != nil {
				return false, err
			}
			if st.ExplicitOnBroken != "" { // the operator asked for binding and it cannot be had: no run, rather than a run whose turns are all refused
				return false, doomsdaycli.UnsupportedHere("no run without binding: peer-credential binding is switched on, but this machine cannot run it (" + st.ExplicitOnBroken + "): switch it off (coder set --peercred-binding off) to run unbound")
			}
			// An explicit off where the machine could bind is refused by the entry with its own text (switch it on first); that is the
			// first thing to fix, so it comes before the host. Every start that would otherwise go on, bound or unbound, needs a current host:
			// an old host knows neither the default-on binding nor the unbound run.
			if st.On || st.UnboundReason != "" {
				if why := chatcli.StaleHostReason(cfg.DBPath, chatcli.StaleThenStart); why != "" {
					return false, doomsdaycli.StaleHost("no run without a current coder host: " + why) // read-only: the start restarts an idle one (StaleHostRestart), the availability only reports
				}
				// A host started for another profile governs that profile's runs, not this one's, and would refuse every turn of the run
				// (#1876): the start restarts it for this profile when it is idle, as it does a stale host (#1878).
				profile := cfg.ProfileID
				if id, err := resolveProfileID(db, profile); err == nil {
					profile = id
				}
				if why := chatcli.ForeignHostReason(cfg.DBPath, profile, chatcli.StaleThenStart); why != "" {
					return false, doomsdaycli.StaleHost("no run on a coder host that governs another profile: " + why)
				}
			}
			return st.On, nil
		},
		// Only the start calls this: an idle stale host is stopped as a send stops it (hostBusy, the restart lock, the identity checks).
		StaleHostRestart: func(context.Context) error { d := chatDeps(cfg); return chatcli.EnsureCurrentHostForStart(&d) },
		UnboundReason:    func(context.Context) string { return unboundReason(db) },
		VaultKey:         doomsdaycli.VaultKeyCheck(db, cfg.ProfileID),
		RunDir:           stop.RunDir{Dir: runDir},
		// The self-tests run next to the real database and in the real run directory, so what they show holds on that volume.
		Probe:  func() error { return probeAt(filepath.Dir(expandPath(cfg.DBPath)), runDir) },
		Kernel: doomsdayKernel(),
		Host:   stop.SystemHost(),
		EnsureHost: func() func(context.Context) error {
			if !stop.UnitNeedsHost() {
				return nil
			}
			return func(context.Context) error { d := chatDeps(cfg); return chatcli.EnsureHost(&d) }
		}(),
		// Stop's token revocation and queue cancel; the governor's queue is cancelled with the host's pending sends.
		Tokens: doomsdaycli.GovernedTokens{Inner: doomsdaycli.CoderTokens{DB: db, Profile: cfg.ProfileID, Host: coderhost.NewStore(db)}, DB: db, Profile: cfg.ProfileID, Keys: keys,
			Logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }},
		DB: db,
		// A stop's message in the transcript of the run's chat: a system turn, written by the same store as every chat event.
		ChatNote: func(_ context.Context, conversationID, message string) error {
			as, err := ai.NewAIStore(db)
			if err != nil {
				return err
			}
			return as.RecordSystemNotice(cfg.ProfileID, conversationID, ai.NoticeOpenEndedStopped, message)
		},
		ChatNoteSince: func(ctx context.Context, q doomsdaycli.RowQuerier, conversationID string, since int64) (bool, error) {
			return ai.HasSystemNoticeSinceIn(ctx, q, cfg.ProfileID, conversationID, ai.NoticeOpenEndedStopped, time.Unix(since, 0))
		},
		// The witness of note 13.5: the pinned connection on the database file, the vault-derived MAC keys, and the OS
		// secret store of the anchor (a run on a machine with none is `anchor-bound: no` and says so).
		Witness: &doomsdaycli.WitnessSetup{DBPath: expandPath(cfg.DBPath), Keys: keys, Secrets: stop.OSSecretStore{},
			Warn: func(m string) { fmt.Fprintln(os.Stderr, "doomsday: "+m) }},
	}
}

// bossFinishBeginner is mcp.BossFinishBeginner: finish.begin for the verified lead session. Like the route installer it asks
// first whether the profile has a running run and constructs nothing (no pinned connection, no key read) when it has none.
func bossFinishBeginner(ctx context.Context, db *sql.DB, dbPath, profile string, session int64) (mcp.BossFinishResult, error) {
	var running int
	if err := db.QueryRow(`SELECT COUNT(*) FROM doomsday_runs WHERE profile = ? AND state = 'running'`, profile).Scan(&running); err != nil || running == 0 {
		return mcp.BossFinishResult{}, fmt.Errorf("%w: %v", coderhost.ErrDoomsdayOff, ops.ErrNoCharter)
	}
	res, err := doomsdayWiring(&globalConfig{DBPath: dbPath, ProfileID: profile}, db).BossFinishBegin(ctx, session)
	switch {
	case errors.Is(err, ops.ErrNoCharter):
		return mcp.BossFinishResult{}, fmt.Errorf("%w: %v", coderhost.ErrDoomsdayOff, err)
	case errors.Is(err, ops.ErrCharterStale), errors.Is(err, ops.ErrCallerMismatch), errors.Is(err, ops.ErrNotEnabled), errors.Is(err, ops.ErrNotAllowlisted):
		return mcp.BossFinishResult{}, fmt.Errorf("%w: %v", coderhost.ErrNotYours, err)
	case err != nil:
		return mcp.BossFinishResult{}, err
	}
	return mcp.BossFinishResult{Generation: res.Generation, Accepted: res.Accepted, Refused: res.Refused, State: res.State, Lines: res.Lines}, nil
}

// bossRouteInstaller is mcp.BossRouteInstaller: the route on one boss-tool call's coder store. One cheap query first:
// with no running run nothing is constructed (no pinned connection, no key read) and the call is refused as the mode off.
func bossRouteInstaller(_ context.Context, st *coderhost.Store, db *sql.DB, dbPath, profile string) error {
	var running int
	if err := db.QueryRow(`SELECT COUNT(*) FROM doomsday_runs WHERE profile = ? AND state = 'running'`, profile).Scan(&running); err != nil || running == 0 {
		return errors.New("no run is running for this profile")
	}
	doomsdayWiring(&globalConfig{DBPath: dbPath, ProfileID: profile}, db).InstallOps(st)
	return nil
}

// hostConfigWithProfileID is cfg with the profile named by id: a host started by hand with `--profile NAME` carries the name, but every
// turn names its profile by id and the gate refuses a turn of a profile it is not wired for. A name that matches no profile, or several,
// is an error and the returned config is cfg itself (the turns then fail closed, as before). cfg is never changed.
func hostConfigWithProfileID(cfg *globalConfig, db *sql.DB) (*globalConfig, error) {
	if cfg.ProfileID == "" {
		return cfg, nil
	}
	id, err := resolveProfileID(db, cfg.ProfileID)
	if err != nil {
		return cfg, fmt.Errorf("--profile %q does not name one profile: %w", cfg.ProfileID, err)
	}
	c := *cfg
	c.ProfileID = id
	return &c, nil
}

// unboundWarningFor is the status line's source: the warning of the OPEN RUN, from the mode recorded at its start (its run.unbound
// row), not from the live setting. A run that cannot be read says its binding status is unknown rather than nothing.
func unboundWarningFor(cfg *globalConfig) func(context.Context) string {
	return func(ctx context.Context) string {
		own := *cfg // openReadDB writes the resolved id into the config it is given: never the shared one, which other goroutines read
		cfg := &own
		db, err := openReadDB(cfg)
		if err != nil {
			return "peer-credential binding status of the open run is unknown: " + err.Error()
		}
		defer db.Close()
		var payload string
		err = db.QueryRowContext(ctx, `SELECT a.payload FROM doomsday_audit a JOIN doomsday_runs r ON r.profile = a.profile AND r.generation = a.generation
			WHERE r.profile = ? AND r.state <> 'quiescent' AND a.kind = ? LIMIT 1`, cfg.ProfileID, doomsdaycli.KindRunUnbound).Scan(&payload)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ""
		case err != nil:
			return "peer-credential binding status of the open run is unknown: " + err.Error()
		}
		return chatcli.UnboundWarning(strings.TrimPrefix(payload, "unbound: "))
	}
}

// runStartedUnbound is whether the run of this generation has its run.unbound audit row (written in its entry transaction). An
// unreadable answer is false: an unbound turn is then refused.
func runStartedUnbound(ctx context.Context, db *sql.DB, profile string, generation int64) bool {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind = ?`, profile, generation, doomsdaycli.KindRunUnbound).Scan(&n)
	return err == nil && n > 0
}
