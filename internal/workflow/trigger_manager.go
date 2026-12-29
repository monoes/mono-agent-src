package workflow

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog"
)

// SchedulerInterface abstracts the scheduler for testability.
type SchedulerInterface interface {
	AddWorkflowJob(spec string, fn func()) (cron.EntryID, error)
	RemoveJob(id cron.EntryID)
}

// NextRunner is implemented by schedulers that can report when an entry
// fires next (internal/scheduler does).
type NextRunner interface {
	NextRun(id cron.EntryID) time.Time
}

// ScheduledRun is one registered schedule trigger and when it fires next.
type ScheduledRun struct {
	WorkflowID string
	NodeID     string
	Next       time.Time
}

// ScheduledRuns lists the registered schedule triggers with their real next
// fire time, soonest first — what the daemon publishes in its heartbeat.
func (tm *TriggerManager) ScheduledRuns() []ScheduledRun {
	nr, ok := tm.scheduler.(NextRunner)
	if !ok {
		return nil
	}
	tm.mu.Lock()
	var out []ScheduledRun
	for wfID, nodes := range tm.active {
		for nodeID, e := range nodes {
			if e.kind != "schedule" {
				continue
			}
			out = append(out, ScheduledRun{WorkflowID: wfID, NodeID: nodeID, Next: nr.NextRun(e.cronID)})
		}
	}
	tm.mu.Unlock()
	kept := out[:0]
	for _, r := range out {
		if !r.Next.IsZero() {
			kept = append(kept, r)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Next.Before(kept[j].Next) })
	return kept
}

// triggerEntry holds state for an active trigger registration.
// For schedule triggers it holds the cron EntryID; for webhook triggers the path.
type triggerEntry struct {
	kind        string // "schedule", "webhook", or "provider"
	cronID      cron.EntryID
	webhookPath string
	deactivate  func()            // provider entries
	schedule    *scheduleFirePlan // schedule entries: overlap policy + guarded fire
	app         *appHookState     // webhook entries registered with an app's API
}

// TriggerManager activates and deactivates triggers for workflows.
// It coordinates three trigger types: manual (no-op), schedule, and webhook.
type TriggerManager struct {
	store         WorkflowStore
	webhookServer *WebhookServer
	scheduler     SchedulerInterface
	triggerFn     func(workflowID string, nodeID string, items []Item)
	mu            sync.Mutex
	active        map[string]map[string]*triggerEntry // workflowID → nodeID → entry
	fingerprints  map[string]string                   // workflowID → triggerFingerprint registered
	profiles      map[string]string                   // workflowID → profileID for secret resolution
	providers     map[string]TriggerSource            // node type → provider
	apps          appWebhookDeps                      // app webhook registration (webhook_appactivate.go)
	renewFails    appRenewFailures                    // app webhook renewal retries (webhook_renew.go)
	logger        zerolog.Logger
}

// NewTriggerManager creates a TriggerManager.
// triggerFn is called when any trigger fires with the workflowID, nodeID, and initial items.
func NewTriggerManager(
	store WorkflowStore,
	webhookServer *WebhookServer,
	scheduler SchedulerInterface,
	triggerFn func(workflowID string, nodeID string, items []Item),
	logger zerolog.Logger,
) *TriggerManager {
	return &TriggerManager{
		store:         store,
		webhookServer: webhookServer,
		scheduler:     scheduler,
		triggerFn:     triggerFn,
		active:        make(map[string]map[string]*triggerEntry),
		fingerprints:  make(map[string]string),
		profiles:      make(map[string]string),
		providers:     make(map[string]TriggerSource),
		apps:          appWebhookDeps{store: &appWebhookStore{}},
		logger:        logger,
	}
}

// RegisterProvider routes trigger nodes of nodeType to p.
func (tm *TriggerManager) RegisterProvider(nodeType string, p TriggerSource) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.providers[nodeType] = p
}

