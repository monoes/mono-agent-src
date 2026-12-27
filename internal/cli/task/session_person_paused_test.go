package task

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/storage"
)

func TestLatestAssistantMessageReadsPayloadColumn(t *testing.T) {
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err = db.DB.ExecContext(ctx, `INSERT INTO ai_chat_conversations (id, profile_id, backend, workflow_context, created_at, updated_at) VALUES ('c1', 'p1', 'agent', 'general', '2026-12-24T00:00:00Z', '2026-12-24T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.DB.ExecContext(ctx, `INSERT INTO ai_chat_turns (id, conversation_id, profile_id, prompt, status, created_at, updated_at) VALUES ('t1', 'c1', 'p1', 'hi', 'completed', '2026-12-24T00:00:01Z', '2026-12-24T00:00:02Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.DB.ExecContext(ctx, `INSERT INTO ai_chat_events (profile_id, conversation_id, turn_id, seq, created_at, version, type, payload) VALUES ('p1', 'c1', 't1', 1, '2026-12-24T00:00:01Z', 1, 'assistant.delta', '{"text":"19 applications are ready. "}'), ('p1', 'c1', 't1', 2, '2026-12-24T00:00:02Z', 1, 'assistant.delta', '{"text":"Approve to send."}')`)
	if err != nil {
		t.Fatal(err)
	}
	got := latestAssistantMessage(ctx, db.DB, "p1", "c1", 2000)
	if !strings.Contains(got, "19 applications are ready.") || !strings.Contains(got, "Approve to send.") {
		t.Fatalf("latestAssistantMessage = %q, want concatenated assistant deltas", got)
	}
}

func TestSuppressForPersonInboxHidesOpenEndedChildNoiseAndActiveBoss(t *testing.T) {
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT OR IGNORE INTO profiles (id, name, created_at) VALUES ('default', 'Default', '2026-12-26T00:00:00Z')`,
		`INSERT INTO ai_chat_conversations (id, profile_id, backend, workflow_context, created_at, updated_at) VALUES ('boss-conv', 'default', 'agent', 'general', '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
		`INSERT INTO ai_chat_conversations (id, profile_id, backend, workflow_context, created_at, updated_at) VALUES ('child-conv', 'default', 'agent', 'general', '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
		`INSERT INTO ai_chat_conversations (id, profile_id, backend, workflow_context, created_at, updated_at) VALUES ('standalone-conv', 'default', 'agent', 'general', '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
		`INSERT INTO task_sessions (id, profile_id, conversation_id, title, goal, state, created_by, doomsday_charter_id, created_at, updated_at) VALUES (13, 'default', 'boss-conv', 'Boss', 'goal', 'running', 'you', 'dd-charter', '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
		`INSERT INTO task_sessions (id, profile_id, conversation_id, title, goal, state, created_by, parent_session_id, created_at, updated_at) VALUES (15, 'default', 'child-conv', 'Child', 'sub', 'running', 'you', 13, '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
		`INSERT INTO task_sessions (id, profile_id, conversation_id, title, goal, state, created_by, created_at, updated_at) VALUES (20, 'default', 'standalone-conv', 'Standalone', 'work', 'running', 'you', '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`,
	} {
		if _, err := db.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Open-ended child blocked_task & child_stuck are suppressed (boss handles them).
	if !suppressForPersonInbox(ctx, db.DB, "default", coderhost.PersonItem{Kind: coderhost.ItemBlockedTask, ConversationID: "child-conv", RefID: 71}) {
		t.Error("expected open-ended child blocked_task to be suppressed")
	}
	// 1b. Open-ended child blocked_task WITH a pending drop proposal stays visible (only the human can approve/deny a drop).
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO tasks (id, profile_id, title, status, position, created_at, updated_at) VALUES (71, 'default', 't71', 'in_progress', 0, '2026-12-26T00:00:00Z', '2026-12-26T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO task_events (task_id, at, actor, kind, note) VALUES (71, '2026-12-26T00:02:00Z', 'lead', 'drop_proposed', '{"reason":"obsolete"}')`); err != nil {
		t.Fatal(err)
	}
	if suppressForPersonInbox(ctx, db.DB, "default", coderhost.PersonItem{Kind: coderhost.ItemBlockedTask, ConversationID: "child-conv", RefID: 71}) {
		t.Error("expected open-ended child blocked_task with pending drop proposal to remain visible")
	}
	// Once denied, it is suppressed again.
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO task_events (task_id, at, actor, kind, note) VALUES (71, '2026-12-26T00:03:00Z', 'you', 'drop_denied', '')`); err != nil {
		t.Fatal(err)
	}
	if !suppressForPersonInbox(ctx, db.DB, "default", coderhost.PersonItem{Kind: coderhost.ItemBlockedTask, ConversationID: "child-conv", RefID: 71}) {
		t.Error("expected open-ended child blocked_task after drop_denied to be suppressed again")
	}
	// ItemChildStuck is a post-boss escalation (raised after ChildStallMaxAttempts);
	// it must remain visible while the child is still running.
	if suppressForPersonInbox(ctx, db.DB, "default", coderhost.PersonItem{Kind: coderhost.ItemChildStuck, ConversationID: "child-conv", RefID: 13}) {
		t.Error("expected open-ended child_stuck (post-boss escalation) to remain visible while child is running")
	}

	// 2. Standalone (non-open-ended) blocked_task is NOT suppressed.
	if suppressForPersonInbox(ctx, db.DB, "default", coderhost.PersonItem{Kind: coderhost.ItemBlockedTask, ConversationID: "standalone-conv", RefID: 99}) {
		t.Error("expected standalone blocked_task to remain visible")
	}

	// 3. boss_paused is visible while idle, then suppressed immediately once a pending/running command is queued.
	bossPaused := coderhost.PersonItem{Kind: coderhost.ItemBossPaused, ConversationID: "boss-conv", RefID: 13}
	if suppressForPersonInbox(ctx, db.DB, "default", bossPaused) {
		t.Error("expected idle boss_paused to be visible")
	}
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO coder_session_commands (profile_id, conversation_id, kind, status, created_at, updated_at) VALUES ('default', 'boss-conv', 'send', 'pending', '2026-12-26T00:01:00Z', '2026-12-26T00:01:00Z')`); err != nil {
		t.Fatal(err)
	}
	if !suppressForPersonInbox(ctx, db.DB, "default", bossPaused) {
		t.Error("expected boss_paused with pending turn to be suppressed")
	}
}
