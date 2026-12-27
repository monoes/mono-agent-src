// Package org provides a workflow node that runs a monomind agent
// organization as one step in an automation and waits for it to finish.
package org

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/orgbridge"
	"github.com/monoes/mono-agent/internal/workflow"
)

var templatePattern = regexp.MustCompile(`\{\{\$json\.(\w+)\}\}`)

// orgStatus mirrors the fields of `monomind org status <name> --format
// json` that this node cares about (org.ts:740-784's statusAction
// response) — everything else in that payload is opaque and unused here.
type orgStatus struct {
	Status   string `json:"status"`
	ClosedBy string `json:"closed_by"`
	Error    string `json:"error"`
	Run      string `json:"run"`
}

// OrgRunNode starts (or resumes waiting on) a monomind org run and pauses
// the workflow execution until the org's boss/root role signals
// completion. "closed_by == org-complete" is, by construction on the
// monomind side, only ever set by the boss role's org_complete tool call
// (that tool is only registered on the boss role's session) — so this
// node's completion is inherently gated on the boss role, with no extra
// role-detection logic needed here.
//
// Config fields:
//
//	"org_name"   (string, required): the target org's name.
//	"task"       (string): initial message/goal override for this run.
//	  Supports {{$json.FIELD}} placeholders, expanded from the first input
//	  item — one org run corresponds to one node invocation, not one per item
//	  unless execute_once_per_item is on: then each item gets its own run,
//	  one after the other.
//	"output_key" (string): key to store the run report under (default "org_result").
//	"exclusive" (bool, default false): refuse when the org is already running a
//	  run this node call did not start, instead of joining it (C-8).
//
//	"wait" (bool, default true): false returns as soon as the run has started,
//	  with the org's status, instead of pausing until it completes.
//
// Scheduler ownership: a workflow schedule firing this node for an org that
// has its own `schedule` while monomind's `org serve` is live yields (the item
// passes through with _org_skipped); monomind fires that org, not the workflow.
//
// Resilience: the node joins a running org, or else starts a run, and saves
// that run's id in its node state (runWatch), which survives a restart. Only
// that run's end completes or fails the node: an earlier run's end, still in
// `org status`, is ignored. monomind gives no run id at start, so the started
// run is the first new one `org status` shows. A watched run that failed is
// never taken up again: the node's retry_policy starts a new one, at most
// max_retries times, unless it was stopped by hand.
type OrgRunNode struct{}

// orgRunPollWindow is how long a paused org.run waits before the engine's
// resume poll checks the org again; the bridge wakes it at once when the
// org's run ends (C-33).
const orgRunPollWindow = 30 * time.Second

func (n *OrgRunNode) Type() string { return "org.run" }

