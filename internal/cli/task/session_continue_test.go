package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/storage"
)

func pendingSends(t *testing.T, dbPath, conv string) []coderhost.Command {
	t.Helper()
	d, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cmds, err := coderhost.NewStore(d.DB).Pending()
	if err != nil {
		t.Fatal(err)
	}
	var out []coderhost.Command
	for _, c := range cmds {
		if c.ConversationID == conv && c.Kind == coderhost.KindSend {
			out = append(out, c)
		}
	}
	return out
}

func ensureHostSession(t *testing.T, dbPath, conv string) {
	t.Helper()
	d, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := coderhost.NewStore(d.DB).EnsureSession("default", conv); err != nil {
		t.Fatal(err)
	}
}

// The operator's approve and resume from the CLI queue the lead's next turn, as the app does, with the app's turn id.
func TestApproveAndResumeQueueTheLeadsTurn(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	ensureHostSession(t, db, "conv-lead")
	s := sessionNew(t, db, "--conversation", "conv-lead", "--budget-usd", "10", "--kind", "mission")
	sessionAdd(t, db, s, "a")

	var doc map[string]any
	mustTaskJSON(t, db, "default", &doc, "", "session", "approve", id(s))
	cont, _ := doc["continuation"].(map[string]any)
	sends := pendingSends(t, db, "conv-lead")
	if cont == nil || cont["status"] != "queued" || len(sends) != 1 || sends[0].TurnID != cont["turnId"] {
		t.Fatalf("approve: continuation=%v sends=%+v", doc["continuation"], sends)
	}
	turn, msg := coderhost.MissionContinuation(s, int64(doc["session"].(map[string]any)["rev"].(float64)))
	if sends[0].TurnID != turn || sends[0].Message != msg {
		t.Fatalf("approve queued %q %q, want the app's %q %q", sends[0].TurnID, sends[0].Message, turn, msg)
	}

	doc = map[string]any{}
	mustTaskJSON(t, db, "default", &doc, "", "session", "pause", id(s))
	if _, ok := doc["continuation"]; ok {
		t.Fatal("a pause queued a turn")
	}
	doc = map[string]any{}
	mustTaskJSON(t, db, "default", &doc, "", "session", "resume", id(s))
	if cont, _ := doc["continuation"].(map[string]any); cont == nil || cont["status"] != "queued" {
		t.Fatalf("resume: %v", doc)
	}
	if n := len(pendingSends(t, db, "conv-lead")); n != 2 {
		t.Fatalf("resume queued no turn: %d sends", n)
	}
}

// A lead that is not a coder host session gets no host turn: the app continues it as before.
func TestApproveOfALeadThatIsNoHostSessionQueuesNothing(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	s := sessionNew(t, db, "--conversation", "conv-chat", "--budget-usd", "10", "--kind", "mission")
	sessionAdd(t, db, s, "a")
	var doc map[string]any
	mustTaskJSON(t, db, "default", &doc, "", "session", "approve", id(s))
	if _, ok := doc["continuation"]; ok {
		t.Fatalf("approve: %v", doc)
	}
	if n := len(pendingSends(t, db, "conv-chat")); n != 0 {
		t.Fatalf("%d sends queued", n)
	}
}

// runTaskWith is runTask with deps changed by change.
func runTaskWith(t *testing.T, dbPath string, change func(*Deps), args ...string) (string, error) {
	t.Helper()
	d := testDeps(t, dbPath, "default", true)
	change(&d)
	cmd := NewCommand(d)
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(args)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	return out.String(), err
}

// The lead's next turn is queued through the host start of `coder sessions send`: the queue runs inside it, so a stale
// host is dealt with first and a host is started once the turn is queued.
func TestApproveQueuesTheLeadsTurnThroughTheHostStart(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	ensureHostSession(t, db, "conv-lead")
	s := sessionNew(t, db, "--conversation", "conv-lead", "--budget-usd", "10", "--kind", "mission")
	sessionAdd(t, db, s, "a")
	calls, queued := 0, false
	out, err := runTaskWith(t, db, func(d *Deps) {
		d.SendStartingHost = func(queue func() (bool, error)) (bool, error) {
			calls++
			ok, err := queue()
			queued = ok
			return ok, err
		}
	}, "session", "approve", id(s))
	if err != nil || calls != 1 || !queued || len(pendingSends(t, db, "conv-lead")) != 1 {
		t.Fatalf("approve: err=%v calls=%d queued=%v\n%s", err, calls, queued, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if cont, _ := doc["continuation"].(map[string]any); cont == nil || cont["status"] != "queued" || cont["hostError"] != nil {
		t.Fatalf("continuation: %v", doc["continuation"])
	}
}

// A host that could not be started still leaves the queued turn reported, so the app does not start a second one.
func TestApproveReportsAHostThatDidNotStart(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	ensureHostSession(t, db, "conv-lead")
	s := sessionNew(t, db, "--conversation", "conv-lead", "--budget-usd", "10", "--kind", "mission")
	sessionAdd(t, db, s, "a")
	out, err := runTaskWith(t, db, func(d *Deps) {
		d.SendStartingHost = func(queue func() (bool, error)) (bool, error) {
			if _, err := queue(); err != nil {
				return false, err
			}
			return false, errors.New("the coder host did not start")
		}
	}, "session", "approve", id(s))
	var doc map[string]any
	if err != nil || json.Unmarshal([]byte(out), &doc) != nil {
		t.Fatalf("%v %s", err, out)
	}
	if cont, _ := doc["continuation"].(map[string]any); cont == nil || cont["status"] != "queued" || cont["hostError"] == nil {
		t.Fatalf("continuation: %v", doc["continuation"])
	}
}

// A lead the mission's pursuit wakes gets no turn from the CLI, and the CLI says so: the app must not start one either.
func TestResumeOfALeadThePursuitWakesSaysSo(t *testing.T) {
	t.Parallel()
	db := newTaskTestDB(t)
	ensureHostSession(t, db, "conv-lead")
	s := sessionNew(t, db, "--conversation", "conv-lead", "--budget-usd", "10", "--kind", "mission")
	sessionAdd(t, db, s, "a")
	d, err := storage.NewDatabase(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO mission_goals (session_id, state, criteria_hash, proposed_by, created_at, updated_at) VALUES (?, 'proposed', 'h', 'lead', 'x', 'x')`,
		`INSERT INTO mission_goal_criteria (session_id, pos, kind, spec, expected, hash) VALUES (?, 1, 'rubric', 'ok', '', 'h')`,
		`UPDATE mission_goals SET state = 'confirmed', confirmed_by = 'you', confirmed_at = 'x' WHERE session_id = ?`,
		`INSERT INTO mission_pursuit (session_id, enabled, locked_by, created_at, updated_at) VALUES (?, 1, 'you', 'x', 'x')`,
	} {
		if _, err := d.DB.Exec(q, s); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	var doc map[string]any
	mustTaskJSON(t, db, "default", &doc, "", "session", "approve", id(s))
	if cont, _ := doc["continuation"].(map[string]any); cont == nil || cont["status"] != "pursuit" {
		t.Fatalf("continuation: %v", doc["continuation"])
	}
	if n := len(pendingSends(t, db, "conv-lead")); n != 0 {
		t.Fatalf("%d sends queued for a lead the pursuit wakes", n)
	}
}
