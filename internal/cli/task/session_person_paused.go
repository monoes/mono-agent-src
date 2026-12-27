package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

const pausedMessageLimit = 2000

// suppressForPersonInbox delegates to the shared coderhost filter so the CLI
// inbox and summary HIL counts always agree.
func suppressForPersonInbox(ctx context.Context, db *sql.DB, profileID string, it coderhost.PersonItem) bool {
	return coderhost.SuppressForPersonInbox(ctx, db, profileID, it)
}

// fillPausedAgentView populates LastMessage (the agent's latest assistant message) and
// FrontDesk (for boss_paused, the front-desk conversation id so the UI can steer/resume it)
// on a boss_paused or stalled_mission person item.
func fillPausedAgentView(ctx context.Context, v *personItemView, db *sql.DB, profileID string, it coderhost.PersonItem) {
	if db == nil || it.ConversationID == "" {
		return
	}
	v.Conversation = it.ConversationID
	if it.RefID > 0 {
		v.SessionID = it.RefID
		var title string
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(title, '') FROM task_sessions WHERE profile_id = ? AND id = ?`, profileID, it.RefID).Scan(&title); err == nil && title != "" {
			v.Title = title
		}
	}
	if it.Kind == coderhost.ItemBossPaused {
		if front, _, ok, err := tasks.BossFrontDesk(ctx, db, profileID, it.ConversationID); err == nil && ok && front != "" {
			v.FrontDesk = front
		}
	}
	v.LastMessage = latestAssistantMessage(ctx, db, profileID, it.ConversationID, pausedMessageLimit)
}

func latestAssistantMessage(ctx context.Context, db *sql.DB, profileID, conversationID string, maxChars int) string {
	var turnID string
	err := db.QueryRowContext(ctx,
		`SELECT turn_id FROM ai_chat_events
		 WHERE profile_id = ? AND conversation_id = ? AND type = 'assistant.delta'
		 GROUP BY turn_id
		 ORDER BY MAX(created_at) DESC, turn_id DESC
		 LIMIT 1`,
		profileID, conversationID).Scan(&turnID)
	if err != nil || turnID == "" {
		return ""
	}
	rows, err := db.QueryContext(ctx,
		`SELECT payload FROM ai_chat_events WHERE profile_id = ? AND conversation_id = ? AND turn_id = ? AND type = 'assistant.delta' ORDER BY seq ASC`,
		profileID, conversationID, turnID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(raw), &p) == nil && p.Text != "" {
			b.WriteString(p.Text)
		}
	}
	text := strings.TrimSpace(b.String())
	if maxChars > 0 && len(text) > maxChars {
		return strings.TrimSpace(text[:maxChars]) + "…"
	}
	return text
}
