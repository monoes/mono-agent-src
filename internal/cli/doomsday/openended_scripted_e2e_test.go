package doomsday

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	taskcli "github.com/monoes/mono-agent/internal/cli/task"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/epoch"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/types"
	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/mcp"
	"github.com/monoes/mono-agent/internal/missionrecord"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/tasks"
)

// An open-ended run from its start to its finish with no model (#1829). The start from a chat, the run's store and
// witness, the ops route, the host's check-in that wakes the boss, the strategy host and its judge, the finish engine
// and the operator's finish verbs are all real, over one database. The stand-ins are the ones of this package's rigs:
// the kernel and service manager (wire_test.go), the judge's and the verifier's model, and the strategy clock. The
// turns are scripted: a turn of the boss or of a direction's lead is the host's turn runner (the command marked done, the
// turn's session token minted and the turn row written, as the host does) around the tool calls a model would make. The
// boss calls its tools through their own handlers with the arguments a model sends: the session_boss_* tools through the
// app's MCP server (holding the turn's token, as the boss's MCP process does), and mission_session_spawn through the
// lead's conductor (Conductor.Handle). The stand-ins on those paths are the adapters a build wires in package main or in
// the chat (bossInstallers, leadSpawner). A direction's lead works its session's board as its `task` commands do. Each
// turn's cost is charged the way the chat charges a lead's turn (Conductor.ChargeLeadTurn). The person's acts are the
// operator's commands (`task session budget`, `doomsday finish`, `doomsday rubric`). The record of the run
// (missionrecord) is read back from the rows the run left.

// openCharterJSON is the finish rig's charter with the per-ask limits the boss's plan approvals are held to.
const openCharterJSON = `{"goal":"ship it","limits":{"budget_micro":5000000,"tree_depth":6},
"criteria":[{"kind":"command","command":"echo hello","expected":"hello"},{"kind":"rubric","text":"the docs read well"}],
"pins":{"boss":{"provider":"p","model":"m","version":"1"},"verifier":{"provider":"p","model":"v","version":"2"},"judging_policy":"j1"},
"per_ask":{"ask_spend_micro":1000000,"ask_tasks":25,"ask_access":"workspace","ask_depth":4,"run_spend_micro":5000000,"run_tasks":50,"answer_classes":["ancestor_question"]}}`

const (
	openBossCost  = 0.05 // each turn of the boss
	openLeadCost  = 0.02 // each turn of a direction's lead
	openJudgeCost = 0.04 // the judge's call
)

type openRun struct {
	*finRig
	chat  *realChat
	host  *coderhost.Host
	strat *StrategyHost
	judge *fakeJudge
	clock *epoch.FakeClock
	ts    *tasks.Store
	boss  int64
	conv  string    // the boss's conversation
	pass  time.Time // the host's check-in clock
	dirs  []openDirection
}

type openDirection struct {
	session int64
	conv    string
	turn    string // the turn of its first message
}

// lead is the direction's lead as its session token names it on the task board.
func (d openDirection) lead() tasks.Actor {
	return tasks.Actor{Kind: tasks.Agent, Name: "lead-" + d.conv, Session: d.session, Conversation: d.conv}
}

func newOpenRun(t *testing.T) *openRun {
	t.Helper()
	fr := newFinRig(t, openCharterJSON)
	InstallDepthPoliciesWith(testKeys)
	t.Cleanup(func() { tasks.SetDefaultDepthPolicy(nil); coderhost.SetDefaultDepthPolicy(nil) })
	fr.w.InstallOps(fr.host)
	r := &openRun{finRig: fr, ts: tasks.NewStore(fr.w.DB), judge: &fakeJudge{status: types.CritProgressing},
		clock: epoch.NewFakeClock(time.Unix(1_800_000_000, 0))}
	r.chat = chatStartOn(t, fr.wireRig, &storage.Database{DB: fr.w.DB})
	r.charter = writeCharter(t, openCharterJSON)
	r.host = &coderhost.Host{Store: fr.host}
	r.pass = time.Now().Add(2 * time.Minute)
	r.bossInstallers(t)
	return r
}

