package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/monoes/mono-agent/internal/mcp"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// addBossTools gives a boss's turn the session_boss_* tools as caller tools, beside the org and mission tools already on
// opts (#1746). Another conversation's turn is left as it is.
func addBossTools(ctx context.Context, cfg *Deps, db *sql.DB, conversationID string, opts *monomind.ExecOptions) {
	profile := cfg.ProfileID()
	if _, _, boss, err := tasks.BossFrontDesk(ctx, db, profile, conversationID); err != nil || !boss {
		return
	}
	dbPath, next := cfg.DBPath(), opts.OnToolCall
	opts.Tools = append(opts.Tools, mcp.BossToolSpecs()...)
	opts.OnToolCall = func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		if strings.HasPrefix(name, "session_boss_") {
			return mcp.CallBossTool(ctx, mcp.Options{DBPath: dbPath}, profile, name, args)
		}
		return next(ctx, name, args)
	}
}
