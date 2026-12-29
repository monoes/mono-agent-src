package coderhost

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

func TestBossSpawnSkipsFirstCallAdviceRefusal(t *testing.T) {
	ctx := context.Background()
	r := newBossRig(t, 0, 10)
	boss := NewLeadScope(Caller{ProfileID: "p", ConversationID: "m"}, BindingNone)

	// Boss session (boss=true) must succeed on the VERY FIRST spawn call without ErrSpawnAdvice.
	sreq := SessionSpawnRequest{
		Title:     "Parallel Team A",
		Goal:      "build component A",
		Kind:      tasks.SessionKindDirection,
		Reason:    ReasonParallel,
		BudgetUSD: 1,
	}
	out, err := r.st.SpawnSession(ctx, boss, "p", sreq)
	if err != nil {
		t.Fatalf("boss first SpawnSession failed (must not return ErrSpawnAdvice): %v", err)
	}
	if out.TaskSessionID == 0 || out.ConversationID == "" {
		t.Fatalf("unexpected spawn result: %+v", out)
	}

	// Invalid reason is still rejected for a boss session.
	bad := sreq
	bad.Title = "Bad Reason Team"
	bad.Reason = "not_a_real_reason"
	if _, err := r.st.SpawnSession(ctx, boss, "p", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("boss invalid reason: got %v, want ErrInvalid", err)
	}
}

func TestChildAccessFullErrorMentionsWorkspaceAndCoding(t *testing.T) {
	_, err := childAccess(ai.AccessFull, ai.AccessFull)
	if !errors.Is(err, ErrAccess) {
		t.Fatalf("got %v, want ErrAccess", err)
	}
	want := `a spawned session never gets full access (use "workspace" or "coding" instead); the operator grants full access`
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %q, want substring %q", err.Error(), want)
	}
}

func TestChildRuntimeMatchesParentModelAliases(t *testing.T) {
	cases := []struct {
		name        string
		parentModel string
		reqModel    string
		wantOK      bool
	}{
		{"empty inherits", "claude-opus-5-6", "", true},
		{"exact match", "claude-opus-5-6", "claude-opus-5-6", true},
		{"case insensitive exact", "claude-opus-5-6", "CLAUDE-OPUS-5-6", true},
		{"opus alias", "claude-opus-5-6", "opus", true},
		{"opus alias uppercase", "claude-opus-5-6", "OPUS", true},
		{"claude-opus alias", "claude-opus-5-6", "claude-opus", true},
		{"dot version alias", "claude-opus-5-6", "claude-opus-5.6", true},
		{"sonnet alias", "claude-sonnet-4-6", "sonnet", true},
		{"haiku alias", "claude-haiku-4-5", "haiku", true},
		{"provider prefix stripped", "anthropic/claude-opus-5-6", "claude-opus-5-6", true},
		{"different family sonnet on opus", "claude-opus-5-6", "sonnet", false},
		{"different family full name", "claude-opus-5-6", "claude-sonnet-4-6", false},
		{"different version", "claude-opus-5-6", "claude-opus-4-5", false},
		{"bare vendor name rejected", "claude-opus-5-6", "claude", false},
		{"too short token rejected", "claude-opus-5-6", "5", false},
		{"empty parent rejects non-empty req", "", "opus", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := ai.Conversation{RuntimeID: "claude", ProviderID: "anthropic", Model: tc.parentModel}
			_, _, gotModel, err := childRuntime(parent, SpawnRequest{Model: tc.reqModel})
			if tc.wantOK {
				if err != nil {
					t.Fatalf("childRuntime(%q, %q) unexpected error: %v", tc.parentModel, tc.reqModel, err)
				}
				if gotModel != tc.parentModel {
					t.Fatalf("got model %q, want parent model %q", gotModel, tc.parentModel)
				}
			} else {
				if !errors.Is(err, ErrAccess) {
					t.Fatalf("childRuntime(%q, %q) = %v, want ErrAccess", tc.parentModel, tc.reqModel, err)
				}
			}
		})
	}
}

