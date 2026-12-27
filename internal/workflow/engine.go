package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/commsync"
	"github.com/monoes/mono-agent/internal/connections"
	"github.com/rs/zerolog"
)

// WorkflowEngine is the central coordinator for workflow management and execution.
// It owns the queue, trigger manager, webhook server, node registry, and store.
type WorkflowEngine struct {
	store            WorkflowStore
	connStore        *connections.Store
	registry         *NodeTypeRegistry
	queue            *ExecutionQueue
	triggerMgr       *TriggerManager
	webhookServer    *WebhookServer
	scheduler        SchedulerInterface
	expr             *ExpressionEngine
	logger           zerolog.Logger
	ctx              context.Context
	cancel           context.CancelFunc
	pruneInterval    time.Duration
	maxExecHistory   int
	profileID        string
	allowAllProfiles bool
	drops            dropNotes // triggers dropped while the account is locked
	reconciler       triggerReconciler

	// runCancel ends the executions in flight; with a stopGrace they
	// outlive ctx (see Stop).
	runCancel context.CancelCauseFunc
	stopGrace time.Duration

	// ownedExecs tracks execution IDs enqueued by this engine instance (its
	// own runs and their sub-workflow children) so a non-daemon engine only
	// resumes runs it started itself and leaves other engines' paused runs
	// alone.
	ownedExecs sync.Map
}

// EngineConfig holds WorkflowEngine configuration.
type EngineConfig struct {
	WebhookAddr    string        // e.g. ":9321"
	MaxConcurrent  int           // default 3, max 20
	QueueCapacity  int           // default 1000
	PruneInterval  time.Duration // default 1h
	MaxExecHistory int           // default 500
	ProfileID      string        // active profile for vault image registration
	// AllowAllProfiles disables the single-profile guard in
	// checkWorkflowProfile, letting this engine activate/run workflows
	// belonging to any profile. Intended for a long-running daemon process
	// that keeps every active workflow's triggers alive regardless of which
	// profile is selected in the UI.
	AllowAllProfiles bool
}

// NewWorkflowEngineWithStore creates a WorkflowEngine using a caller-supplied
// WorkflowStore. Use this when you need a HybridWorkflowStore (file store +
// SQLite). db is still required for the connections store.
func NewWorkflowEngineWithStore(store WorkflowStore, db *sql.DB, scheduler SchedulerInterface, registry *NodeTypeRegistry, cfg EngineConfig, logger zerolog.Logger) *WorkflowEngine {
	if err := applyEngineDefaults(&cfg); err != nil {
		// Invalid MONOAGENT_WEBHOOK_ADDR: applyEngineDefaults has already
		// fallen back to the config value / loopback default, so the engine
		// still starts — surfacing the error loudly rather than dying.
		logger.Error().Err(err).Msg("engine: webhook address override rejected, using config/default instead")
	}
	connStore := connections.NewStore(db)
	webhookServer := NewWebhookServer(cfg.WebhookAddr, logger)
	// No default profile: an engine built without one (the daemon) must set
	// AllowAllProfiles; any other use fails with ErrNoProfile.
	profileID := cfg.ProfileID
	e := &WorkflowEngine{
		store:            store,
		connStore:        connStore,
		registry:         registry,
		webhookServer:    webhookServer,
		scheduler:        scheduler,
		expr:             NewExpressionEngine(),
		logger:           logger,
		pruneInterval:    cfg.PruneInterval,
		maxExecHistory:   cfg.MaxExecHistory,
		profileID:        profileID,
		allowAllProfiles: cfg.AllowAllProfiles,
	}
	e.triggerMgr = NewTriggerManager(store, webhookServer, scheduler,
		func(workflowID string, nodeID string, items []Item) { e.handleTrigger(workflowID, nodeID, items) },
		logger,
	)
	e.triggerMgr.RegisterProvider(LocalFileTriggerType, localFileSource{})
	e.queue = NewExecutionQueue(cfg.QueueCapacity, cfg.MaxConcurrent,
		func(ctx context.Context, req ExecutionRequest) { e.handleExecution(ctx, req) },
		logger,
	)
	e.queue.claim = e.claimLocal
	e.wireWebhookRuns()
	e.wireWaitReplies()
	return e
}

