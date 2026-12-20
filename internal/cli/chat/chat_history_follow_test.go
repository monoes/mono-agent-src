package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// followRun runs followEvents in the background and hands out its lines.
type followRun struct {
	lines chan string
	err   chan error
}

func startFollow(t *testing.T, store *ai.AIStore, o followOptions) followRun {
	t.Helper()
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Close() })
	run := followRun{lines: make(chan string, 64), err: make(chan error, 1)}
	o.pageSize, o.json = 2, true
	go func() {
		err := followEvents(ctx, w, store, o)
		w.Close()
		run.err <- err
	}()
	go func() {
		defer close(run.lines)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			run.lines <- sc.Text()
		}
	}()
	return run
}

// next is the next event's record, heartbeats skipped.
func (f followRun) next(t *testing.T) chatevents.Record {
	t.Helper()
	for {
		select {
		case line, ok := <-f.lines:
			if !ok {
				t.Fatal("the follower ended")
			}
			if line == "{}" {
				continue
			}
			var rec chatevents.Record
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("line %q: %v", line, err)
			}
			return rec
		case <-time.After(5 * time.Second):
			t.Fatal("no event from the follower")
		}
	}
}

func (f followRun) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-f.err:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the follower did not end")
		return nil
	}
}

func allowFollow(t *testing.T, fn func(context.Context) error) {
	t.Helper()
	old := followAccount
	followAccount = fn
	t.Cleanup(func() { followAccount = old })
}

func followFixture(t *testing.T) (*ai.AIStore, string, string) {
	t.Helper()
	allowFollow(t, func(context.Context) error { return nil })
	dbPath := newChatCLITestDB(t)
	store := openTestChatStore(t, dbPath)
	conv, err := store.CreateConversation("default", "agent", "general", "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return store, conv.ID, dbPath
}

func appendDelta(t *testing.T, store *ai.AIStore, conv, turn, text string) {
	t.Helper()
	if _, err := store.AppendEvent("default", conv, turn, chatevents.EventAssistantDelta, chatevents.AssistantDeltaPayload{PartID: "p", Text: text}); err != nil {
		t.Fatal(err)
	}
}

// A follower started before the turn exists waits for it, writes each event as
// it is committed and ends with turn.finished.
func TestFollowEventsDeliversEachEventAsCommittedAndEndsWithTheTurn(t *testing.T) {
	store, conv, _ := followFixture(t)
	f := startFollow(t, store, followOptions{profileID: "default", conversationID: conv, turnID: "t1", wait: 5 * time.Second})
	time.Sleep(100 * time.Millisecond)
	if _, _, err := store.CreateTurn(conv, "default", "t1", "host-x", "hi"); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"a", "b", "c"} {
		appendDelta(t, store, conv, "t1", text)
		if got := f.next(t); got.Seq != int64(i+1) {
			t.Fatalf("event %d = %+v", i, got)
		}
	}
	if _, _, err := store.FinalizeTurn("default", conv, "t1", chatevents.StatusCompleted, "", nil, true); err != nil {
		t.Fatal(err)
	}
	if got := f.next(t); got.Type != chatevents.EventTurnFinished {
		t.Fatalf("last = %+v", got)
	}
	if err := f.wait(t); err != nil {
		t.Fatalf("follow = %v", err)
	}
}

func TestFollowEventsIsProfileAndConversationScoped(t *testing.T) {
	store, conv, _ := followFixture(t)
	store.CreateTurn(conv, "default", "t1", "", "hi")
	appendDelta(t, store, conv, "t1", "secret")
	for name, o := range map[string]followOptions{
		"other profile":      {profileID: "work", conversationID: conv, turnID: "t1", wait: 100 * time.Millisecond},
		"other conversation": {profileID: "default", conversationID: "nope", turnID: "t1"},
		"no such turn":       {profileID: "default", conversationID: conv, turnID: "t9"},
	} {
		var out bytes.Buffer
		err := followEvents(context.Background(), &out, store, o)
		if exitCodeFor(err) != 2 || out.Len() != 0 {
			t.Errorf("%s: err %v (exit %d), output %q", name, err, exitCodeFor(err), out.String())
		}
	}
}

// A sign-in that stops passing ends the follower before it reads anything more.
func TestFollowEventsRechecksTheAccountWhileFollowing(t *testing.T) {
	store, conv, _ := followFixture(t)
	locked := make(chan struct{})
	allowFollow(t, func(context.Context) error {
		select {
		case <-locked:
			return &account.LoginRequiredError{Status: account.Status{State: account.StateLocked}}
		default:
			return nil
		}
	})
	store.CreateTurn(conv, "default", "t1", "", "hi")
	appendDelta(t, store, conv, "t1", "a")
	f := startFollow(t, store, followOptions{profileID: "default", conversationID: conv, turnID: "t1"})
	f.next(t)
	close(locked)
	err := f.wait(t)
	if exitCodeFor(err) != 4 {
		t.Fatalf("err = %v (exit %d), want 4", err, exitCodeFor(err))
	}
	appendDelta(t, store, conv, "t1", "after the lock")
	for line := range f.lines {
		if strings.Contains(line, "after the lock") {
			t.Fatalf("delivered while locked: %s", line)
		}
	}
}

func TestFollowEventsHeartbeatsAndEndsWhenItsReaderIsGone(t *testing.T) {
	old := followHeartbeat
	followHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { followHeartbeat = old })
	store, conv, _ := followFixture(t)
	store.CreateTurn(conv, "default", "t1", "", "hi")
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- followEvents(context.Background(), w, store, followOptions{profileID: "default", conversationID: conv, turnID: "t1", pageSize: 10, json: true})
	}()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil || line != "{}\n" {
		t.Fatalf("heartbeat = %q, %v", line, err)
	}
	r.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ended without the write error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still following with no reader")
	}
}

func TestChatHistoryEventsFollowCommand(t *testing.T) {
	store, conv, dbPath := followFixture(t)
	store.CreateTurn(conv, "default", "t1", "", "hi")
	appendDelta(t, store, conv, "t1", "a")
	store.FinalizeTurn("default", conv, "t1", chatevents.StatusCompleted, "", nil, true)

	var out bytes.Buffer
	cmd := newChatCmd(testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true}))
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"history", "events", "--follow", "--after-seq=1", "--", conv, "t1"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 1 || !strings.Contains(lines[0], `"turn.finished"`) {
		t.Fatalf("output = %q", out.String())
	}
	if _, code := runChatHistory(t, dbPath, "default", "events", conv, "t1", "--wait=1s"); code != 3 {
		t.Errorf("--wait without --follow exit %d, want 3", code)
	}
}
