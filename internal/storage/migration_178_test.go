package storage

import (
	"path/filepath"
	"testing"
)

// Migration 178 records the turn a kept dynamic-org worker first ran in. It is
// additive: a worker stored before it keeps its row with no turn (empty, which
// keeps the old card rule), and a second run changes nothing.
func TestMigration178KeepsStoredWorkersWithNoFirstTurn(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "monoagent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	applyMigrationsBelow(t, db, 178)
	for _, stmt := range []string{
		`INSERT INTO ai_chat_conversations (id, profile_id, backend, created_at, updated_at) VALUES ('c', 'default', 'monomind', 'n', 'n')`,
		`INSERT INTO ai_chat_org_workers (profile_id, conversation_id, agent_id, turn_id, runtime, session_id, updated_at) VALUES ('default', 'c', 'old', 't', 'claude', 's', 'n')`,
	} {
		if _, err := db.DB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	for run := 1; run <= 2; run++ {
		if err := db.ApplyMigrations(); err != nil {
			t.Fatalf("apply migrations, run %d: %v", run, err)
		}
		var session, since string
		if err := db.DB.QueryRow(`SELECT session_id, since_turn FROM ai_chat_org_workers WHERE agent_id = 'old'`).Scan(&session, &since); err != nil || session != "s" || since != "" {
			t.Fatalf("run %d: %q %q %v", run, session, since, err)
		}
	}
}