func TestBossStopChildStopsSubtreeAndClearsPersonItems(t *testing.T) {
	ctx := context.Background()
	r := newBossRig(t, 2, 10)
	n, l := &rNop{}, &rLedger{used: map[string]int64{}, ids: map[string]bool{}}
	lim := ops.AskLimits{SpendMicro: 5_000_000, Tasks: 5, Access: "workspace", Depth: 8}
	e := &ops.Enforcer{Charters: planCharters{lim}, Facts: r.st.NewDoomsdayFacts(), Ledger: l, Auditor: n, Parker: n, Bounds: SpendBounds(), Bosses: treeBosses{r.st.db}}
	r.st.SetDoomsdayRoute(&DoomsdayRoute{Enforcer: e})

	boss := NewLeadScope(Caller{ProfileID: "p", ConversationID: "m"}, BindingNone)
	child1 := r.dirs[0] // conv "k1"
	child2 := r.dirs[1] // conv "k2"

	// Create a grandchild task session under child1.
	ts := tasks.NewStore(r.st.db)
	addConversation(t, r.st, "gc1", "/work/gc1")
	if err := r.st.SetRole("p", "gc1", "child", "k1"); err != nil {
		t.Fatal(err)
	}
	grandchild, err := ts.CreateSession(ctx, "p", tasks.SessionInput{
		Title: "Grandchild", Goal: "subwork", ConversationID: "gc1", ParentSessionID: child1.ID, Kind: tasks.SessionKindTask, CarvedUSD: 0.5,
	}, runOperator)
	if err != nil {
		t.Fatal(err)
	}

	// Raise person items on child1 and grandchild:
	// 1. Plan approval item for grandchild (filed on boss's conversation "m", ref_id = grandchild.ID)
	if err := r.st.RaisePersonItem(ctx, "p", "m", grandchild.ID); err != nil {
		t.Fatal(err)
	}
	// 2. Critical ancestor ask from child1 ("k1")
	res, err := r.st.db.Exec(`INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'critical', 'need key', 8, 'open', '2026-01-01T00:00:00Z')`, child1.ID, r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	askID, _ := res.LastInsertId()
	if err := r.st.addPersonItem("p", "k1", ItemAncestorQuestion, "", askID); err != nil {
		t.Fatal(err)
	}
	// 3. Budget request from child1 ("k1")
	res, err = r.st.db.Exec(`INSERT INTO coder_budget_requests (profile_id, session_id, lead_conversation_id, target, target_conversation_id, amount_usd, budget_usd, spent_usd, status, created_at)
		VALUES ('p', ?, 'k1', 'lead', 'k1', 1.0, 0, 0, 'open', '2026-01-01T00:00:00Z')`, child1.ID)
	if err != nil {
		t.Fatal(err)
	}
	bID, _ := res.LastInsertId()
	if err := r.st.addPersonItem("p", "k1", ItemBudgetRequest, "", bID); err != nil {
		t.Fatal(err)
	}
	// 4. Unrelated open item on child2 ("k2") that must remain untouched!
	res, err = r.st.db.Exec(`INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k2', ?, 'm', 'parent', 'critical', 'still active', 12, 'open', '2026-01-01T00:00:00Z')`, child2.ID, r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	ask2ID, _ := res.LastInsertId()
	if err := r.st.addPersonItem("p", "k2", ItemAncestorQuestion, "", ask2ID); err != nil {
		t.Fatal(err)
	}

	// Before stopping child1, all items are open.
	before, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(before) < 3 {
		t.Fatalf("expected at least 3 open person items before stop, got %d: %+v", len(before), before)
	}

	// Boss cannot stop its own session.
	if _, err := r.st.BossStopChild(ctx, boss, "p", r.boss.ID, "self"); !errors.Is(err, ErrNotYours) {
		t.Fatalf("stopping own session: got %v, want ErrNotYours", err)
	}

	// Stop child1 -> stops grandchild + child1, stops their idle coder sessions, clears their person items.
	got, err := r.st.BossStopChild(ctx, boss, "p", child1.ID, "blocked and superseded")
	if err != nil {
		t.Fatalf("BossStopChild failed: %v", err)
	}
	if got.Session != child1.ID || got.State != string(tasks.SessionStopped) {
		t.Fatalf("unexpected result: %+v", got)
	}
	if len(got.StoppedSessions) != 2 {
		t.Fatalf("expected 2 stopped sessions (grandchild + child1), got %v", got.StoppedSessions)
	}
	if got.ClosedPersonItems < 3 {
		t.Fatalf("expected at least 3 closed person items, got %d", got.ClosedPersonItems)
	}

	// Verify both task sessions are now stopped.
	for _, id := range []int64{child1.ID, grandchild.ID} {
		se, err := ts.GetSession(ctx, "p", id, runOperator)
		if err != nil || se.State != tasks.SessionStopped {
			t.Fatalf("session #%d: state=%v err=%v, want stopped", id, se.State, err)
		}
	}
	// Verify child1 and grandchild coder sessions are stopped.
	for _, conv := range []string{"k1", "gc1"} {
		if !r.st.sessionStopped("p", conv) {
			t.Fatalf("coder session %s was not stopped", conv)
		}
	}
	// Verify budget request was voided.
	var bStatus string
	if err := r.st.db.QueryRow(`SELECT status FROM coder_budget_requests WHERE id = ?`, bID).Scan(&bStatus); err != nil || bStatus != BudgetRequestVoid {
		t.Fatalf("budget request status = %q err=%v, want void", bStatus, err)
	}
	// Verify OpenPersonItems now only contains child2's active ask.
	after, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].ConversationID != "k2" {
		t.Fatalf("after BossStopChild, OpenPersonItems = %+v, want only k2's item", after)
	}

	// Idempotent: calling BossStopChild again on already-stopped child1 succeeds.
	again, err := r.st.BossStopChild(ctx, boss, "p", child1.ID, "again")
	if err != nil || len(again.StoppedSessions) != 0 {
		t.Fatalf("idempotent BossStopChild: res=%+v err=%v", again, err)
	}
}

func TestOpenPersonItemsIgnoresDeadChildSessions(t *testing.T) {
	ctx := context.Background()
	r := newBossRig(t, 2, 10)
	ts := tasks.NewStore(r.st.db)

	// Child 1 ("d1"): create a draft child session and file a plan approval item on boss's conv "m".
	addConversation(t, r.st, "d1", "/work/d1")
	if err := r.st.SetRole("p", "d1", "child", "m"); err != nil {
		t.Fatal(err)
	}
	draftChild, err := ts.CreateSession(ctx, "p", tasks.SessionInput{
		Title: "Draft Child", Goal: "draft", ConversationID: "d1", ParentSessionID: r.boss.ID, Kind: tasks.SessionKindDirection, CarvedUSD: 0.5,
	}, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.RaisePersonItem(ctx, "p", "m", draftChild.ID); err != nil {
		t.Fatal(err)
	}

	// Child 2 ("k1"): file a critical ancestor ask and a parked question.
	res, err := r.st.db.Exec(`INSERT INTO coder_session_asks (profile_id, asker_session, asker_conv, ancestor_session, ancestor_conv, level, importance, question, bytes, status, created_at)
		VALUES ('p', ?, 'k1', ?, 'm', 'parent', 'critical', 'q1', 2, 'open', '2026-01-01T00:00:00Z')`, r.dirs[0].ID, r.boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	askID, _ := res.LastInsertId()
	if err := r.st.addPersonItem("p", "k1", ItemAncestorQuestion, "", askID); err != nil {
		t.Fatal(err)
	}
	if err := r.st.addPersonItem("p", "k1", ItemChildStuck, "", r.boss.ID); err != nil {
		t.Fatal(err)
	}

	// Before stopping, all 3 items are open.
	items, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 open person items, got %d: %+v", len(items), items)
	}

	// Stop d1's coder session (while its task_session is still draft and item's conv is boss "m").
	if _, err := r.st.StopIfIdle("p", "d1"); err != nil {
		t.Fatal(err)
	}
	// Stop k1's task_session (while k1's coder_session is STILL 'idle'!).
	if _, err := ts.StopSession(ctx, "p", r.dirs[0].ID, runOperator); err != nil {
		t.Fatal(err)
	}

	// OpenPersonItems must now return 0 items because both child sessions have ended.
	after, err := r.st.OpenPersonItems("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("dead child sessions still produced %d open person items: %+v", len(after), after)
	}
}