// activateProvider registers a provider-backed trigger node.
func (tm *TriggerManager) activateProvider(w *Workflow, node *WorkflowNode, p TriggerSource) error {
	if node.Config == nil {
		if err := node.ParseConfig(); err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
	}
	// Claim the slot before activating, so only one caller ever reaches
	// p.Activate for a node. Activating first and discarding the loser's
	// registration is not safe: a provider may key its registry by workflow
	// ID (trigger.org does), and then the loser's stop() tears down the
	// winner's registration, leaving tm.active populated and the provider
	// empty.
	tm.mu.Lock()
	if tm.active[w.ID] == nil {
		tm.active[w.ID] = make(map[string]*triggerEntry)
	}
	if _, exists := tm.active[w.ID][node.ID]; exists {
		tm.mu.Unlock()
		return nil
	}
	entry := &triggerEntry{kind: "provider"}
	tm.active[w.ID][node.ID] = entry
	tm.mu.Unlock()

	wfID, nID := w.ID, node.ID
	stop, err := p.Activate(w, node, func(items []Item) { tm.triggerFn(wfID, nID, items) })
	if err != nil {
		tm.mu.Lock()
		if tm.active[w.ID][node.ID] == entry {
			delete(tm.active[w.ID], node.ID)
			if len(tm.active[w.ID]) == 0 {
				delete(tm.active, w.ID)
			}
		}
		tm.mu.Unlock()
		return err
	}

	tm.mu.Lock()
	defer tm.mu.Unlock()
	if tm.active[w.ID][node.ID] != entry {
		// Deactivated while we were activating — the teardown could not see
		// a stop function yet, so undo the registration here.
		if stop != nil {
			stop()
		}
		return nil
	}
	entry.deactivate = stop
	tm.logger.Info().Str("workflow_id", w.ID).Str("node_id", node.ID).Str("type", node.Type).Msg("provider trigger activated")
	return nil
}

// ActivateWorkflow registers all trigger nodes in the given workflow.
// It is idempotent: nodes already registered are skipped. The first
// activation's trigger fingerprint is what Fingerprint reports until the
// workflow is deactivated.
func (tm *TriggerManager) ActivateWorkflow(ctx context.Context, w *Workflow) error {
	var errs []error
	fp := triggerFingerprint(w)
	tm.mu.Lock()
	if _, ok := tm.fingerprints[w.ID]; !ok {
		tm.fingerprints[w.ID] = fp
	}
	if tm.profiles == nil {
		tm.profiles = make(map[string]string)
	}
	tm.profiles[w.ID] = w.ProfileID
	tm.mu.Unlock()

	for i := range w.Nodes {
		node := &w.Nodes[i]

		if node.Disabled {
			continue
		}

		switch node.Type {
		case "trigger.manual":
			// Manual triggers are fired by direct API call — nothing to register.
			tm.logger.Debug().
				Str("workflow_id", w.ID).
				Str("node_id", node.ID).
				Msg("manual trigger: no background registration needed")

		case "trigger.schedule":
			if err := tm.activateSchedule(w.ID, node); err != nil {
				errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
			}

		case "trigger.webhook":
			if err := tm.activateWebhookNode(ctx, w, node); err != nil {
				errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
			}

		case TriggerNodeTypeForm:
			if err := tm.activateForm(w, node); err != nil {
				errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
			}

		case TriggerNodeTypeChat:
			if err := tm.activateChat(w.ID, node); err != nil {
				errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
			}

		default:
			tm.mu.Lock()
			p := tm.providers[node.Type]
			tm.mu.Unlock()
			if p != nil {
				if err := tm.activateProvider(w, node, p); err != nil {
					errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
				}
			} else if WebhookRegistrarFor(node.Type) != nil {
				if err := tm.activateWebhookNode(ctx, w, node); err != nil {
					errs = append(errs, fmt.Errorf("node %s (%s): %w", node.ID, node.Type, err))
				}
			}
		}
	}

	if len(errs) > 0 {
		combined := errs[0]
		for _, e := range errs[1:] {
			combined = fmt.Errorf("%w; %v", combined, e)
		}
		return combined
	}
	return nil
}

// scheduleParser parses specs the way internal/scheduler's cron instance
// does (6 fields, seconds first, descriptors, CRON_TZ prefix).
var scheduleParser = cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// scheduleSpec builds a trigger.schedule node's cron spec from its config.
func scheduleSpec(cfg map[string]interface{}) (string, error) {
	spec, ok := cfg["cron"].(string)
	if !ok || spec == "" {
		return "", fmt.Errorf("trigger.schedule: missing or invalid \"cron\" field in config")
	}
	// Always pin the timezone — the underlying cron instance evaluates specs
	// in time.Local when no CRON_TZ prefix is present, so a default-UTC
	// schedule would silently fire at local time on non-UTC hosts.
	tz, _ := cfg["timezone"].(string)
	if tz == "" {
		tz = "UTC"
	}
	return fmt.Sprintf("CRON_TZ=%s %s", tz, spec), nil
}

