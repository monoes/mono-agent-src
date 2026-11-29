package doomsday

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// spawnAsLead is mission_session_spawn from the lead scope of conv (the advisory refuses a small scope once, so a refusal
// is asked again, as the tool's caller would).
func spawnAsLead(t *testing.T, r *realChat, conv string) (coderhost.SessionSpawned, error) {
	t.Helper()
	sc := coderhost.NewLeadScope(coderhost.Caller{ProfileID: "p1", ConversationID: conv}, coderhost.BindingNone)
	req := coderhost.SessionSpawnRequest{Title: "Planner", Kind: tasks.SessionKindDirection, Goal: "plan it", Reason: coderhost.SpawnReasons[0]}
	out, err := coderhost.NewStore(r.db).SpawnSession(context.Background(), sc, "p1", req)
	if errors.Is(err, coderhost.ErrSpawnAdvice) {
		out, err = coderhost.NewStore(r.db).SpawnSession(context.Background(), sc, "p1", req)
	}
	return out, err
}

// checkStartedBoss: the bound boss runs on the charter's basis and its coder session is a master, and it can spawn a direction
// whose chat is a dynamic org (#1810, #1813).
func checkStartedBoss(t *testing.T, r *realChat, session int64, conv string) {
	t.Helper()
	se, err := tasks.NewStore(r.db).GetSession(context.Background(), "p1", session, bossActor)
	if err != nil {
		t.Fatal(err)
	}
	if !se.Boss || se.State != tasks.SessionRunning || se.ApprovalBasis != tasks.ApprovalCharter || se.Counts.Total != 0 {
		t.Fatalf("the bound boss: %+v", se)
	}
	cs, ok, err := coderhost.NewStore(r.db).GetSession("p1", conv)
	if err != nil || !ok || cs.Role != "master" {
		t.Fatalf("the boss's coder session: %+v %v %v", cs, ok, err)
	}
	made, err := spawnAsLead(t, r, conv)
	if err != nil {
		t.Fatalf("the boss cannot spawn: %v", err)
	}
	kid, err := tasks.NewStore(r.db).GetSession(context.Background(), "p1", made.TaskSessionID, bossActor)
	if err != nil || kid.ParentSessionID != session || kid.Kind != tasks.SessionKindDirection {
		t.Fatalf("the spawned session: %+v %v", kid, err)
	}
	st, _ := ai.NewAIStore(r.db)
	c, err := st.GetConversation(made.ConversationID, "p1")
	if err != nil || c.OrgMode != ai.OrgModeDynamic {
		t.Fatalf("the direction's chat: %+v %v", c, err)
	}
}

// The start from a chat (makeBoss, then the real engine's bind) leaves a boss that can spawn its first session.
func TestTheBossAChatStartBindsCanSpawn(t *testing.T) {
	r := newRealChat(t)
	out, err := r.start(t)
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var session int64
	var conv string
	if err := r.db.QueryRow(`SELECT id, conversation_id FROM task_sessions WHERE profile_id = 'p1' AND doomsday_charter_id <> ''`).Scan(&session, &conv); err != nil {
		t.Fatalf("no bound boss: %v %s", err, out)
	}
	checkStartedBoss(t, r, session, conv)
}

// The terminal start with --boss-session binds a boss made by `boss new` the same way.
func TestTheBossATerminalStartBindsCanSpawn(t *testing.T) {
	r := newRealChat(t)
	ref, err := DBChatStart{Open: r.deps.ChatStart().(DBChatStart).Open, Profile: func() string { return "p1" }}.MakeBoss(context.Background(), r.chat, "g")
	if err != nil {
		t.Fatal(err)
	}
	h := fullHashJSON(t, r.rig, r.charter) // the rig prints JSON
	if out, err := run(t, r.deps, "", "start", "--charter", r.charter, "--yes-i-lift", "--hash", h, "--boss-session", itoa(ref.SessionID)); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	checkStartedBoss(t, r, ref.SessionID, ref.ConversationID)
}

// No run that is going, no start: a bind for a run that is not running stamps nothing and leaves the session a draft, solo.
func TestTheBossIsNotStartedWithoutARunningRun(t *testing.T) {
	r := newRealChat(t)
	ref, err := DBChatStart{Open: r.deps.ChatStart().(DBChatStart).Open, Profile: func() string { return "p1" }}.MakeBoss(context.Background(), r.chat, "g")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('p1', 1, 'c1', 'stop-requested', x'00')`); err != nil {
		t.Fatal(err)
	}
	if err := r.w.designateBoss(context.Background(), ref.SessionID, Entry{CharterID: "c1", Generation: 1}); err == nil {
		t.Fatal("a boss was bound to a run that is not running")
	}
	se, err := tasks.NewStore(r.db).GetSession(context.Background(), "p1", ref.SessionID, bossActor)
	if err != nil || se.Boss || se.State != tasks.SessionDraft || se.ApprovalBasis != "" {
		t.Fatalf("the refused bind changed the session: %+v %v", se, err)
	}
	if cs, ok, _ := coderhost.NewStore(r.db).GetSession("p1", ref.ConversationID); ok && cs.Role == "master" {
		t.Fatal("the refused bind made the coder session a master")
	}
}
