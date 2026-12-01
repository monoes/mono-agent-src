package connect

import (
	"context"

	"github.com/monoes/mono-agent/internal/connections"
)

// ForNode is what `connect for-node` lists, for the other surfaces (MCP).
func ForNode(ctx context.Context, mgr *connections.Manager, nodeType, profileID string) ([]connections.Connection, error) {
	return connectionsForNode(ctx, mgr, nodeType, profileID)
}

// TokenExpiresSoon reports whether conn's OAuth token should be refreshed
// before it is used, as `connect resources` decides it.
func TokenExpiresSoon(conn *connections.Connection) bool { return tokenExpiresSoon(conn) }
