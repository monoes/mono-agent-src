package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/monoes/mono-agent/internal/workflow"
)

type deleteNodesArgs struct {
	WorkflowID string   `json:"workflow_id"`
	NodeIDs    []string `json:"node_ids"`
}

// aiBackupDir resolves the directory holding AI-delete snapshots
// (~/.monoagent/workflows, next to the exported workflow JSON files).
// Package var so tests can redirect it.
var aiBackupDir = func() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".monoagent", "workflows"), nil
}

// maxAIBackupSnapshots bounds the per-workflow rotation of AI-delete
// snapshots kept in <id>.ai-backup.json.
const maxAIBackupSnapshots = 3

// deleteBackup is the on-disk shape of <workflow>.ai-backup.json: the most
// recent maxAIBackupSnapshots delete operations, newest first.
type deleteBackup struct {
	WorkflowID string           `json:"workflow_id"`
	Snapshots  []deleteSnapshot `json:"snapshots"`
}

type deleteSnapshot struct {
	CreatedAt   string          `json:"created_at"`
	Nodes       []nodeRow       `json:"nodes"`
	Connections []connectionRow `json:"connections"`
}

// saveDeleteBackup persists snap as the newest entry in the workflow's
// ai-backup sidecar (rotation keeps the last maxAIBackupSnapshots). The
// removed nodes/connections are recoverable from it by hand, so a wrong
// delete_nodes call is no longer irreversible.
func saveDeleteBackup(workflowID string, snap deleteSnapshot) (string, error) {
	dir, err := aiBackupDir()
	if err != nil {
		return "", fmt.Errorf("resolve backup dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	path := filepath.Join(dir, workflowID+".ai-backup.json")

	var backup deleteBackup
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &backup) // corrupt sidecar: start a fresh rotation
	}
	snap.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	backup.WorkflowID = workflowID
	backup.Snapshots = append([]deleteSnapshot{snap}, backup.Snapshots...)
	if len(backup.Snapshots) > maxAIBackupSnapshots {
		backup.Snapshots = backup.Snapshots[:maxAIBackupSnapshots]
	}
	b, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal backup: %w", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return "", fmt.Errorf("write backup: %w", err)
	}
	return path, nil
}

func (ct *CanvasTools) deleteNodes(args string) (string, error) {
	var a deleteNodesArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := rejectPlaceholderWorkflowID(a.WorkflowID); err != nil {
		return "", err
	}
	if err := ct.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}

	// The nodes are read, snapshotted and removed in one change of the workflow (editWorkflow). A backup
	// failure aborts it: an irreversible op must not proceed unsnapshotted.
	var snap deleteSnapshot
	var backupPath, saved string
	err := ct.edit(a.WorkflowID, func(wf *workflow.Workflow) error {
		snap = removeNodes(wf, a.NodeIDs)
		// A retried change is snapshotted again only if it removes something else.
		now, err := json.Marshal(snap)
		if err != nil {
			return fmt.Errorf("snapshot before delete: %w", err)
		}
		if string(now) == saved {
			return nil
		}
		if backupPath, err = saveDeleteBackup(a.WorkflowID, snap); err != nil {
			return fmt.Errorf("snapshot before delete: %w", err)
		}
		saved = string(now)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("delete nodes: %w", err)
	}

	result := map[string]interface{}{
		"deleted_node_ids":    a.NodeIDs,
		"deleted_nodes":       redactNodes(snap.Nodes),
		"deleted_connections": snap.Connections,
		"backup_path":         backupPath,
	}
	return marshalJSON(result)
}

// redactNodes is nodes as a tool result shows them, their credentials masked
// (the backup keeps them, so a delete can be undone).
func redactNodes(nodes []nodeRow) []nodeRow {
	out := slices.Clone(nodes)
	for i := range out {
		out[i].Config = redactConfigSecrets(out[i].Config)
	}
	return out
}