// defaultWebhookAddr binds the webhook server to loopback so triggers aren't
// reachable from the LAN without auth; operators can opt into a wider bind
// via MONOAGENT_WEBHOOK_ADDR (e.g. "0.0.0.0:9321") or EngineConfig.WebhookAddr.
const defaultWebhookAddr = "127.0.0.1:9321"

// applyEngineDefaults fills zero-valued EngineConfig fields. WebhookAddr
// resolution order is env MONOAGENT_WEBHOOK_ADDR > cfg.WebhookAddr >
// defaultWebhookAddr. An env value that fails host:port validation returns an
// error and leaves the config/default value in place.
func applyEngineDefaults(cfg *EngineConfig) error {
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 3
	}
	if cfg.MaxConcurrent > 20 {
		cfg.MaxConcurrent = 20
	}
	if cfg.QueueCapacity <= 0 {
		cfg.QueueCapacity = 1000
	}
	if cfg.PruneInterval <= 0 {
		cfg.PruneInterval = time.Hour
	}
	if cfg.MaxExecHistory <= 0 {
		cfg.MaxExecHistory = 500
	}
	if envMax := strings.TrimSpace(os.Getenv("MONOAGENT_MAX_EXEC_HISTORY")); envMax != "" {
		if n, err := strconv.Atoi(envMax); err == nil && n > 0 {
			cfg.MaxExecHistory = n
		}
	}
	if cfg.WebhookAddr == "" {
		cfg.WebhookAddr = defaultWebhookAddr
	}
	if envAddr := strings.TrimSpace(os.Getenv("MONOAGENT_WEBHOOK_ADDR")); envAddr != "" {
		if _, _, err := net.SplitHostPort(envAddr); err != nil {
			return fmt.Errorf("invalid MONOAGENT_WEBHOOK_ADDR %q (want host:port, e.g. 0.0.0.0:9321): %w", envAddr, err)
		}
		cfg.WebhookAddr = envAddr
	}
	return nil
}

// liveEngines tracks every WorkflowEngine currently started in this process
// so RecoverStaleExecutions can distinguish genuinely active in-process runs
// from stale rows left behind by a previous process that happened to share
// os.Getpid() (such as PID 1 in a restarted Docker container).
var liveEngines sync.Map

// inProcessOwnedExecution reports whether any started WorkflowEngine in this
// process currently owns or is running executionID.
func inProcessOwnedExecution(executionID string) bool {
	if executionID == "" {
		return false
	}
	owned := false
	liveEngines.Range(func(k, _ interface{}) bool {
		eng, ok := k.(*WorkflowEngine)
		if !ok || eng == nil {
			return true
		}
		if _, found := eng.ownedExecs.Load(executionID); found {
			owned = true
			return false
		}
		if eng.queue != nil {
			for _, id := range eng.queue.RunningIDs() {
				if id == executionID {
					owned = true
					return false
				}
			}
		}
		return true
	})
	return owned
}

