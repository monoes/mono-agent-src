package chat

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/monoes/mono-agent/internal/cli/orgenv"
)

// What a tool may do in a chat without run execution.
type toolRunClass int

const (
	// toolReads reads, or shows the person a card that only they can act on.
	toolReads toolRunClass = iota + 1
	// toolWrites changes something that starts, arms and wakes nothing by
	// itself. set_workflow_active has a check of its own for switching on.
	toolWrites
	// toolWritesOrg writes an org's document: only for a stopped org that
	// waits for the user's signature (orgenv.ChatOrgWriteRefusal).
	toolWritesOrg
	// toolRefused starts, arms or wakes a run, or reaches a running org.
	toolRefused
)

// toolRunClasses classifies every tool a chat offers: MonoagentTools, the
// workflow builder's (CanvasTools) and the knowledge searches of a tools turn.
// An unclassified tool is refused to a chat without run execution; a test
// wants each one here.
var toolRunClasses = map[string]toolRunClass{
	"list_workflows": toolReads, "get_workflow": toolReads, "list_node_types": toolReads, "get_node_schema": toolReads,
	"validate_workflow": toolReads, "list_vault_items": toolReads, "get_vault_item_path": toolReads,
	"search_profile_documents": toolReads, "list_secrets": toolReads, "list_people": toolReads, "get_person": toolReads,
	"list_messages": toolReads, "get_message": toolReads, "list_social_lists": toolReads, "list_templates": toolReads,
	"list_orgs": toolReads, "get_org": toolReads, "validate_org": toolReads, "list_publications": toolReads,
	"get_publication": toolReads, "publication_stats": toolReads,
	proposeTaskTool: toolReads, proposeRecordingTool: toolReads, proposeVaultSaveTool: toolReads,
	proposePageActionTool: toolReads, proposeLookTool: toolReads, proposeCoderTool: toolReads,
	"monograph_search": toolReads, "memory_kg_search": toolReads,
	// The workflow builder's.
	"get_workflow_state": toolReads, "list_available_nodes": toolReads,

	"create_workflow": toolWrites, "add_workflow_node": toolWrites, "connect_workflow_nodes": toolWrites,
	"set_workflow_active": toolWrites, "delete_workflow": toolWrites, "save_document": toolWrites, "save_image": toolWrites,
	"add_secret": toolWrites, "update_secret": toolWrites, "delete_secret": toolWrites, "upsert_person": toolWrites,
	"delete_person": toolWrites, "register_publication": toolWrites, "delete_publication": toolWrites,
	"redact_publication": toolWrites,
	// Proposals only: the user confirms them.
	"set_org_grant": toolWrites, "set_org_autonomy": toolWrites,
	// The workflow builder's.
	"create_nodes": toolWrites, "update_node_config": toolWrites, "delete_nodes": toolWrites, "connect_nodes": toolWrites,
	"disconnect_nodes": toolWrites,

	"create_org": toolWritesOrg, "add_org_role": toolWritesOrg, "update_org_role": toolWritesOrg,
	"set_role_reports_to": toolWritesOrg, "remove_org_role": toolWritesOrg, "add_org_automation": toolWritesOrg,

	"run_workflow": toolRefused, "reload_org": toolRefused,
}

// RefusedWithoutRuns refuses a chat without run execution the tool name when
// it is refused to such a chat or not classified.
func RefusedWithoutRuns(name string) error {
	if c, ok := toolRunClasses[name]; !ok || c == toolRefused {
		return runsRefusal(name)
	}
	return nil
}

// noRunsGate is that refusal, and the org documents' condition, for a session
// that has to have runs to arm one.
func (mt *MonoagentTools) noRunsGate(ctx context.Context, name, args string) error {
	if mt.armingRefusal(name) == nil {
		return nil
	}
	if err := RefusedWithoutRuns(name); err != nil {
		return err
	}
	if toolRunClasses[name] != toolWritesOrg {
		return nil
	}
	var a struct {
		OrgName string `json:"org_name"`
	}
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return fmt.Errorf("invalid args: %w", err)
	}
	if why := orgenv.ChatOrgWriteRefusal(ctx, mt.profileRoot(), a.OrgName); why != "" {
		return fmt.Errorf("%w: %s", runsRefusal(name), why)
	}
	return nil
}