// bossInstallers wires the boss's MCP tools to the rig's run, as cmd/monoagentcli/doomsday_engine.go and
// doomsday_strategy.go wire them to the CLI's: the route on the call's coder store, finish.begin, the strategy
// operations and the finish-ready reading. The proposals go through the novelty gate with an empty corpus (noHits), as
// in the strategy rig: with none, the gate takes one unchecked proposal per epoch.
func (r *openRun) bossInstallers(t *testing.T) {
	mcp.SetBossRouteInstaller(func(_ context.Context, st *coderhost.Store, _ *sql.DB, _, _ string) error {
		r.w.InstallOps(st)
		return nil
	})
	mcp.SetBossFinishBeginner(func(ctx context.Context, _ *sql.DB, _, _ string, session int64) (mcp.BossFinishResult, error) {
		res, err := r.w.BossFinishBegin(ctx, session)
		return mcp.BossFinishResult{Generation: res.Generation, Accepted: res.Accepted, Refused: res.Refused, State: res.State, Lines: res.Lines}, err
	})
	mcp.SetBossStrategyCaller(func(ctx context.Context, _ *sql.DB, _, _ string, session int64, op string, args json.RawMessage) (mcp.BossStrategyResult, error) {
		res, err := r.w.BossStrategyWith(ctx, StrategyExtras{Similar: noHits}, session, op, args)
		return mcp.BossStrategyResult{Op: res.Op, Accepted: res.Accepted, DirectionID: res.DirectionID, Outcome: string(res.Outcome),
			MatchedID: res.MatchedID, State: string(res.State)}, err
	})
	mcp.SetBossFinishReadyReader(func(ctx context.Context, _ *sql.DB, _, _ string, session int64) (mcp.BossFinishReadyResult, error) {
		v, err := r.wiring().FinishReady(ctx, session)
		return mcp.BossFinishReadyResult{Ready: v.Ready, Reason: v.Reason, Epoch: v.Epoch, JudgmentAgeSeconds: v.JudgmentAgeSeconds,
			MarkerRecorded: v.Recorded, GaveUp: v.GaveUp}, err
	})
	t.Cleanup(func() {
		mcp.SetBossRouteInstaller(nil)
		mcp.SetBossFinishBeginner(nil)
		mcp.SetBossStrategyCaller(nil)
		mcp.SetBossFinishReadyReader(nil)
	})
}

// bossTool calls one of the boss's MCP tools as the boss's turn does: a tools/call to the app's MCP server, which serves
// the boss tools only, with the profile and the model's arguments, as the holder of the turn's session token. It returns
// the result's JSON object, and fails the test on an error result.
func (r *openRun) bossTool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	args["profile"] = "p1"
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	var out bytes.Buffer
	if err := mcp.NewServer(mcp.Options{DBPath: r.dbPath(t), AllowBossTools: true}).Serve(bg, bytes.NewReader(append(line, '\n')), &out); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var resp struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil || resp.Error != nil || resp.Result.IsError || len(resp.Result.Content) == 0 {
		t.Fatalf("%s: %v %s", name, err, out.String())
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &res); err != nil {
		t.Fatalf("%s: %v %s", name, err, out.String())
	}
	return res
}

// leadSpawner is the chat's dynorg.SessionSpawner (internal/cli/chat/chat_mission_spawn.go) for this rig: the lead scope of
// the turn's verified session token, then the host's SpawnSession. It starts no task children (Ready is false).
type leadSpawner struct{ st *coderhost.Store }

func (l leadSpawner) SpawnSession(ctx context.Context, a dynorg.SessionSpawnArgs) (dynorg.SessionSpawnResult, error) {
	c, err := l.st.CallerFor(os.Getenv(coderhost.SessionTokenEnv), "p1")
	if err != nil {
		return dynorg.SessionSpawnResult{}, err
	}
	out, err := l.st.SpawnSession(ctx, coderhost.NewLeadScope(c, coderhost.BindingNone), "p1", coderhost.SessionSpawnRequest{Title: a.Title, Goal: a.Goal,
		Kind: a.Kind, Reason: a.Reason, TaskIDs: a.TaskIDs, BudgetUSD: a.BudgetUSD, Access: a.Access, Runtime: a.Runtime, Model: a.Model})
	if errors.Is(err, coderhost.ErrSpawnAdvice) {
		return dynorg.SessionSpawnResult{}, fmt.Errorf("%w; run it here, or repeat with a reason that applies", dynorg.ErrSpawnAdvised)
	}
	if err != nil {
		return dynorg.SessionSpawnResult{}, err
	}
	return dynorg.SessionSpawnResult{ConversationID: out.ConversationID, TaskSessionID: out.TaskSessionID, Kind: out.Kind, Title: out.Title,
		Depth: out.Depth, Access: out.Access, BudgetUSD: out.BudgetUSD}, nil
}