// activateSchedule registers a cron job for a trigger.schedule node.
func (tm *TriggerManager) activateSchedule(workflowID string, node *WorkflowNode) error {
	key := node.ID

	// Parse config outside the lock — no shared state involved.
	if node.Config == nil {
		if err := node.ParseConfig(); err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
	}

	spec, err := scheduleSpec(node.Config)
	if err != nil {
		return err
	}

	policy, err := parseSchedulePolicy(node.Config)
	if err != nil {
		return err
	}
	plan := tm.newScheduleFirePlan(workflowID, node.ID, policy)

	// Hold the mutex through the entire check-then-act to prevent TOCTOU races.
	tm.mu.Lock()
	if tm.active[workflowID] != nil {
		if _, exists := tm.active[workflowID][key]; exists {
			tm.mu.Unlock()
			tm.logger.Debug().
				Str("workflow_id", workflowID).
				Str("node_id", node.ID).
				Msg("schedule trigger already active, skipping")
			return nil
		}
	}

	entryID, err := tm.scheduler.AddWorkflowJob(spec, func() {
		plan.fire(scheduleItems(time.Now(), false))
	})
	if err != nil {
		tm.mu.Unlock()
		return fmt.Errorf("add cron job with spec %q: %w", spec, err)
	}

	if tm.active[workflowID] == nil {
		tm.active[workflowID] = make(map[string]*triggerEntry)
	}
	tm.active[workflowID][key] = &triggerEntry{
		kind:     "schedule",
		cronID:   entryID,
		schedule: plan,
	}
	tm.mu.Unlock()

	tm.logger.Info().
		Str("workflow_id", workflowID).
		Str("node_id", node.ID).
		Str("cron", spec).
		Msg("schedule trigger activated")

	return nil
}

func (tm *TriggerManager) secretDB() *sql.DB {
	if deps := tm.appDeps(); deps.store != nil && deps.store.db != nil {
		return deps.store.db
	}
	if r, ok := tm.store.(interface{ RawDB() *sql.DB }); ok {
		return r.RawDB()
	}
	return nil
}

func (tm *TriggerManager) workflowProfileID(workflowID string) string {
	tm.mu.Lock()
	p := tm.profiles[workflowID]
	tm.mu.Unlock()
	if p != "" {
		return p
	}
	if tm.store != nil {
		if w, err := tm.store.GetWorkflow(context.Background(), workflowID); err == nil && w != nil && w.ProfileID != "" {
			return w.ProfileID
		}
	}
	return ""
}

func (tm *TriggerManager) resolveWebhookSecret(ctx context.Context, profileID, field, val string) (string, error) {
	if !strings.HasPrefix(val, "@secret:") {
		return val, nil
	}
	if profileID == "" {
		return "", fmt.Errorf("trigger.webhook: %s %q: workflow has no profile_id to resolve secret", field, val)
	}
	db := tm.secretDB()
	if db == nil {
		return "", fmt.Errorf("trigger.webhook: %s %q: no vault database available to resolve secret", field, val)
	}
	resolved, err := secrets.Resolve(ctx, db, profileID, val)
	if err != nil {
		return "", fmt.Errorf("trigger.webhook: %s: %w", field, err)
	}
	if resolved == "" {
		return "", fmt.Errorf("trigger.webhook: %s %q resolved to an empty value", field, val)
	}
	return resolved, nil
}

