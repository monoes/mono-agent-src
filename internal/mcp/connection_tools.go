package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/monoes/mono-agent/internal/cli/connect"
	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/resources"
	"github.com/monoes/mono-agent/internal/workflow"
)

// The profile's saved connections, as the `connect` commands show them: never
// a credential. connection_test and connection_resources use the credential at
// its own service, so they need mutations allowed.

// newResourcesClient builds the provider client; tests swap it.
var newResourcesClient = resources.New

func connectionTools() []tool {
	idParam := strParam("Connection id (connection_list or connection_for_node)")
	return []tool{
		{
			name:        "connection_list",
			description: "List the profile's saved connections (accounts a workflow node runs as): [{id, platform, method, label, account_id, status, last_tested}]. No credentials. Put an id in a node's config.credential_id.",
			schema: objSchema(map[string]interface{}{
				"platform": strParam("Only this platform, e.g. slack (optional)"),
			}),
			annotations: map[string]bool{"readOnlyHint": true, "idempotentHint": true},
			handler:     toolConnectionList,
		},
		{
			name:        "connection_for_node",
			description: "The saved connections a node type can use, as `connect for-node`: {node_type, platform, connections}. platform is the one the node's schema names; none listed means the user has to connect it (in the app, or `monoagentcli connect <platform>`).",
			schema: objSchema(map[string]interface{}{
				"type": strParam("Node type, e.g. service.google_sheets"),
			}, "type"),
			annotations: map[string]bool{"readOnlyHint": true, "idempotentHint": true},
			handler:     toolConnectionForNode,
		},
		{
			name:        "connection_test",
			description: "Check that a saved connection still works, by asking its service, as `connect test`. Updates its status.",
			schema:      objSchema(map[string]interface{}{"id": idParam}, "id"),
			annotations: map[string]bool{"readOnlyHint": false, "openWorldHint": true},
			mutating:    true,
			handler:     toolConnectionTest,
		},
		{
			name:        "connection_resources",
			description: "List what a connection can reach, for a node's resource fields, as `connect resources`: Google Sheets spreadsheets and Drive folders, Gmail labels, Slack channels and users. Returns {items:[{id, name, description, metadata}]}.",
			schema: objSchema(map[string]interface{}{
				"id":       idParam,
				"platform": strParam("google_sheets, google_drive, gmail or slack"),
				"type":     strParam("spreadsheets, folders, labels, channels or users"),
				"query":    strParam("Filter by name (Drive and Sheets)"),
			}, "id", "platform", "type"),
			annotations: map[string]bool{"readOnlyHint": false, "openWorldHint": true},
			mutating:    true,
			handler:     toolConnectionResources,
		},
	}
}

// connectionManager is the server's connections manager.
func connectionManager(s *Server) (*runtime, *connections.Manager, error) {
	rt, err := s.runtime()
	if err != nil {
		return nil, nil, err
	}
	mgr, err := connections.NewManager(rt.db.DB)
	if err != nil {
		return nil, nil, err
	}
	return rt, mgr, nil
}

// profileConnection is connection id of the call's profile; another
// profile's is not found.
func profileConnection(ctx context.Context, rt *runtime, id string) (*connections.Connection, error) {
	conn, err := connections.NewStore(rt.db.DB).Get(ctx, id, profileOf(ctx))
	if err != nil || conn == nil {
		return nil, fmt.Errorf("connection %q not found", id)
	}
	return conn, nil
}

func toolConnectionList(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Platform string `json:"platform"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	_, mgr, err := connectionManager(s)
	if err != nil {
		return nil, err
	}
	conns, err := mgr.List(ctx, a.Platform, profileOf(ctx))
	if err != nil {
		return nil, err
	}
	return connections.RedactAll(conns), nil
}

func toolConnectionForNode(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Type string `json:"type"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Type == "" {
		return nil, fmt.Errorf("type is required")
	}
	rt, mgr, err := connectionManager(s)
	if err != nil {
		return nil, err
	}
	platform := schemaPlatform(a.Type)
	if platform == "" && !rt.registryOrDefault().Has(a.Type) {
		return nil, unknownNodeType(rt, a.Type)
	}
	conns, err := connect.ForNode(ctx, mgr, a.Type, profileOf(ctx))
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"node_type": a.Type, "platform": platform, "connections": connections.RedactAll(conns)}, nil
}

// schemaPlatform is the connection platform a node type's schema names, or "".
func schemaPlatform(nodeType string) string {
	if schema, err := workflow.LoadDefaultSchema(nodeType); err == nil && schema.CredentialPlatform != nil {
		return *schema.CredentialPlatform
	}
	return ""
}

func toolConnectionTest(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rt, mgr, err := connectionManager(s)
	if err != nil {
		return nil, err
	}
	conn, err := profileConnection(ctx, rt, a.ID)
	if err != nil {
		return nil, err
	}
	account, err := mgr.Test(ctx, conn.ID)
	if err != nil {
		return nil, connections.Scrub(fmt.Errorf("connection test failed: %w", err), conn.SecretValues())
	}
	return map[string]string{"id": conn.ID, "platform": conn.Platform, "account_id": account, "status": "ok"}, nil
}

func toolConnectionResources(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ID       string `json:"id"`
		Platform string `json:"platform"`
		Type     string `json:"type"`
		Query    string `json:"query"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rt, _, err := connectionManager(s)
	if err != nil {
		return nil, err
	}
	conn, err := profileConnection(ctx, rt, a.ID)
	if err != nil {
		return nil, err
	}
	// platform is the caller's choice: refused before any request unless the
	// connection is one for it.
	if err := conn.CheckPlatform(a.Platform); err != nil {
		return nil, err
	}
	secrets := conn.SecretValues()
	if connect.TokenExpiresSoon(conn) {
		if rErr := connections.NewStore(rt.db.DB).RefreshToken(ctx, conn); rErr != nil {
			fmt.Fprintf(os.Stderr, "mcp: warning: token refresh failed, using the existing token: %v\n", connections.Scrub(rErr, secrets))
		}
		secrets = append(secrets, conn.SecretValues()...)
	}
	result, err := newResourcesClient().List(ctx, a.Platform, a.Type, a.Query, conn.Data)
	if err != nil {
		return nil, connections.Scrub(err, secrets)
	}
	return result, nil
}