func (leadSpawner) Ready() bool { return false }
func (leadSpawner) Facts(context.Context, int64, int64) (dynorg.ChildFacts, error) {
	return dynorg.ChildFacts{}, errors.New("no task children in this rig")
}
func (leadSpawner) Spawn(context.Context, int64, int64, string) error {
	return errors.New("no task children in this rig")
}
func (leadSpawner) Mark(context.Context, int64, int64, string, float64) error {
	return errors.New("no task children in this rig")
}
func (leadSpawner) Report(context.Context, string) string { return "" }

// start is the person's start from the chat, confirmed with the phrase the app shows for the charter's hash; it binds
// the boss and starts the strategy host over the run.
func (r *openRun) start(t *testing.T) {
	t.Helper()
	if out, err := r.chat.start(t); err != nil {
		t.Fatalf("the start: %v %s", err, out)
	}
	r.deps.JSONOutput = func() bool { return false } // the finish verbs below are read as text
	if len(r.chat.turns) != 1 {
		t.Fatalf("the start queued %d first turns", len(r.chat.turns))
	}
	if err := r.w.DB.QueryRow(`SELECT id, conversation_id FROM task_sessions WHERE profile_id = 'p1' AND doomsday_charter_id <> ''`).Scan(&r.boss, &r.conv); err != nil {
		t.Fatalf("no bound boss: %v", err)
	}
	judgeExec := func(ctx context.Context, o monomind.ExecOptions, on func(monomind.Event)) (*monomind.TurnResult, error) {
		res, err := r.judge.exec(ctx, o, on)
		if res != nil {
			res.CostUSD, res.HasCostUSD = openJudgeCost, true
		}
		return res, err
	}
	d, err := r.w.StrategyHostDeps(bg, StrategyExtras{JudgeExec: judgeExec, Clock: r.clock, Similar: noHits, JudgeStopPoll: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if r.strat, err = NewStrategyHost(d); err != nil {
		t.Fatal(err)
	}
	if tk, err := r.strat.Tick(bg); err != nil || tk.Epoch == nil || tk.Epoch.Outcome != epoch.OutcomeIdle {
		t.Fatalf("warm-up tick %+v %v", tk, err)
	}
}

// turn plays one turn of conv as the host runs it: the turn's command (if one is queued) done, the turn's session token
// minted and held, body run with the lead's conductor, the turn row written from the turn's start to its end, and the
// turn's cost charged the way the chat charges a lead's turn.
func (r *openRun) turn(t *testing.T, conv, turnID, prompt string, cost float64, body func(c *dynorg.Conductor)) {
	t.Helper()
	ctx := context.Background()
	c := dynorg.New(ctx, dynorg.Config{Cwd: t.TempDir(),
		Mission:  &dynorg.MissionConfig{Store: r.ts, ProfileID: "p1", ConversationID: conv, Actor: "lead-" + conv, Access: "full", Confirmed: true},
		Missions: &dynorg.MissionRun{Store: r.ts, ProfileID: "p1", Children: leadSpawner{r.host.Store}}})
	defer c.Close()
	start := time.Now().UTC()
	if _, err := r.w.DB.Exec(`UPDATE coder_session_commands SET status = 'done' WHERE profile_id = 'p1' AND conversation_id = ? AND turn_id = ?`, conv, turnID); err != nil {
		t.Fatal(err)
	}
	// The host runs the turn: the session is running it, and its token is bound to the turn's process, this one.
	st := r.host.Store
	x, _, err := st.GetSession("p1", conv)
	if err != nil {
		t.Fatal(err)
	}
	x.State, x.TurnID = coderhost.StateRunning, turnID
	if err := st.SaveSession(x); err != nil {
		t.Fatal(err)
	}
	tok, err := st.IssueSessionToken("p1", conv, turnID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindSessionToken("p1", conv, turnID, os.Getpid(), coderhost.ProcStamp(os.Getpid())); err != nil {
		t.Fatal(err)
	}
	t.Setenv(coderhost.SessionTokenEnv, tok)
	body(c)
	if err := st.RevokeSessionTokensErr("p1", conv); err != nil {
		t.Fatal(err)
	}
	if x, _, err = st.GetSession("p1", conv); err != nil {
		t.Fatal(err)
	}
	x.State, x.TurnID = coderhost.StateIdle, ""
	if err := st.SaveSession(x); err != nil {
		t.Fatal(err)
	}
	c.ChargeLeadTurn(ctx, cost)
	end := time.Now().UTC()
	if _, err := r.w.DB.Exec(`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, owner_instance_id, prompt, status, reason, last_committed_seq, created_at, updated_at)
		VALUES (?, ?, 'p1', 'host-x', ?, 'completed', '', 0, ?, ?)`, turnID, conv, prompt, start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
}

// wake runs the host's check-in pass two minutes after the last and returns the boss's wake it queued ("" when none).
func (r *openRun) wake(t *testing.T) (turnID, text string) {
	t.Helper()
	r.pass = r.pass.Add(2 * time.Minute)
	r.host.CheckinPassForTest(t, r.pass)
	err := r.w.DB.QueryRow(`SELECT turn_id, message FROM coder_session_commands WHERE profile_id = 'p1' AND conversation_id = ? AND status = 'pending'`, r.conv).Scan(&turnID, &text)
	if err != nil {
		return "", ""
	}
	return turnID, text
}

func (r *openRun) mustWake(t *testing.T, why string) (turnID, text string) {
	t.Helper()
	turnID, text = r.wake(t)
	if turnID == "" || !strings.HasPrefix(turnID, coderhost.CheckinTurnPrefix) || !strings.Contains(text, "[CHECK-IN] Boss wake-up") {
		t.Fatalf("the boss was not woken (%s): %q %q", why, turnID, text)
	}
	if !strings.Contains(text, why) {
		t.Fatalf("the boss was woken, but not for %q: %s", why, text)
	}
	return turnID, text
}

// dbPath is the file of the run's database.
func (r *openRun) dbPath(t *testing.T) string {
	t.Helper()
	var path string
	if err := r.w.DB.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	return path
}

// firstTurn is the turn of the first message queued for conv.
func (r *openRun) firstTurn(t *testing.T, conv string) string {
	t.Helper()
	var turn string
	if err := r.w.DB.QueryRow(`SELECT turn_id FROM coder_session_commands WHERE profile_id = 'p1' AND conversation_id = ? AND status = 'pending' ORDER BY id LIMIT 1`, conv).Scan(&turn); err != nil {
		t.Fatalf("no first message for %s: %v", conv, err)
	}
	return turn
}

// operatorTask runs `monoagentcli task ARGS...` as the operator at the terminal, on the run's database.
func (r *openRun) operatorTask(t *testing.T, args ...string) {
	t.Helper()
	path := r.dbPath(t)
	var out bytes.Buffer
	cmd := taskcli.NewCommand(taskcli.Deps{
		JSONOutput: func() bool { return false },
		ProfileID:  func() string { return "p1" },
		OpenDB: func() (*storage.Database, error) {
			db, err := storage.NewDatabase(path)
			if err != nil {
				return nil, err
			}
			return db, db.ApplyMigrations()
		},
		NotFound:       func(f string, a ...interface{}) error { return fmt.Errorf(f, a...) },
		InvalidInput:   func(f string, a ...interface{}) error { return fmt.Errorf(f, a...) },
		WriteJSON:      func(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) },
		WithJSONErrors: func(*cobra.Command) {},
		Getenv:         func(string) string { return "" },
		NotOperator:    func() string { return "" },
		AddedBy:        func() string { return "" },
	})
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("task %v: %v\n%s", args, err, out.String())
	}
}

// wiring is the run's wiring on the strategy clock, for the boss's reading of the finish-ready state.
func (r *openRun) wiring() Wiring {
	w := r.w
	w.Clock = fakeStopClock{r.clock}
	return w
}

func TestOpenEndedRunFromStartToFinishWithScriptedTurns(t *testing.T) {
	skipWithoutSh(t)
	r := newOpenRun(t)
	r.start(t)
	if tid, _ := r.wake(t); tid != "" {
		t.Fatalf("the boss was woken before its first turn: %s", tid)
	}

	// The boss's first turn: two directions proposed to the strategy layer, and a session spawned for each.
	r.turn(t, r.conv, "t-first", "you are the boss", openBossCost, func(c *dynorg.Conductor) {
		for i, title := range []string{"Parse the input", "Write the output"} {
			if res := r.bossTool(t, "session_boss_strategy_propose", map[string]any{"title": title, "rationale": "the goal needs it", "criteria": []string{"c0"}}); res["accepted"] != true {
				t.Fatalf("propose %q: %v", title, res)
			}
			args, _ := json.Marshal(dynorg.SessionSpawnArgs{Title: title, Kind: tasks.SessionKindDirection, Goal: "plan and do: " + title,
				Reason: coderhost.SpawnReasons[0], BudgetUSD: 0.5})
			out, err := c.Handle(bg, dynorg.ToolMissionSessionSpawn, args)
			if errors.Is(err, dynorg.ErrSpawnAdvised) { // the advisory refuses a small scope once; the boss asks again
				out, err = c.Handle(bg, dynorg.ToolMissionSessionSpawn, args)
			}
			var made dynorg.SessionSpawnResult
			if err != nil || json.Unmarshal([]byte(out), &made) != nil || made.TaskSessionID == 0 {
				t.Fatalf("spawn %d: %v %s", i, err, out)
			}
			r.dirs = append(r.dirs, openDirection{session: made.TaskSessionID, conv: made.ConversationID, turn: r.firstTurn(t, made.ConversationID)})
		}
	})
	r.wake(t) // the host's first sight of the boss: the baseline

	// WORKAROUND (spawned directions hold no budget): a session the boss spawns has no budget of its own, and the per-ask
	// limits count a plan with none as unbounded, so the boss's approval below would park. Until a spawn gives the task
	// session its carve, the person gives each direction its budget at the terminal. Remove this block then.
	for _, d := range r.dirs {
		r.operatorTask(t, "session", "budget", strconv.FormatInt(d.session, 10), "--usd", "0.5")
	}

	// Each direction's lead plans its one task on its session's board (what its `task add --session` does); the plan
	// waits as a draft for the boss.
	for _, d := range r.dirs {
		r.turn(t, d.conv, d.turn, "plan and do", openLeadCost, func(*dynorg.Conductor) {
			if _, err := r.ts.AddSessionTask(bg, "p1", d.session, tasks.SessionTaskInput{Title: "Do it", Acceptance: "rubric: go build passes"}, d.lead()); err != nil {
				t.Fatalf("the direction's plan: %v", err)
			}
		})
	}

	// The host wakes the boss: the sessions below it finished their turns. The boss approves both plans inside the
	// charter's per-ask limits.
	tid, text := r.mustWake(t, "finished its turn")
	r.turn(t, r.conv, tid, text, openBossCost, func(*dynorg.Conductor) {
		for _, d := range r.dirs {
			v, err := r.ts.PlanOf(bg, "p1", d.session, opActor)
			if err != nil {
				t.Fatal(err)
			}
			if res := r.bossTool(t, "session_boss_approve_plan", map[string]any{"session": d.session, "rev": v.Rev, "digest": v.Digest}); res["state"] != string(tasks.SessionRunning) {
				t.Fatalf("the boss's approval of #%d: %v", d.session, res)
			}
		}
	})

	// Each direction's lead takes its task and hands it back with its result.
	for i, d := range r.dirs {
		r.turn(t, d.conv, fmt.Sprintf("dir%d-work", i), "the plan is approved: go on", openLeadCost, func(*dynorg.Conductor) {
			tk, err := r.ts.SessionNext(bg, "p1", d.session, d.lead(), true, time.Hour)
			if err != nil || tk == nil {
				t.Fatalf("task next of #%d: %+v %v", d.session, tk, err)
			}
			if _, err := r.ts.SessionFinish(bg, "p1", d.session, tk.ID, tasks.Outcome{Result: "go build passes"}, d.lead()); err != nil {
				t.Fatalf("the hand-back: %v", err)
			}
		})
	}

	// The boss is woken again; the run is not judged yet, so it reads that it is not ready and does nothing.
	time.Sleep(1100 * time.Millisecond) // the rows keep times to the second: the idle turn has a second of its own
	tid, text = r.mustWake(t, "finished its turn")
	r.turn(t, r.conv, tid, text, openBossCost, func(*dynorg.Conductor) {
		if rd := r.bossTool(t, "session_boss_finish_ready", map[string]any{}); rd["ready"] != false {
			t.Fatalf("ready before any judgment: %v", rd)
		}
	})
	time.Sleep(1100 * time.Millisecond)

	// The judge's epoch: every criterion reads plausibly met, and the reading is ready. The boss's timer wakes it; it
	// reads the reading and begins the finish.
	r.judge.set(types.CritPlausiblyMet)
	r.clock.Advance(31 * time.Minute)
	if tk, err := r.strat.Tick(bg); err != nil || tk.Decision == nil || tk.Decision.Action != "ready" {
		t.Fatalf("the judged tick: %+v %v", tk, err)
	}
	r.pass = r.pass.Add(coderhost.BossWakeInterval)
	tid, text = r.mustWake(t, "minutes since you were last woken")
	r.turn(t, r.conv, tid, text, openBossCost, func(*dynorg.Conductor) {
		if rd := r.bossTool(t, "session_boss_finish_ready", map[string]any{}); rd["ready"] != true {
			t.Fatalf("the boss's reading after the judgment: %v", rd)
		}
		if res := r.bossTool(t, "session_boss_finish_begin", map[string]any{}); res["accepted"] != true {
			t.Fatalf("finish.begin: %v", res)
		}
	})
	if run, _ := r.w.Store.GetRun(bg, "p1", 1); run.State != store.StateQuiescent || run.Cause != store.FinishCause {
		t.Fatalf("the run after finish.begin: %+v", run)
	}
	if tid, _ := r.wake(t); tid != "" {
		t.Fatalf("the boss of a finishing run was woken: %s", tid)
	}

	// The operator verifies: the command criterion runs, the rubric is approved on the dossier shown, and the run finishes.
	if out := r.mustDo(t, "finish", "--subject", r.subject); !strings.Contains(out, "NOT finished: verifying") {
		t.Fatalf("%s", out)
	}
	list := r.mustDo(t, "rubric")
	i := strings.Index(list, "dossier hash: ")
	if i < 0 {
		t.Fatalf("%s", list)
	}
	r.mustDo(t, "rubric", "c1", "approve", "--dossier", strings.Fields(list[i+len("dossier hash: "):])[0][:12], "--note", "ok")
	if out := r.mustDo(t, "finish"); !strings.HasPrefix(out, "finished (round 1)") {
		t.Fatalf("%s", out)
	}

	rec, err := missionrecord.Build(bg, r.w.DB, "p1", r.boss, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rec)
	t.Logf("record: %s", b)
	near := func(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
	c := rec.CostUSD
	// The boss's four turns and the judge's call are charged to the boss's session, each under its own role.
	// WORKAROUND (direction leads' turns are not charged): a direction's lead charges its turn the way the chat does, but
	// the conductor finds only a mission session in its chat, so no charge reaches a direction's session today. Once it
	// does, add: near(c[missionrecord.RoleLead], 2*openLeadCost).
	if !near(c[missionrecord.RoleBoss], 4*openBossCost) || !near(c[missionrecord.RoleJudge], openJudgeCost) ||
		c[missionrecord.RoleWorker] != 0 || c[missionrecord.RoleVerifier] != 0 {
		t.Fatalf("cost by role %v", c)
	}
	// The run finished, so its goal is reached. Eight turns: the boss's four and two of each direction's lead. One wake
	// changed nothing (the boss's look before the judgment), and the turn that began the finish is not idle: the run's
	// stop is its change. The longest stall is the idle wake's seconds.
	if !rec.GoalReached || rec.Turns != 8 || rec.IdleWakes != 1 || rec.LongestStallSeconds < 1 || rec.Retries != 0 || len(rec.ToolErrors) != 0 {
		t.Fatalf("record %s", b)
	}
}