// registerWebhookRoute registers a webhook route for a trigger.webhook node
// (or a node type with an app registrar, whose path defaults to
// defaultPath). verify, when set, checks each delivery. It returns the path
// and whether the route was added (false: the node was already active).
func (tm *TriggerManager) registerWebhookRoute(workflowID string, node *WorkflowNode, defaultPath string, verify func(http.Header, []byte) error) (string, bool, error) {
	key := node.ID

	// Parse config outside the lock — no shared state involved.
	if node.Config == nil {
		if err := node.ParseConfig(); err != nil {
			return "", false, fmt.Errorf("parse config: %w", err)
		}
	}

	path, ok := node.Config["path"].(string)
	if !ok || path == "" {
		path = defaultPath
	}
	if path == "" {
		return "", false, fmt.Errorf("trigger.webhook: missing or invalid \"path\" field in config")
	}

	method, _ := node.Config["method"].(string)
	if method == "" {
		method = "POST"
	}

	hmacSecret, _ := node.Config["hmac_secret"].(string)
	authHeader, _ := node.Config["auth_header"].(string)
	authToken, _ := node.Config["auth_token"].(string)
	authHeader = strings.TrimSpace(authHeader)
	if authToken != "" && authHeader == "" {
		return "", false, fmt.Errorf("trigger.webhook: auth_token is set without auth_header")
	}
	profileID := tm.workflowProfileID(workflowID)
	var err error
	if authToken, err = tm.resolveWebhookSecret(context.Background(), profileID, "auth_token", authToken); err != nil {
		return "", false, err
	}
	if hmacSecret, err = tm.resolveWebhookSecret(context.Background(), profileID, "hmac_secret", hmacSecret); err != nil {
		return "", false, err
	}

	// Capture loop variables for the closure.
	wfID := workflowID
	nID := node.ID

	reg := &WebhookRegistration{
		WorkflowID: workflowID,
		NodeID:     node.ID,
		Path:       path,
		Method:     method,
		HMACSecret: hmacSecret,
		AuthHeader: authHeader,
		AuthToken:  authToken,
		TriggerFn: func(items []Item) {
			tm.triggerFn(wfID, nID, items)
		},
		Verify: verify,
	}
	if err := applyWebhookOptions(reg, node.Config); err != nil {
		return "", false, err
	}

	// Hold the mutex through the entire check-then-act to prevent TOCTOU races.
	tm.mu.Lock()
	if tm.active[workflowID] != nil {
		if _, exists := tm.active[workflowID][key]; exists {
			tm.mu.Unlock()
			tm.logger.Debug().
				Str("workflow_id", workflowID).
				Str("node_id", node.ID).
				Msg("webhook trigger already active, skipping")
			return path, false, nil
		}
	}

	if err := tm.webhookServer.Register(reg); err != nil {
		tm.mu.Unlock()
		return "", false, fmt.Errorf("register webhook path %q: %w", path, err)
	}

	if tm.active[workflowID] == nil {
		tm.active[workflowID] = make(map[string]*triggerEntry)
	}
	tm.active[workflowID][key] = &triggerEntry{
		kind:        "webhook",
		webhookPath: path,
	}
	tm.mu.Unlock()

	tm.logger.Info().
		Str("workflow_id", workflowID).
		Str("node_id", node.ID).
		Str("path", path).
		Str("method", method).
		Msg("webhook trigger activated")

	return path, true, nil
}

// DeactivateWorkflow removes all triggers for the given workflow.
// Ownership is per exact workflow ID, so a workflow named "a" can never tear
// down the triggers of an unrelated workflow whose ID merely starts with
// "a_" (e.g. "a_b").
func (tm *TriggerManager) DeactivateWorkflow(workflowID string) {
	tm.mu.Lock()
	delete(tm.fingerprints, workflowID)
	delete(tm.profiles, workflowID)
	entries := tm.active[workflowID]
	var apps []*appHookState
	for key, entry := range entries {
		tm.deactivateEntry(key, entry)
		if entry.app != nil {
			apps = append(apps, entry.app)
		}
	}
	delete(tm.active, workflowID)
	tm.mu.Unlock()

	// The vendor calls happen outside the lock. DeactivateAll (shutdown)
	// leaves app webhooks registered: the workflow is still active.
	for _, st := range apps {
		tm.unregisterAppHook(st)
	}
}

// DeactivateAll removes all triggers (called on shutdown).
func (tm *TriggerManager) DeactivateAll() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	for _, entries := range tm.active {
		for key, entry := range entries {
			tm.deactivateEntry(key, entry)
		}
	}
	// Clear the registry so a later ActivateWorkflow (an engine restarted in
	// the same process) registers triggers again instead of skipping them as
	// "already active".
	tm.active = make(map[string]map[string]*triggerEntry)
	tm.fingerprints = make(map[string]string)
	tm.profiles = make(map[string]string)
}

// deactivateEntry tears down a single trigger entry. Callers remove it from
// tm.active. Must be called with tm.mu held.
func (tm *TriggerManager) deactivateEntry(key string, entry *triggerEntry) {
	switch entry.kind {
	case "schedule":
		tm.scheduler.RemoveJob(entry.cronID)
		if entry.schedule != nil {
			entry.schedule.stop()
		}
		tm.logger.Info().
			Str("key", key).
			Msg("schedule trigger deactivated")

	case "webhook":
		tm.webhookServer.Deregister(entry.webhookPath)
		tm.logger.Info().
			Str("key", key).
			Str("path", entry.webhookPath).
			Msg("webhook trigger deactivated")

	case "form":
		tm.webhookServer.DeregisterForm(entry.webhookPath)
		tm.logger.Info().Str("key", key).Str("path", entry.webhookPath).Msg("form trigger deactivated")

	case "chat":
		tm.webhookServer.DeregisterChat(entry.webhookPath)
		tm.logger.Info().Str("key", key).Str("path", entry.webhookPath).Msg("chat trigger deactivated")

	case "provider":
		if entry.deactivate != nil {
			entry.deactivate()
		}
		tm.logger.Info().
			Str("key", key).
			Msg("provider trigger deactivated")
	}
}