// Start initializes the engine: starts the queue workers, webhook server,
// recovers stale executions, re-registers triggers for active workflows,
// and starts the prune loop.
func (e *WorkflowEngine) Start(ctx context.Context) error {
	e.ctx, e.cancel = context.WithCancel(ctx)
	runParent := e.ctx
	if e.stopGrace > 0 {
		runParent = context.WithoutCancel(ctx)
	}
	var runCtx context.Context
	runCtx, e.runCancel = context.WithCancelCause(runParent)
	liveEngines.Store(e, struct{}{})

	// 1. Start webhook server. The webhook port is a single fixed port shared by
	// every monoagent process, so a second engine (a CLI run started while the
	// daemon or the app is up) can never bind it. That must not stop the engine:
	// webhook deliveries are already being served by whoever owns the port, and
	// everything else — manual runs, schedules, node execution — is unaffected.
	// A background loop keeps retrying the bind so this engine takes over
	// webhook serving as soon as the current owner exits.
	if err := e.webhookServer.Start(); err != nil {
		if !isAddrInUse(err) {
			return fmt.Errorf("engine: start webhook server: %w", err)
		}
		// Expected for a one-shot command while the daemon serves webhooks,
		// so only the daemon warns.
		ev := e.logger.Debug()
		if e.allowAllProfiles {
			ev = e.logger.Warn()
		}
		ev.Err(err).Str("addr", e.webhookServer.addr).
			Msg("engine: webhook port already in use by another monoagent process — this engine will not serve webhooks yet, retrying every 30s, everything else runs normally")
		go e.webhookRetryLoop(e.ctx)
	}

	// 2. Start queue workers.
	e.queue.startWith(e.ctx, runCtx)

	// 3. Recover stale executions left over from a prior crash or restart.
	recoveredIDs, err := e.store.RecoverStaleExecutions(e.ctx)
	if err != nil {
		e.logger.Warn().Err(err).Msg("engine: failed to recover stale executions")
	}

	// 3a. Reject HIL items orphaned by a crash — their execution is no longer
	// running, so their in-process waiter is gone and approving them is a no-op.
	// This clears zombie 'pending' rows from the approvals queue.
	if db := e.store.RawDB(); db != nil {
		if _, err := db.ExecContext(e.ctx,
			`UPDATE hil_pending SET status='rejected', updated_at=CURRENT_TIMESTAMP
			 WHERE status='pending' AND execution_id IN (
			     SELECT id FROM workflow_executions WHERE status NOT IN ('RUNNING','QUEUED','WAITING'))`,
		); err != nil {
			e.logger.Warn().Err(err).Msg("engine: failed to clean up orphaned HIL items")
		}
		_ = commsync.SetStatusForRejected(e.ctx, db)
		if n, err := commsync.SweepStaleSending(e.ctx, db, time.Now()); err != nil {
			e.logger.Warn().Err(err).Msg("engine: failed to end abandoned sending messages")
		} else if n > 0 {
			e.logger.Warn().Int("messages", n).Msg("engine: ended messages left in 'sending' by a crash as failed (outcome unknown)")
		}
	}

	// 4. Re-register triggers for all active workflows in this engine's
	// profile — but only for a long-running daemon-style engine.
	// AllowAllProfiles is already the documented signal for "this is the
	// long-running daemon process that keeps every active workflow's
	// triggers alive" (see EngineConfig.AllowAllProfiles); reuse it here
	// rather than adding a second flag with the same meaning. Without this
	// guard, every one-shot engine.Start() call (`workflow run`, `activate`,
	// `deactivate`, `delete`, `templates run` — none of which need any
	// workflow's trigger *other* than the one they explicitly
	// activate/deactivate themselves) would re-register every other active
	// workflow's schedule/webhook trigger into its own short-lived
	// TriggerManager and robfig/cron scheduler instance. Each
	// scheduler instance is fully process-local with no cross-process
	// guard for schedule ticks, so if a tick landed while both the daemon
	// and the one-shot process had the same trigger registered, both would
	// independently create an execution for it — a real-world duplicate
	// side effect for whatever the workflow does.
	if e.allowAllProfiles {
		if err := e.reregisterTriggers(e.ctx); err != nil {
			e.logger.Warn().Err(err).Msg("engine: failed to re-register some triggers on startup")
		}
	}

	// 5. Start prune, resume, and stale-RUNNING reaper loops.
	go e.pruneLoop(e.ctx)
	go e.resumeLoop(e.ctx)
	go e.staleReapLoop(e.ctx)

	// 6. Cancel what is in flight when monoes.me refuses the account (spec
	// section 6.4). Registered here, so every process that runs an engine has it.
	e.watchAccount()

	e.logger.Info().Msg("workflow engine started")

	// Fire error workflows and finish hooks for any runs recovered as FAILED
	// by this daemon engine on startup.
	if e.allowAllProfiles && len(recoveredIDs) > 0 {
		for _, id := range recoveredIDs {
			e.recordFinishedClass(id, "FAILED", "recovered: process restart")
			e.afterExecutionFinished(e.logger, id, "FAILED", "recovered: process restart")
		}
	}
	return nil
}

// ErrEngineStopping is why a run in flight when the daemon (an engine with a
// stop grace) stops ends CANCELLED: context.Cause of its context.
var ErrEngineStopping = errors.New("daemon stopping: the run was in flight when monoagent shut down")

