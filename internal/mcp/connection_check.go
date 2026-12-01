package mcp

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/noderegistry"
	"github.com/monoes/mono-agent/internal/workflow"
)

// What the server knows about a workflow that `workflow validate` alone does
// not: whether each credential_id names a connection of the profile.

const (
	issueUnknownCredential  = "unknown_credential"
	issueCredentialPlatform = "credential_platform_mismatch"
)

// sessionNodePrefixes are the node types whose credential_id is a browser
// session's username, not a connection (as the engine reads it).
var sessionNodePrefixes = []string{"instagram", "gemini", "linkedin", "x", "tiktok", "telegram"}

// validateForProfile is workflow.ValidateWorkflow plus the profile's
// connections: a missing account lists the candidates, and a credential_id
// that names none, or another platform's, is a warning.
func validateForProfile(ctx context.Context, db *sql.DB, profileID string, wf *workflow.Workflow) workflow.ValidationReport {
	rep := workflow.ValidateWorkflow(wf, workflow.ValidateOptions{KnownNodeType: noderegistry.Build(nil).Has})
	if db == nil || profileID == "" {
		return rep
	}
	store := connections.NewStore(db)
	candidates := func(platform string) string {
		if platform == "" {
			return ""
		}
		conns, err := store.ListUsableByPlatform(ctx, platform, profileID)
		if err != nil {
			return ""
		}
		if len(conns) == 0 {
			return fmt.Sprintf("the profile has no %s connection: the user connects one in the app or with `monoagentcli connect %s`", platform, platform)
		}
		names := make([]string, len(conns))
		for i, c := range conns {
			names[i] = fmt.Sprintf("%s (%s)", c.ID, c.Label)
		}
		return platform + " connections: " + strings.Join(names, ", ")
	}
	nodeByID := map[string]workflow.WorkflowNode{}
	for _, n := range wf.Nodes {
		nodeByID[n.ID] = n
	}
	for i, is := range rep.Issues {
		if is.Field == "credential_id" && is.Code == workflow.IssueNeedsSetup {
			if c := candidates(schemaPlatform(nodeByID[is.NodeID].Type)); c != "" {
				rep.Issues[i].Hint = "set config.credential_id; " + c
			}
		}
	}
	warn := func(n workflow.WorkflowNode, code, message, hint string) {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("node %q: %s", n.ID, message))
		rep.Issues = append(rep.Issues, workflow.ValidationIssue{NodeID: n.ID, Field: "credential_id", Code: code, Severity: "warning", Message: message, Hint: hint})
	}
	for _, n := range wf.Nodes {
		id, _ := n.Config["credential_id"].(string)
		kind, _, _ := strings.Cut(n.Type, ".")
		if n.Disabled || id == "" || strings.Contains(id, "{{") || slices.Contains(sessionNodePrefixes, kind) {
			continue
		}
		platform := schemaPlatform(n.Type)
		conn, err := store.Get(ctx, id, profileID)
		if err != nil || conn == nil {
			// A platform name stands for the profile's connection of it.
			if byName, err := store.ListUsableByPlatform(ctx, id, profileID); err == nil && len(byName) > 0 {
				conn = &byName[0]
			}
		}
		switch {
		case conn == nil:
			warn(n, issueUnknownCredential, fmt.Sprintf("credential_id %q names no connection of this profile", id), candidates(platform))
		case platform != "" && !slices.Contains(connections.CompatiblePlatforms(platform), conn.Platform):
			warn(n, issueCredentialPlatform, fmt.Sprintf("credential_id %q is a %s connection, and %s takes a %s one", id, conn.Platform, n.Type, platform), candidates(platform))
		}
	}
	return rep
}