// removeNodes takes the named nodes, and the connections touching them, out of
// wf and returns what it took.
func removeNodes(wf *workflow.Workflow, ids []string) deleteSnapshot {
	snap := deleteSnapshot{Nodes: []nodeRow{}, Connections: []connectionRow{}}
	var nodes []workflow.WorkflowNode
	for _, n := range wf.Nodes {
		if !slices.Contains(ids, n.ID) {
			nodes = append(nodes, n)
			continue
		}
		var cfg interface{} = n.Config
		if n.Config == nil {
			cfg = map[string]interface{}{}
		}
		snap.Nodes = append(snap.Nodes, nodeRow{ID: n.ID, NodeType: n.Type, Name: n.Name, Config: cfg,
			PositionX: n.PositionX, PositionY: n.PositionY, Disabled: n.Disabled})
	}
	var conns []workflow.WorkflowConnection
	for _, c := range wf.Connections {
		if !slices.Contains(ids, c.SourceNodeID) && !slices.Contains(ids, c.TargetNodeID) {
			conns = append(conns, c)
			continue
		}
		snap.Connections = append(snap.Connections, connectionRow{ID: c.ID, SourceNodeID: c.SourceNodeID, SourceHandle: c.SourceHandle,
			TargetNodeID: c.TargetNodeID, TargetHandle: c.TargetHandle, Position: c.Position})
	}
	wf.Nodes, wf.Connections = nodes, conns
	return snap
}

type connectNodesArgs struct {
	WorkflowID   string `json:"workflow_id"`
	SourceNodeID string `json:"source_node_id"`
	SourceHandle string `json:"source_handle"`
	TargetNodeID string `json:"target_node_id"`
	TargetHandle string `json:"target_handle"`
}

func (ct *CanvasTools) connectNodes(args string) (string, error) {
	var a connectNodesArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := rejectPlaceholderWorkflowID(a.WorkflowID); err != nil {
		return "", err
	}
	if err := ct.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}
	id := uuid.New().String()
	if err := ct.edit(a.WorkflowID, func(wf *workflow.Workflow) error {
		// Both endpoints must exist before wiring a connection — otherwise a
		// hallucinated node id creates a dangling edge the canvas can't render.
		for _, nodeID := range []string{a.SourceNodeID, a.TargetNodeID} {
			if findNode(wf, nodeID) == nil {
				return fmt.Errorf("cannot connect: node %s not found in workflow %s", nodeID, a.WorkflowID)
			}
		}
		wf.Connections = append(wf.Connections, workflow.WorkflowConnection{ID: id, SourceNodeID: a.SourceNodeID,
			SourceHandle: a.SourceHandle, TargetNodeID: a.TargetNodeID, TargetHandle: a.TargetHandle})
		return nil
	}); err != nil {
		return "", fmt.Errorf("connect nodes: %w", err)
	}

	result := map[string]interface{}{
		"connection_id": id,
	}
	return marshalJSON(result)
}

type disconnectNodesArgs struct {
	WorkflowID   string `json:"workflow_id"`
	SourceNodeID string `json:"source_node_id"`
	TargetNodeID string `json:"target_node_id"`
}

func (ct *CanvasTools) disconnectNodes(args string) (string, error) {
	var a disconnectNodesArgs
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if err := rejectPlaceholderWorkflowID(a.WorkflowID); err != nil {
		return "", err
	}
	if err := ct.checkWorkflowOwnership(a.WorkflowID); err != nil {
		return "", err
	}

	var deleted int
	nothing := errors.New("no such connection")
	err := ct.edit(a.WorkflowID, func(wf *workflow.Workflow) error {
		before := len(wf.Connections)
		wf.Connections = slices.DeleteFunc(wf.Connections, func(c workflow.WorkflowConnection) bool {
			return c.SourceNodeID == a.SourceNodeID && c.TargetNodeID == a.TargetNodeID
		})
		if deleted = before - len(wf.Connections); deleted == 0 {
			return nothing // nothing to write
		}
		return nil
	})
	if err != nil && !errors.Is(err, nothing) {
		return "", fmt.Errorf("delete connection: %w", err)
	}

	result := map[string]interface{}{
		"deleted_count": deleted,
	}
	return marshalJSON(result)
}

type listAvailableNodesArgs struct {
	Category string `json:"category"`
}

func (ct *CanvasTools) listAvailableNodes(args string) (string, error) {
	var a listAvailableNodesArgs
	if args != "" {
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}

	byCategory := make(map[string][]string)
	total := 0
	for _, nt := range ct.nodeTypes {
		if a.Category != "" && nt.Category != a.Category {
			continue
		}
		cat := nt.Category
		if cat == "" {
			cat = "other"
		}
		byCategory[cat] = append(byCategory[cat], nt.Type)
		total++
	}
	return marshalJSON(map[string]interface{}{
		"categories": byCategory,
		"total":      total,
	})
}