// ErrRunTimeout is why a run in flight when a caller's wait timeout elapses
// ends CANCELLED: context.Cause of its context.
var ErrRunTimeout = errors.New("timed out")

type runTimeoutError struct {
	d time.Duration
}

func (e runTimeoutError) Error() string {
	if e.d > 0 {
		return fmt.Sprintf("timed out after %s", e.d)
	}
	return ErrRunTimeout.Error()
}

func (e runTimeoutError) Unwrap() []error {
	return []error{ErrRunTimeout, ErrExecutionCancelled}
}

// RunTimeoutError returns a cancel cause for an in-process run stopped because
// its wait timeout elapsed. It unwraps to both ErrRunTimeout and
// ErrExecutionCancelled so the execution and any in-flight node record the
// timeout instead of ErrEngineStopping.
func RunTimeoutError(d time.Duration) error {
	return runTimeoutError{d: d}
}

// SetStopGrace gives the executions in flight when Stop is called up to
// grace to finish by themselves; the rest then end CANCELLED with
// ErrEngineStopping. Without it (0, one-shot commands) Stop cancels them at
// once. Call before Start.
func (e *WorkflowEngine) SetStopGrace(grace time.Duration) { e.stopGrace = grace }

// Stop gracefully shuts down all components.
func (e *WorkflowEngine) Stop() error {
	return e.StopWithCause(ErrEngineStopping)
}

// StopWithCause gracefully shuts down all components, cancelling any
// still-running executions with cause (defaults to ErrEngineStopping when nil).
func (e *WorkflowEngine) StopWithCause(cause error) error {
	if cause == nil {
		cause = ErrEngineStopping
	}
	defer liveEngines.Delete(e)
	e.logger.Info().Msg("workflow engine stopping")

	// Without a stop grace, runCtx's parent is e.ctx: cancel runCtx with cause
	// first so context.Cause(runCtx) preserves cause instead of e.ctx's plain
	// context.Canceled.
	if e.stopGrace <= 0 && e.runCancel != nil {
		e.runCancel(cause)
	}

	// Signal all goroutines driven by e.ctx: the loops and the queue's
	// dispatcher, and without a stop grace the executions too.
	if e.cancel != nil {
		e.cancel()
	}

	// End the chat watches first, so that the chats deregistering next
	// doesn't read to them as an edit.
	e.webhookServer.endWatches()

	// Deactivate all triggers (stops cron jobs and deregisters webhooks).
	e.triggerMgr.DeactivateAll()

	// Runs in flight get the stop grace to finish; requests still queued
	// stay QUEUED for the next engine to adopt.
	if e.stopGrace > 0 && e.runCancel != nil && !e.queue.waitRuns(e.stopGrace) {
		e.logger.Warn().Str("grace", e.stopGrace.String()).
			Msg("engine: runs still in flight after the stop grace; cancelling them")
	}
	if e.runCancel != nil {
		e.runCancel(cause)
	}

	// Stop the queue — drains in-flight work with a bounded 15s grace period
	// (handlers that ignore cancellation past the grace are abandoned).
	e.queue.Stop()

	// Shut down the webhook HTTP server.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := e.webhookServer.Stop(shutdownCtx); err != nil {
		e.logger.Warn().Err(err).Msg("engine: webhook server shutdown error")
	}

	e.logger.Info().Msg("workflow engine stopped")
	return nil
}

// Scheduler returns the scheduler this engine was built with (may be nil in
// tests). Long-lived processes (the daemon) should Stop it after engine Stop.
func (e *WorkflowEngine) Scheduler() SchedulerInterface { return e.scheduler }

// ScheduledRuns lists the registered schedule triggers and their next fire time.
func (e *WorkflowEngine) ScheduledRuns() []ScheduledRun {
	if e.triggerMgr == nil {
		return nil
	}
	return e.triggerMgr.ScheduledRuns()
}

// SetTraceAdmitter lets webhook runs continue a chain from a signed
// X-Monoagent-Trace header, recording each such crossing through fn (see
// WebhookServer.SetTraceAdmitter). The daemon wires it to the org ledger.
func (e *WorkflowEngine) SetTraceAdmitter(fn TraceAdmitter) {
	e.webhookServer.SetTraceAdmitter(fn)
}
