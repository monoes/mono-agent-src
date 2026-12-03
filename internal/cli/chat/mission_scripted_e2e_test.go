package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/missionrecord"
	"github.com/monoes/mono-agent/internal/monomind"
)

// A mission from a goal to its close with no model: the chat command runs every turn as it runs for a person, with
// the Mission toggle, the lead's tool lists, the task bindings of workers and verifiers and the operator's own
// commands all real. The scripted runtime (mission_scripted_runtime_test.go) is the only stand-in: it plays the lead,
// the workers and the verifiers from a fixed script. The record of the run is read back from the app's rows.

// scriptedMissionPlan is the lead's plan: two worker tasks, the second of which fails its first verification, and the
// integration check the lead does itself.
func scriptedMissionPlan() map[string]any {
	return map[string]any{"title": "Add the json flag", "goal": "Add a --json flag with tests", "tasks": []map[string]any{
		{"ref": "t1", "title": "Parse the flag", "acceptance": "rubric: the flag parses and its test passes", "files": []string{"cmd/flag.go"}, "size": "s", "executor": "worker"},
		{"ref": "t2", "title": "Print JSON", "depends_on": []string{"t1"}, "acceptance": "rubric: the output contains the version key " + scriptedFailMark,
			"files": []string{"cmd/print.go"}, "size": "m", "executor": "worker"},
		{"ref": "chk", "title": "Integration check", "kind": "check", "depends_on": []string{"t1", "t2"}, "acceptance": "rubric: go build and go test pass on the merged tree",
			"files": []string{"./"}, "size": "xs", "executor": "lead"},
	}}
}

type scriptedMission struct {
	t      *testing.T
	dbPath string
	bin    string
	dir    string
	conv   ai.Conversation
	db     *sql.DB
}

func newScriptedMission(t *testing.T) *scriptedMission {
	t.Helper()
	t.Setenv("TYPESAFE_API_KEY", "") // staffing must not reach Jev from a test
	t.Setenv("MONOES_BASE_URL", "http://127.0.0.1:9")
	m := &scriptedMission{t: t, dbPath: newChatCLITestDB(t)}
	m.bin, m.dir = writeScriptedRuntime(t, m.dbPath, scriptedMissionPlan())
	withCoderCaps(t, append(monomind.CoderCapabilities, monomind.CapAgentExecFullAccessTools, monomind.CapAgentExecAccessRead)...)
	withCoderScan(t, orgScan(true))
	setCoderSettings(t, m.dbPath, coderSettings{Enabled: true})
	conv, err := openTestChatStore(t, m.dbPath).CreateConversationMode("default", "agent", "general", "claude", "", "opus", ai.ModeCoder, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.conv = conv
	if _, code := runChatHistory(t, m.dbPath, "default", "set-org", conv.ID, "dynamic"); code != 0 {
		t.Fatalf("set-org: exit %d", code)
	}
	// the operator turns the conversation's Mission toggle on, with the command a person uses
	cfg := testDeps(&testConfig{DBPath: m.dbPath, ProfileID: "default", JSONOutput: true})
	if out, code := runSessionsCLI(t, cfg, "settings", "set", conv.ID, "--mission", "on"); code != 0 {
		t.Fatalf("the Mission toggle: exit %d %s", code, out)
	}
	if m.db, err = sql.Open("sqlite", m.dbPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.db.Close() })
	return m
}

// turn runs one chat turn of the conversation, as a person's message or a host's wake sends it.
func (m *scriptedMission) turn(id, text string) {
	m.t.Helper()
	handOffMissionToken(m.t, "")
	_, err := runChatCmd(m.t, m.dbPath, m.bin, "--conversation", m.conv.ID, "--turn", id, "--", text)
	if b, rerr := os.ReadFile(filepath.Join(m.dir, "errors.log")); rerr == nil {
		m.t.Fatalf("turn %s: the scripted runtime failed:\n%s", id, b)
	}
	if err != nil {
		m.t.Fatalf("turn %s: %v", id, err)
	}
}

// operator runs a `task` command as the operator at the terminal.
func (m *scriptedMission) operator(args ...string) {
	m.t.Helper()
	if err := scriptedTaskCLI(m.dbPath, args...); err != nil {
		m.t.Fatalf("task %v: %v", args, err)
	}
}

