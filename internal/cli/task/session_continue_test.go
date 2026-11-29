package task

import (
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