func (n *OrgRunNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	orgName := configString(config, "org_name", "")
	if orgName == "" {
		return nil, fmt.Errorf("%w: org.run node requires \"org_name\"", workflow.ErrInvalidConfig)
	}
	taskTemplate := configString(config, "task", "")
	outputKey := configString(config, "output_key", "org_result")

	exclusive := configBool(config, "exclusive", false)
	wait := configBool(config, "wait", true)

	env, err := resolveOrgEnv(ctx, "org.run")
	if err != nil {
		return nil, err
	}
	root := env.root
	ledger := orgbridge.NewLedger(env.db)
	startedHere, _ := ledger.HasCrossing(ctx, input.ExecutionID, orgbridge.DirWorkflowOut, orgName)
	at, before := nodeRecords(ctx, env.db, input.ExecutionID, input.NodeID)
	dropEarlierPasses(ctx, at, before)
	itemKey := "" // set when the node runs once per item
	if len(input.ItemKeys) > 0 {
		itemKey = input.ItemKeys[0]
	}
	watch := loadRunWatch(ctx, orgName, itemKey, input.RunIndex)
	// An older monoagent paused without saving a watch.
	oldPause := workflow.NodeStateFromContext(ctx) == nil && before == "PAUSED"
	// An ended watch is never followed again: a retry (the same node record)
	// starts a new run, and a resume that runs a failed item again fails it.
	fails, failedRun := 0, ""
	if watch != nil && watch.Err != "" {
		if watch.At != at {
			return nil, workflow.Permanent(errors.New(watch.Err))
		}
		fails, failedRun = watch.Fails, watch.Run
	}
	// A resumed execution must keep waiting on the run it already watches.
	if watch == nil && !oldPause && !startedHere && monomindOwnsSchedule(ctx, root, orgName) {
		out := copyItemJSON(firstItem(input.Items))
		out["_org_skipped"] = "monomind org serve already schedules " + orgName + " (one scheduler per org)"
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{{JSON: out}}}}, nil
	}
	raw, st, err := readOrgStatus(ctx, root, orgName)
	if err != nil {
		return nil, fmt.Errorf("org.run (%s): %w", orgName, err)
	}
	if watch != nil && watch.Err == "" {
		watch.At = at
		return watch.follow(ctx, root, input, outputKey, st, workflow.MaxRetries(config))
	}

	switch {
	case st.Status == "running" && failedRun != "" && st.Run == failedRun:
		return nil, fmt.Errorf("org.run (%s): run %s failed and the org has not stopped yet", orgName, failedRun)

	case st.Status == "running":
		// A watched run returned above. Here only an older monoagent's pause
		// may join a run that this execution started.
		if exclusive && !(oldPause && startedHere) {
			return nil, fmt.Errorf("org.run (%s): the org is already running a run this node did not start (exclusive is on)", orgName)
		}
		if !wait {
			return startedOutput(input, outputKey, orgName, raw), nil
		}
		if st.Run == "" {
			return nil, errNoRunID(orgName)
		}
		saveRunWatch(ctx, &runWatch{Org: orgName, Item: itemKey, Index: input.RunIndex, Run: st.Run, At: at, Fails: fails})

	case oldPause:
		return nil, fmt.Errorf("org.run (%s): an older monoagent paused this execution without saving which run it waited on; see `monomind org report %s`, then run the workflow again", orgName, orgName)

	default:
		item := firstItem(input.Items)
		adm, err := ledger.Admit(ctx, orgbridge.Call{
			ProfileID: env.profileID, Trace: incomingTrace(ctx, item), Direction: orgbridge.DirWorkflowOut,
			OrgName: orgName, WorkflowID: input.WorkflowID, ExecutionID: input.ExecutionID,
		}, orgLimits(root, orgName))
		if err != nil {
			return nil, fmt.Errorf("org.run (%s): %w", orgName, err)
		}
		if !adm.OK() {
			return nil, fmt.Errorf("org.run (%s): refused by loop control: %s", orgName, adm.Reason)
		}
		task := expandTemplate(taskTemplate, item)
		if task != "" {
			task = orgbridge.WithTrace(task, adm.Trace)
		}
		if err := monomind.OrgRunStart(ctx, root, orgName, task); err != nil {
			_ = ledger.SetStatus(ctx, adm.ID, orgbridge.StatusError)
			return nil, fmt.Errorf("org.run (%s): %w", orgName, monomind.MarkNotSetup(err))
		}
		if !wait {
			return startedOutput(input, outputKey, orgName, nil), nil
		}
		started := &runWatch{Org: orgName, Item: itemKey, Index: input.RunIndex, Prev: st.Run, Since: time.Now(), At: at, Fails: fails}
		// Pin the run now when its record is already there, so a later run
		// cannot be taken for it. A failed read is retried on resume.
		if _, now, err := readOrgStatus(ctx, root, orgName); err == nil && now.Run != st.Run {
			started.Run = now.Run
		}
		saveRunWatch(ctx, started)
	}
	return nil, workflow.PauseFor(orgRunPollWindow, "waiting for org "+orgName)
}

// readOrgStatus is `org status <name>`, raw and parsed.
func readOrgStatus(ctx context.Context, root, orgName string) (json.RawMessage, orgStatus, error) {
	var st orgStatus
	raw, err := monomind.OrgStatus(ctx, root, orgName)
	if err != nil {
		return nil, st, monomind.MarkNotSetup(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, st, fmt.Errorf("unreadable status: %w", err)
	}
	return raw, st, nil
}

// startedOutput is org.run's result with wait:false.
func startedOutput(input workflow.NodeInput, outputKey, orgName string, status json.RawMessage) []workflow.NodeOutput {
	out := copyItemJSON(firstItem(input.Items))
	result := map[string]interface{}{"org": orgName, "started": true}
	if len(status) > 0 {
		var v interface{}
		if json.Unmarshal(status, &v) == nil {
			result["status"] = v
		}
	}
	out[outputKey] = result
	return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{{JSON: out}}}}
}

func firstItem(items []workflow.Item) workflow.Item {
	if len(items) == 0 {
		return workflow.Item{}
	}
	return items[0]
}

// expandTemplate replaces {{$json.KEY}} placeholders in template with values from item.JSON.
func expandTemplate(template string, item workflow.Item) string {
	return templatePattern.ReplaceAllStringFunc(template, func(match string) string {
		parts := templatePattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return match
		}
		val, ok := item.JSON[parts[1]]
		if !ok {
			return match
		}
		return fmt.Sprintf("%v", val)
	})
}

// configString extracts a non-empty string value from config.
func configString(config map[string]interface{}, key, defaultVal string) string {
	if v, ok := config[key]; ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return defaultVal
}

// copyItemJSON creates a shallow copy of an item's JSON map.
func copyItemJSON(item workflow.Item) map[string]interface{} {
	m := make(map[string]interface{}, len(item.JSON)+2)
	for k, v := range item.JSON {
		m[k] = v
	}
	return m
}

// RegisterAll registers the org node types into the given registry.
func RegisterAll(r *workflow.NodeTypeRegistry) {
	r.Register("org.run", func() workflow.NodeExecutor { return &OrgRunNode{} })
	r.Register("org.send", func() workflow.NodeExecutor { return &OrgSendNode{} })
	r.Register("org.ask", func() workflow.NodeExecutor { return &OrgAskNode{} })
}
