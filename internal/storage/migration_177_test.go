package storage

import (
	"path/filepath"
	"testing"
)

// Migration 177 adds the partial index of a conversation's card events. It is
// additive: the events already stored stay, the index holds only the card
// ones, and a second run changes nothing.
func TestMigration177IndexesTheCardEventsAlone(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "monoagent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	applyMigrationsBelow(t, db, 177)
	for _, stmt := range []string{
		`INSERT INTO ai_chat_conversations (id, profile_id, backend, created_at, updated_at) VALUES ('c', 'default', 'monomind', 'n', 'n')`,
		`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, prompt, created_at, updated_at) VALUES ('t', 'c', 'default', 'go', 'n', 'n')`,
		`INSERT INTO ai_chat_events (profile_id, conversation_id, turn_id, seq, created_at, version, type, payload) VALUES
			('default', 'c', 't', 1, 'n', 1, 'ui.surface', '{}'), ('default', 'c', 't', 2, 'n', 1, 'assistant.delta', '{}'),
			('default', 'c', 't', 3, 'n', 1, 'ui.action', '{}')`,
	} {
		if _, err := db.DB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	for run := 1; run <= 2; run++ {
		if err := db.ApplyMigrations(); err != nil {
			t.Fatalf("apply migrations, run %d: %v", run, err)
		}
		var events, indexed int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_chat_events`).Scan(&events); err != nil || events != 3 {
			t.Fatalf("run %d: %d events %v", run, events, err)
		}
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_chat_events INDEXED BY idx_ai_chat_events_ui
			WHERE profile_id = 'default' AND conversation_id = 'c' AND type IN ('ui.surface', 'ui.action')`).Scan(&indexed); err != nil || indexed != 2 {
			t.Fatalf("run %d: %d card events through the index %v", run, indexed, err)
		}
	}
}
