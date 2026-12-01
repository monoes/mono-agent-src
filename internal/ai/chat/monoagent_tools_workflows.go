package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/monoes/mono-agent/internal/noderegistry"
	"github.com/monoes/mono-agent/internal/workflow"
)

// ---------------------------------------------------------------------------
// Workflows
// ---------------------------------------------------------------------------

type workflowSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	IsActive    bool   `json:"is_active"`
	Version     int    `json:"version"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (mt *MonoagentTools) listWorkflows(string) (string, error) {
	rows, err := mt.db.Query(
		`SELECT id, name, COALESCE(description,''), is_active, version, created_at, updated_at
		 FROM workflows WHERE profile_id = ? ORDER BY updated_at DESC`,
		mt.ProfileID())
	if err != nil {
		return "", fmt.Errorf("query workflows: %w", err)
	}
	defer rows.Close()

	out := make([]workflowSummary, 0)
	for rows.Next() {
		var w workflowSummary
		if err := rows.Scan(&w.ID, &w.Name, &w.Description, &w.IsActive, &w.Version, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return "", fmt.Errorf("scan workflow: %w", err)
		}
		out = append(out, w)
	}
	return marshalJSON(map[string]interface{}{"workflows": out})
}

type workflowIDArgs struct {
	WorkflowID string `json:"workflow_id"`
}

func (mt *MonoagentTools) getWorkflow(args string) (string, error) {
	var a workflowIDArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}

	var w workflowSummary
	if err := mt.db.QueryRow(
		`SELECT id, name, COALESCE(description,''), is_active, version, created_at, updated_at
		 FROM workflows WHERE id = ?`, a.WorkflowID,
	).Scan(&w.ID, &w.Name, &w.Description, &w.IsActive, &w.Version, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return "", fmt.Errorf("query workflow: %w", err)
	}

	rows, err := mt.db.Query(
		`SELECT id, node_type, name, config, position_x, position_y, disabled
		 FROM workflow_nodes WHERE workflow_id = ?`, a.WorkflowID)
	if err != nil {
		return "", fmt.Errorf("query nodes: %w", err)
	}
	defer rows.Close()
	nodes := make([]nodeRow, 0)
	for rows.Next() {
		var n nodeRow
		var configStr string
		if err := rows.Scan(&n.ID, &n.NodeType, &n.Name, &configStr, &n.PositionX, &n.PositionY, &n.Disabled); err != nil {
			return "", fmt.Errorf("scan node: %w", err)
		}
		var cfg interface{}
		if configStr != "" {
			if err := json.Unmarshal([]byte(configStr), &cfg); err == nil {
				// Same redaction the canvas tools apply (tools.go) — node
				// configs can carry pasted api_key/token values, and this
				// result crosses the LLM boundary.
				n.Config = redactConfigSecrets(cfg)
			} else {
				n.Config = unreadableConfig // it may hold a credential no key names
			}
		} else {
			n.Config = map[string]interface{}{}
		}
		nodes = append(nodes, n)
	}

	connRows, err := mt.db.Query(
		`SELECT id, source_node_id, source_handle, target_node_id, target_handle, position
		 FROM workflow_connections WHERE workflow_id = ?`, a.WorkflowID)
	if err != nil {
		return "", fmt.Errorf("query connections: %w", err)
	}
	defer connRows.Close()
	connections := make([]connectionRow, 0)
	for connRows.Next() {
		var c connectionRow
		if err := connRows.Scan(&c.ID, &c.SourceNodeID, &c.SourceHandle, &c.TargetNodeID, &c.TargetHandle, &c.Position); err != nil {
			return "", fmt.Errorf("scan connection: %w", err)
		}
		connections = append(connections, c)
	}

	return marshalJSON(map[string]interface{}{
		"workflow":    w,
		"nodes":       nodes,
		"connections": connections,
	})
}

func (mt *MonoagentTools) deleteWorkflow(args string) (string, error) {
	var a workflowIDArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}

	// Snapshot everything user-authored that the delete removes (workflow
	// row, nodes, connections — run-history executions are logs, not
	// rebuildable content) and fail closed if the backup can't be written.
	tables := map[string][]map[string]interface{}{}
	var err error
	if tables["workflows"], err = snapshotRows(mt.db,
		`SELECT * FROM workflows WHERE id = ? AND profile_id = ?`,
		a.WorkflowID, mt.ProfileID()); err != nil {
		return "", fmt.Errorf("snapshot workflow: %w", err)
	}
	if len(tables["workflows"]) == 0 {
		return "", fmt.Errorf("workflow %s not found", a.WorkflowID)
	}
	if tables["workflow_nodes"], err = snapshotRows(mt.db,
		`SELECT * FROM workflow_nodes WHERE workflow_id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("snapshot nodes: %w", err)
	}
	if tables["workflow_connections"], err = snapshotRows(mt.db,
		`SELECT * FROM workflow_connections WHERE workflow_id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("snapshot connections: %w", err)
	}
	backupPath, err := saveMonoToolBackup("workflow", a.WorkflowID, "delete", tables)
	if err != nil {
		return "", fmt.Errorf("snapshot before delete: %w", err)
	}

	tx, err := mt.db.Begin()
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM workflow_connections WHERE workflow_id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("delete connections: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM workflow_nodes WHERE workflow_id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("delete nodes: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM workflow_executions WHERE workflow_id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("delete executions: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM workflows WHERE id = ?`, a.WorkflowID); err != nil {
		return "", fmt.Errorf("delete workflow: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	// Remove the workflow file too: otherwise the store still lists the
	// workflow (its file wins) after its rows are gone.
	if st := mt.workflowStore(); st != nil {
		if err := st.DeleteWorkflow(context.Background(), a.WorkflowID); err != nil {
			return "", fmt.Errorf("delete workflow file: %w", err)
		}
	}
	return marshalJSON(map[string]interface{}{"deleted_workflow_id": a.WorkflowID, "backup_path": backupPath})
}

type setWorkflowActiveArgs struct {
	WorkflowID string `json:"workflow_id"`
	Active     bool   `json:"active"`
}

func (mt *MonoagentTools) setWorkflowActive(args string) (string, error) {
	var a setWorkflowActiveArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if a.Active {
		if err := mt.armingRefusal("set_workflow_active"); err != nil {
			return "", err
		}
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	if st := mt.workflowStore(); st != nil {
		// The workflow file is the definition the engine reads; the
		// store updates it and its SQLite mirror together.
		note, err := setActiveNoted(context.Background(), st, a.WorkflowID, a.Active)
		if err != nil {
			return "", fmt.Errorf("update workflow: %w", err)
		}
		if note != "" {
			return marshalJSON(map[string]interface{}{"workflow_id": a.WorkflowID, "is_active": a.Active, "note": note})
		}
	} else if a.Active {
		// Switching on arms triggers, and only the workflow store checks that the operator approved
		// the definition: never with a raw UPDATE.
		return "", fmt.Errorf("update workflow: %w: activating needs the workflow store, which checks the approval", workflow.ErrApprovalRequired)
	} else if _, err := mt.db.Exec(
		`UPDATE workflows SET is_active = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		a.Active, a.WorkflowID); err != nil {
		return "", fmt.Errorf("update workflow: %w", err)
	}
	return marshalJSON(map[string]interface{}{"workflow_id": a.WorkflowID, "is_active": a.Active})
}

type runWorkflowArgs struct {
	WorkflowID string `json:"workflow_id"`
	Confirm    bool   `json:"confirm"`
	DryRun     bool   `json:"dry_run"`
}

// runWorkflowResult is run_workflow's answer; the ids come before the output,
// which a long run's result may be cut in.
type runWorkflowResult struct {
	ExecutionID string `json:"execution_id,omitempty"`
	WorkflowID  string `json:"workflow_id"`
	Ran         bool   `json:"ran"`
	Running     bool   `json:"running,omitempty"`
	DryRun      bool   `json:"dry_run,omitempty"`
	Note        string `json:"note,omitempty"`
	Output      string `json:"output,omitempty"`
}

// refuseRunInput refuses a run_workflow call that carries input. A run the
// chat starts of a workflow the user approved sends without a card, so data
// the model chose would pick the recipient and the text of any send reading
// it ({{ $json.* }}).
func refuseRunInput(args string) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &keys); err != nil {
		return fmt.Errorf("invalid args: %w", err)
	}
	for k := range keys {
		if strings.EqualFold(k, "input") {
			return fmt.Errorf("run_workflow takes no input: the chat cannot pass data into a run. Ask the user to run it with the input in the app or their terminal")
		}
	}
	return nil
}

// runStartedLine is the line `workflow run` prints as soon as it has a run.
var runStartedLine = regexp.MustCompile(`(?m)^Execution started: (\S+)`)

// runSelfExec is the exec boundary for the CLI calls a tool waits for — a
// package var so tests can stub subprocess execution without a real binary.
var runSelfExec = func(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = chatCallerEnv()
	return cmd.CombinedOutput()
}

// maxRunErrOutputBytes caps embedded subprocess output inside error
// strings so a chatty child can't balloon the error (and the model
// context it lands in).
const maxRunErrOutputBytes = 4 * 1024

// truncateRunErrOutput bounds embedded CombinedOutput text in errors.
func truncateRunErrOutput(s string) string {
	if len(s) <= maxRunErrOutputBytes {
		return s
	}
	return s[:maxRunErrOutputBytes] + "...[truncated]"
}

// maxRunOutputBytes bounds a finished run's output in the result: its start
// and its end, where the status is.
const maxRunOutputBytes = 24 * 1024

func truncateRunOutput(s string) string {
	if len(s) <= maxRunOutputBytes {
		return s
	}
	const head = maxRunOutputBytes / 6
	return strings.ToValidUTF8(s[:head], "") + "\n...[truncated]...\n" + strings.ToValidUTF8(s[len(s)-(maxRunOutputBytes-head):], "")
}

// maxRunExecTimeout caps the subprocess lifetime of a CLI call a tool waits
// for. The effective timeout is min(maxRunExecTimeout, remaining ctx
// deadline) so the child never outlives the OnToolCall context it derives
// from. A workflow run is not one: see runDetached.
const maxRunExecTimeout = 2 * time.Minute

// runExecTimeoutCtx derives the child's context: from the caller's ctx
// (never Background), bounded by maxRunExecTimeout. An already-expired or
// cancelled caller ctx refuses before anything is spawned.
func runExecTimeoutCtx(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	timeout := maxRunExecTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			if remaining <= 0 {
				return nil, nil, ctx.Err()
			}
			timeout = remaining
		}
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	return cctx, cancel, nil
}

func (mt *MonoagentTools) runWorkflow(ctx context.Context, args string) (string, error) {
	var a runWorkflowArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := refuseRunInput(args); err != nil {
		return "", err
	}
	if err := mt.checkRunGate("run_workflow"); err != nil {
		return "", err
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	if !a.Confirm && !a.DryRun {
		return marshalJSON(map[string]interface{}{
			"would_run":   true,
			"workflow_id": a.WorkflowID,
			"note":        "this would trigger a real workflow run; call again with confirm:true to actually execute it",
		})
	}
	if mt.selfBin == "" {
		return "", fmt.Errorf("run_workflow: execution is unavailable in this session")
	}
	command := []string{"workflow", "run", a.WorkflowID, "--profile", mt.ProfileID()}
	if a.DryRun {
		return mt.dryRunWorkflow(ctx, a.WorkflowID, command)
	}
	out, finished, err := runDetached(ctx, runWindow(ctx), mt.selfBin, command...)
	res := runWorkflowResult{WorkflowID: a.WorkflowID}
	if m := runStartedLine.FindSubmatch(out); m != nil {
		res.ExecutionID = string(m[1])
	}
	if err != nil {
		of := ""
		if res.ExecutionID != "" {
			of = "execution " + res.ExecutionID + ": "
		}
		return "", fmt.Errorf("run workflow: %s%w: %s", of, err, truncateRunErrOutput(string(out)))
	}
	if finished {
		res.Ran, res.Output = true, truncateRunOutput(string(out))
		return marshalJSON(res)
	}
	res.Running = true
	if res.ExecutionID == "" {
		res.Note = fmt.Sprintf("the run has not reported its id yet; find it with `monoagentcli workflow executions %s --profile %s`", a.WorkflowID, mt.ProfileID())
	} else {
		res.Note = fmt.Sprintf("still running, and it goes on after this call (for up to 15 minutes). Read it with `monoagentcli workflow execution %s --profile %s`; stop it with `monoagentcli workflow cancel %s --profile %s`. Do not start it again",
			res.ExecutionID, mt.ProfileID(), res.ExecutionID, mt.ProfileID())
	}
	return marshalJSON(res)
}

// dryRunWorkflow validates the workflow and returns its execution plan,
// starting nothing.
func (mt *MonoagentTools) dryRunWorkflow(ctx context.Context, workflowID string, command []string) (string, error) {
	cctx, cancel, err := runExecTimeoutCtx(ctx)
	if err != nil {
		return "", fmt.Errorf("dry run: %w", err)
	}
	defer cancel()
	out, err := runSelfExec(cctx, mt.selfBin, append(command, "--dry-run")...)
	if err != nil {
		return "", fmt.Errorf("dry run: %w: %s", err, truncateRunErrOutput(string(out)))
	}
	return marshalJSON(runWorkflowResult{WorkflowID: workflowID, DryRun: true, Output: truncateRunOutput(string(out))})
}

type mtCreateWorkflowArgs struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (mt *MonoagentTools) createWorkflow(args string) (string, error) {
	var a mtCreateWorkflowArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(a.Name) == "" {
		return "", fmt.Errorf("name is required")
	}
	id := "wf-" + uuid.New().String()
	now := time.Now().UTC().Format(time.RFC3339)
	// created_at/updated_at passed explicitly — their DB-level defaults are
	// broken on existing installs (verified live; see the identical note in
	// internal/storage/actions_migration.go), so every INSERT into
	// workflows/workflow_nodes must set them itself.
	if _, err := mt.db.Exec(
		`INSERT INTO workflows (id, name, description, is_active, version, profile_id, created_at, updated_at)
		 VALUES (?, ?, ?, 0, 1, ?, ?, ?)`,
		id, a.Name, a.Description, mt.ProfileID(), now, now); err != nil {
		return "", fmt.Errorf("insert workflow: %w", err)
	}
	return marshalJSON(map[string]interface{}{"workflow_id": id})
}

type mtListNodeTypesArgs struct {
	Category string `json:"category"`
}

// listNodeTypes surfaces the same node-type registry the workflow engine
// itself validates node_type against (internal/noderegistry.Build) — the
// single source of truth for what add_workflow_node will actually accept.
func (mt *MonoagentTools) listNodeTypes(args string) (string, error) {
	var a mtListNodeTypesArgs
	if args != "" {
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	reg := noderegistry.Build(mt.db)
	types := append(reg.Types(), triggerNodeTypes()...)
	sort.Strings(types)
	out := make([]string, 0, len(types))
	for _, t := range types {
		if a.Category != "" && !strings.HasPrefix(t, a.Category+".") {
			continue
		}
		out = append(out, t)
	}
	return marshalJSON(map[string]interface{}{"node_types": out})
}

type mtAddWorkflowNodeArgs struct {
	WorkflowID string                 `json:"workflow_id"`
	NodeType   string                 `json:"node_type"`
	Name       string                 `json:"name"`
	Config     map[string]interface{} `json:"config"`
}

func (mt *MonoagentTools) addWorkflowNode(args string) (string, error) {
	var a mtAddWorkflowNodeArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := mt.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	if !noderegistry.Build(mt.db).Has(a.NodeType) && !isTriggerNodeType(a.NodeType) {
		return "", fmt.Errorf("unknown node_type %q — call list_node_types (MCP: node_list) to see what's available", a.NodeType)
	}
	if a.Config == nil {
		a.Config = map[string]interface{}{}
	}
	id := "node-" + uuid.New().String()
	if err := editWorkflow(context.Background(), mt.db, mt.definitionStore(), a.WorkflowID, false, func(wf *workflow.Workflow) error {
		wf.Nodes = append(wf.Nodes, workflow.WorkflowNode{ID: id, Type: a.NodeType, Name: a.Name, Config: a.Config})
		return nil
	}); err != nil {
		return "", fmt.Errorf("add node: %w", err)
	}
	result := map[string]interface{}{"node_id": id, "workflow_id": a.WorkflowID, "node_type": a.NodeType}
	if issues := mt.nodeIssues(a.WorkflowID, id); len(issues) > 0 {
		result["issues"] = issues
	}
	return marshalJSON(result)
}

type templateSummary struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Subject string `json:"subject,omitempty"`
}

func (mt *MonoagentTools) listTemplates(string) (string, error) {
	return ListMessageTemplates(mt.db)
}

// ListMessageTemplates is the list_templates result: the message templates,
// which are not profile-scoped (shared across the install), so it needs no
// tool set and no profile.
func ListMessageTemplates(db *sql.DB) (string, error) {
	rows, err := db.Query(`SELECT id, name, COALESCE(subject,'') FROM templates ORDER BY name`)
	if err != nil {
		return "", fmt.Errorf("query templates: %w", err)
	}
	defer rows.Close()
	out := make([]templateSummary, 0)
	for rows.Next() {
		var t templateSummary
		if err := rows.Scan(&t.ID, &t.Name, &t.Subject); err != nil {
			return "", fmt.Errorf("scan template: %w", err)
		}
		out = append(out, t)
	}
	return marshalJSON(map[string]interface{}{"templates": out})
}

// triggerNodeTypes lists the trigger types: they have embedded schemas but
// run through the trigger manager, so the node registry does not hold them.
func triggerNodeTypes() []string {
	var out []string
	for _, t := range workflow.ListEmbeddedSchemas() {
		if strings.HasPrefix(t, "trigger.") {
			out = append(out, t)
		}
	}
	return out
}

func isTriggerNodeType(t string) bool {
	return slices.Contains(triggerNodeTypes(), t)
}

// setActiveNoted switches a workflow on or off and returns the note a store gives when it could
// only switch the rows off (an unfinished change left the file as it is).
func setActiveNoted(ctx context.Context, st interface {
	SetWorkflowActive(context.Context, string, bool) error
}, id string, active bool) (string, error) {
	if ns, ok := st.(workflow.ActiveNoter); ok {
		return ns.SetWorkflowActiveNoted(ctx, id, active)
	}
	return "", st.SetWorkflowActive(ctx, id, active)
}
