//go:build !windows

package chat

import (
	"fmt"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/coderhost"
)

// A solo lead bound to a mission that reached its check-in limit shows as waiting, as a master with children does.
func TestASoloMissionLeadAtTheCheckinLimitShowsAsWaiting(t *testing.T) {
	dbPath := newChatCLITestDB(t)
	cfg := testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true})
	store := openTestChatStore(t, dbPath)
	conv, err := store.CreateConversationMode("default", "agent", "general", "claude", "", "", ai.ModeCoder, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := cfg.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	cs := coderhost.NewStore(db.DB)
	if _, err := cs.EnsureSession("default", conv.ID); err != nil {
		t.Fatal(err)
	}
	set, _, _ := coderhost.DefaultSettings().Apply([]byte(`{"checkin_limit": 2}`))
	if err := cs.SaveSettings("default", conv.ID, set); err != nil {
		t.Fatal(err)
	}
	for i, at := range []string{"2026-11-01T10:00:00Z", "2026-11-01T10:20:00Z"} {
		if _, err := db.DB.Exec(`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, owner_instance_id, prompt, status, reason, last_committed_seq, created_at, updated_at)
			VALUES (?, ?, 'default', 'host-x', 'x', 'completed', '', 0, ?, ?)`, fmt.Sprintf("checkin-%d", i), conv.ID, at, at); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func() *checkinView {
		t.Helper()
		out, code := runSessionsCLI(t, cfg, "settings", "get", conv.ID)
		var v sessionSettingsView
		decodeChatJSON(t, out, &v)
		if code != 0 {
			t.Fatalf("settings get: exit %d %s", code, out)
		}
		return v.Checkin
	}
	if c := waiting(); c != nil && c.Waiting {
		t.Fatalf("a solo session with no mission shows as waiting: %+v", c)
	}
	if _, err := db.DB.Exec(`INSERT INTO task_sessions (profile_id, conversation_id, title, state, kind, created_by, created_at, updated_at)
		VALUES ('default', ?, 't', 'running', 'mission', 'you', '2026-11-01T09:00:00Z', '2026-11-01T09:00:00Z')`, conv.ID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if c := waiting(); c == nil || !c.Waiting || c.Streak != 2 || c.Limit != 2 {
		t.Fatalf("a solo mission lead at its limit: %+v", c)
	}
}

// A stalled mission waits for the person, not for the host: its item does not hold a restart.
func TestAStalledMissionItemDoesNotHoldTheRestart(t *testing.T) {
	cfg, stopped := staleHostFixture(t)
	for _, st := range []string{
		`INSERT INTO task_sessions (id, profile_id, conversation_id, title, state, kind, created_by, created_at, updated_at) VALUES (5, 'default', 'c1', 't', 'running', 'mission', 'you', 'x', 'x')`,
		`INSERT INTO coder_sessions (profile_id, conversation_id, state, checkin_snapshot, created_at, updated_at) VALUES ('default','c1','idle','{"rewake":3}','x','x')`,
		`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, owner_instance_id, prompt, status, reason, last_committed_seq, created_at, updated_at) VALUES ('checkin-a','c1','default','host-x','x','completed','',0,'2026-11-01T10:00:00Z','2026-11-01T10:00:00Z')`,
		`INSERT INTO coder_session_person_items (profile_id, conversation_id, kind, ref_id, created_at) VALUES ('default','c1','stalled_mission',5,'x')`,
	} {
		execOn(t, cfg, st)
	}
	db, err := cfg.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	items, err := coderhost.NewStore(db.DB).OpenPersonItems("default")
	db.Close()
	if err != nil || len(items) != 1 || items[0].Kind != coderhost.ItemStalledMission {
		t.Fatalf("setup: the stalled item is not open: %+v %v", items, err)
	}
	if err := ensureCurrentHost(cfg); err != nil || *stopped != 1 {
		t.Fatalf("a stalled mission blocks the restart: err=%v stops=%d", err, *stopped)
	}
}

// A blocked task waits for the person's drop, keep or unblock, not for the host: its item does not hold a restart.
func TestABlockedTaskItemDoesNotHoldTheRestart(t *testing.T) {
	cfg, stopped := staleHostFixture(t)
	for _, st := range []string{
		`INSERT INTO task_sessions (id, profile_id, conversation_id, title, state, kind, created_by, created_at, updated_at) VALUES (5, 'default', 'c1', 't', 'running', 'mission', 'you', 'x', 'x')`,
		`INSERT INTO tasks (id, profile_id, title, status, position, created_at, updated_at, session_id, blocked) VALUES (9, 'default', 'a', 'review', 1, 'x', 'x', 5, 1)`,
		`INSERT INTO coder_session_person_items (profile_id, conversation_id, kind, ref_id, created_at) VALUES ('default','c1','blocked_task',9,'x')`,
	} {
		execOn(t, cfg, st)
	}
	db, err := cfg.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	items, err := coderhost.NewStore(db.DB).OpenPersonItems("default")
	db.Close()
	if err != nil || len(items) != 1 || items[0].Kind != coderhost.ItemBlockedTask {
		t.Fatalf("setup: the blocked-task item is not open: %+v %v", items, err)
	}
	if err := ensureCurrentHost(cfg); err != nil || *stopped != 1 {
		t.Fatalf("a blocked task blocks the restart: err=%v stops=%d", err, *stopped)
	}
}

// Items that wait only for the person do not hold a restart; the ones the host is working on do.
func TestWhichPersonItemsHoldARestart(t *testing.T) {
	for kind, holds := range map[string]bool{
		coderhost.ItemStalledMission: false, coderhost.ItemBlockedTask: false, coderhost.ItemBossPaused: false, coderhost.ItemPursuitWaiting: false, coderhost.ItemFinishDecide: false,
		coderhost.ItemParkedQuestion: true, coderhost.ItemPlanApproval: true, coderhost.ItemBudgetRequest: true, coderhost.ItemAncestorQuestion: true,
	} {
		if got := itemHoldsRestart(kind); got != holds {
			t.Errorf("%s holds a restart: %v, want %v", kind, got, holds)
		}
	}
}