func (m *scriptedMission) session() (id int64, state string) {
	m.t.Helper()
	err := m.db.QueryRow(`SELECT id, state FROM task_sessions WHERE profile_id = 'default' AND conversation_id = ? ORDER BY id DESC LIMIT 1`, m.conv.ID).Scan(&id, &state)
	if err != nil {
		m.t.Fatalf("the conversation's session: %v", err)
	}
	return id, state
}

// reports reads the mission.report events the turns journaled.
func (m *scriptedMission) reports() []chatevents.MissionReportPayload {
	m.t.Helper()
	rows, err := m.db.Query(`SELECT payload FROM ai_chat_events WHERE conversation_id = ? AND type = ? ORDER BY turn_id, seq`, m.conv.ID, string(chatevents.EventMissionReport))
	if err != nil {
		m.t.Fatal(err)
	}
	defer rows.Close()
	var out []chatevents.MissionReportPayload
	for rows.Next() {
		var raw string
		var p chatevents.MissionReportPayload
		if err := rows.Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &p) != nil {
			m.t.Fatalf("a mission.report row: %v %s", err, raw)
		}
		out = append(out, p)
	}
	return out
}

func TestMissionEndToEndFromGoalToCloseWithScriptedRuns(t *testing.T) {
	if runInOwnProcess(t) {
		return
	}
	m := newScriptedMission(t)

	// The person's goal: with the toggle on, the lead plans at once, and the plan waits as a draft.
	m.turn("t1", "Add a --json flag with tests")
	sid, state := m.session()
	if state != "draft" {
		t.Fatalf("after the planning turn the session is %s", state)
	}
	if runs := scriptedRuns(t, m.dir); strings.Join(runs, ",") != "lead" {
		t.Fatalf("a draft started work: %v", runs)
	}

	// The operator approves the plan; the host wakes the lead, which works the mission until the close is proposed.
	m.operator("session", "approve", strconv.FormatInt(sid, 10))
	m.turn("t2", "The plan is approved: go on.")
	if _, state = m.session(); state != "running" {
		t.Fatalf("the lead closed its own mission: %s", state)
	}
	reports := m.reports()
	if len(reports) != 1 || !reports[0].CloseProposed || reports[0].Record == nil {
		t.Fatalf("the close is proposed once, with the run's record: %+v", reports)
	}
	if r := reports[0].Record; !r.GoalReached || r.Retries != 1 || r.Turns != 2 || r.CostUSD[missionrecord.RoleWorker] <= 0 {
		t.Fatalf("the record in the report: %+v", r)
	}

	// A later wake finds nothing to do: the lead asks, is told to wait for the operator, and changes nothing.
	time.Sleep(1100 * time.Millisecond) // the rows keep times to the second
	m.turn("t3", "Anything left?")
	time.Sleep(1100 * time.Millisecond)
	if len(m.reports()) != 1 {
		t.Fatal("a second wake wrote a second report")
	}
	m.operator("session", "close", strconv.FormatInt(sid, 10))
	if _, state = m.session(); state != "done" {
		t.Fatalf("the operator's close left the session %s", state)
	}

	// Every run went through the scripted runtime: three lead turns, three worker runs (the failed task twice) and
	// four verifications (a fail, then a pass, of the second task).
	runs := scriptedRuns(t, m.dir)
	count := map[string]int{}
	for _, r := range runs {
		count[strings.SplitN(r, "_", 2)[0]]++
	}
	if count["lead"] != 3 || count["worker"] != 3 || count["verifier"] != 4 || len(runs) != 10 {
		t.Fatalf("runs %v", runs)
	}

	rec, err := missionrecord.Build(context.Background(), m.db, "default", sid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rec)
	t.Logf("record: %s", b)
	if !rec.GoalReached || rec.Turns != 3 || rec.Retries != 1 || rec.IdleWakes != 1 {
		t.Fatalf("record %s", b)
	}
	if len(rec.ToolErrors) != 1 || rec.ToolErrors["mission_verify"] != 1 {
		t.Fatalf("tool errors %v", rec.ToolErrors)
	}
	near := func(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
	c := rec.CostUSD
	if !near(c[missionrecord.RoleWorker], 3*scriptedWorkerCost) || !near(c[missionrecord.RoleVerifier], 4*scriptedVerifyCost) ||
		!near(c[missionrecord.RoleLead], 2*scriptedLeadCost) || c[missionrecord.RoleBoss] != 0 || c[missionrecord.RoleJudge] != 0 {
		t.Fatalf("cost by role %v", c)
	}
	if rec.LongestStallSeconds < 1 {
		t.Fatalf("the idle wake's second is a stall: %d", rec.LongestStallSeconds)
	}
}
