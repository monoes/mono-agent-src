package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/ai"
	doomsdaycli "github.com/monoes/mono-agent/internal/cli/doomsday"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/mcp"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// #1746: what `doomsday run` leads to, from the open chat through `boss new`, the run's stamp, the queued first turn and the
// host's launch to the tools the boss's model is handed. The chat's and the boss's org mode are stored as solo on the way,
// no MCP server of the user's is involved, and the listing marks the boss.
func TestBossTurnToolSurfaceUnderDoomsdayRun(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "")
	t.Setenv(mcp.BossToolsEnv, "")
	dbPath := newChatCLITestDB(t)
	bin, _, toolsCopy, _ := writeCapturingMonomind(t)
	withCoderCaps(t, append(monomind.CoderCapabilities, monomind.CapAgentExecFullAccessTools, monomind.CapAgentExecAccessRead)...)
	withCoderScan(t, orgScan(true))
	setCoderSettings(t, dbPath, coderSettings{Enabled: true})
	store, db := openTestChatStore(t, dbPath), rawDB(t, dbPath)
	cfg := testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true})
	orig := startHostProcess
	t.Cleanup(func() { startHostProcess = orig })
	startHostProcess = func(c *Deps) error { // stands in for the detached host: takes the lock
		release, err := daemonhb.LockFile(hostLockPath(c))
		t.Cleanup(func() { release() })
		return err
	}

	// the open chat and its boss, solo as an older build or a later toggle would leave them
	front := seedConv(t, store, db, ai.AccessFull, "2026-10-22T10:00:02Z")
	if _, err := db.Exec(`INSERT INTO coder_sessions (profile_id, conversation_id, state, chat_mode, created_at, updated_at) VALUES ('default', ?, 'idle', 'open', 'x', 'x')`, front.ID); err != nil {
		t.Fatal(err)
	}
	boss := doomsdaycli.BossCommand(doomsdaycli.BossDeps{
		Open:         func() (*sql.DB, func(), error) { return db, func() {}, nil },
		Profile:      func() string { return "default" },
		OperatorGate: func(string) error { return nil },
		JSON:         func() bool { return true },
	})
	var out strings.Builder
	boss.SetOut(&out)
	boss.SetArgs([]string{"new", "--conversation", front.ID})
	if err := boss.Execute(); err != nil {
		t.Fatal(err)
	}
	var ref doomsdaycli.BossRef
	if err := json.Unmarshal([]byte(out.String()), &ref); err != nil {
		t.Fatalf("boss new: %v %s", err, out.String())
	}
	for _, q := range []string{
		`INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('default', 1, 'c1', 'running', x'00')`,
		`UPDATE ai_chat_conversations SET org_mode = 'solo'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	// the run's stamp as `start --boss-session` makes it: it also starts the boss's plan on the charter
	if _, err := tasks.NewStore(db).StartBossSession(context.Background(), "default", ref.SessionID, tasks.Actor{Kind: tasks.Human, Name: "operator"},
		func(ctx context.Context, x tasks.Queryer) error {
			_, err := x.ExecContext(ctx, `UPDATE task_sessions SET doomsday_charter_id = 'c1', doomsday_generation = 1 WHERE id = ?`, ref.SessionID)
			return err
		}); err != nil {
		t.Fatal(err)
	}

	cmd, err := QueueBossFirstTurn(cfg, ref.ConversationID, BossFirstTurn{RunID: "default/1", CharterHash: "c1c1c1c1", Goal: "g"})
	if err != nil {
		t.Fatal(err)
	}
	launcher := &bossFakeLauncher{}
	host := &coderhost.Host{Store: coderhost.NewStore(db), L: launcher, Mesh: bossFakeMesh{}, Poll: time.Millisecond}
	if err := host.Tick(); err != nil {
		t.Fatal(err)
	}
	prompt, ok := launcher.message(ref.ConversationID, cmd.TurnID)
	if !ok {
		t.Fatal("the host did not launch the boss's first turn")
	}
	cs := coderhost.NewStore(db)
	tok, err := cs.IssueSessionToken("default", ref.ConversationID, cmd.TurnID)
	if err != nil {
		t.Fatal(err)
	}
	if err := cs.BindSessionToken("default", ref.ConversationID, cmd.TurnID, os.Getpid(), coderhost.ProcStamp(os.Getpid())); err != nil {
		t.Fatal(err)
	}
	t.Setenv(coderhost.SessionTokenEnv, tok)
	handOffMissionToken(t, "")
	if o, err := runChatCmd(t, dbPath, bin, "--conversation", ref.ConversationID, "--turn", cmd.TurnID, "--", prompt); err != nil {
		t.Fatalf("the boss's turn: %v\n%s", err, o)
	}

	got := toolNamesIn(t, toolsCopy)
	for _, want := range []string{"mission_session_spawn", "session_boss_strategy_propose"} {
		if !slices.Contains(got, want) {
			t.Errorf("the boss's turn lacks %s: %v", want, got)
		}
	}
	if list, code := runSessionsCLI(t, cfg, "list"); code != 0 || !strings.Contains(list, `"boss": true`) && !strings.Contains(list, `"boss":true`) {
		t.Errorf("sessions list does not mark the boss: %d %s", code, list)
	}
}

// A boss tool called as a caller tool runs in this process for the turn's profile and its token, and reaches the build's
// caller; a tool that is no boss tool is refused.
func TestCallBossToolRunsForTheTurnsToken(t *testing.T) {
	r := newSteerRig(t, true)
	if _, err := r.db.Exec(`INSERT INTO coder_sessions (profile_id, conversation_id, state, turn_id, created_at, updated_at) VALUES ('default', ?, 'running', 't1', 'x', 'x')`, r.bossCon.ID); err != nil {
		t.Fatal(err)
	}
	cs := coderhost.NewStore(r.db)
	tok, err := cs.IssueSessionToken("default", r.bossCon.ID, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := cs.BindSessionToken("default", r.bossCon.ID, "t1", os.Getpid(), coderhost.ProcStamp(os.Getpid())); err != nil {
		t.Fatal(err)
	}
	t.Setenv(coderhost.SessionTokenEnv, tok)
	called := ""
	mcp.SetBossStrategyCaller(func(_ context.Context, _ *sql.DB, _, profile string, _ int64, op string, _ json.RawMessage) (mcp.BossStrategyResult, error) {
		called = profile + " " + op
		return mcp.BossStrategyResult{Accepted: true}, nil
	})
	t.Cleanup(func() { mcp.SetBossStrategyCaller(nil) })
	opts := mcp.Options{DBPath: r.dbPath}
	args := json.RawMessage(`{"profile":"someone-else","title":"a","rationale":"b","criteria":["c"]}`)
	if _, err := mcp.CallBossTool(context.Background(), opts, "default", "session_boss_strategy_propose", args); err != nil || called != "default strategy.propose" {
		t.Fatalf("propose: %v %q", err, called)
	}
	if _, err := mcp.CallBossTool(context.Background(), opts, "default", "workflow_list", nil); err == nil {
		t.Fatal("a tool that is no boss tool ran")
	}
}
