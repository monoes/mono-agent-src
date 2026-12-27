//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

func followReply(t *testing.T, evs ...chatevents.Event) fakeChatReply {
	t.Helper()
	out := "{}\n"
	for _, e := range evs {
		b, _ := json.Marshal(e.Record())
		out += string(b) + "\n"
	}
	return fakeChatReply{match: "chat history events --follow", stdout: out}
}

func seqs(evs []chatevents.Event) []int64 {
	var out []int64
	for _, e := range evs {
		out = append(out, e.Seq)
	}
	return out
}

func followCalls(t *testing.T, argsLog, sub string) []string {
	t.Helper()
	var out []string
	for _, l := range readArgsLog(t, argsLog) {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return out
}

func startHostChat(t *testing.T, replies ...fakeChatReply) (*App, *collectingEmitter, string) {
	t.Helper()
	bin, argsLog := chatFakeCLI(t, append([]fakeChatReply{
		coderShowReply(t, "c1", ai.AccessCoding),
		{match: "coder sessions send", stdout: `{"commandId":9}`},
	}, replies...)...)
	a, em := newCLIChatApp(t, bin)
	if r := decodeStart(t, a.StartChatTurn("c1", "t1", "hi", false, false, nil)); !r.OK {
		t.Fatalf("start = %+v", r)
	}
	return a, em, argsLog
}

// One follower delivers the whole turn: no polling, in the turn's own profile.
func TestAHostTurnIsDeliveredByOneFollower(t *testing.T) {
	delta := hostEvent(t, "c1", "t1", 1, chatevents.EventAssistantDelta, chatevents.AssistantDeltaPayload{PartID: "p", Text: "x"})
	fin := hostEvent(t, "c1", "t1", 2, chatevents.EventTurnFinished, chatevents.TurnFinishedPayload{Status: chatevents.StatusCompleted, HistorySaved: true})
	_, em, argsLog := startHostChat(t, followReply(t, delta, fin))
	waitFinished(t, em)
	calls := followCalls(t, argsLog, "chat history events")
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "--profile default --json chat history events --follow --wait=1s --after-seq=0 -- c1 t1") {
		t.Fatalf("calls = %q", calls)
	}
}

// A follower that dies is covered by a read from the last delivered event.
func TestAFollowerThatDiesFallsBackToPolling(t *testing.T) {
	hostTestTiming(t)
	delta := hostEvent(t, "c1", "t1", 1, chatevents.EventAssistantDelta, chatevents.AssistantDeltaPayload{PartID: "p", Text: "x"})
	fin := hostEvent(t, "c1", "t1", 2, chatevents.EventTurnFinished, chatevents.TurnFinishedPayload{Status: chatevents.StatusCompleted, HistorySaved: true})
	follow := followReply(t, delta)
	follow.code = 1
	_, em, argsLog := startHostChat(t, follow, eventsReply(t, "c1", "t1", fin))
	waitFinished(t, em)
	em.mu.Lock()
	got := seqs(em.events)
	em.mu.Unlock()
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("emitted seqs = %v", got)
	}
	if polls := followCalls(t, argsLog, "history events c1 t1 --after-seq 1"); len(polls) != 1 {
		t.Fatalf("poll after the follower = %q", readArgsLog(t, argsLog))
	}
}

// A CLI without --follow is asked once, then only polled.
func TestACLIWithoutFollowIsPolled(t *testing.T) {
	hostTestTiming(t)
	a, _, argsLog := startHostChat(t,
		fakeChatReply{match: "chat history events --follow", stderr: "Error: unknown flag: --follow", code: 1},
		eventsReply(t, "c1", "t1"),
	)
	time.Sleep(200 * time.Millisecond)
	a.chatSup.stopAll()
	if n := len(followCalls(t, argsLog, "--follow")); n != 1 {
		t.Fatalf("%d follow attempts", n)
	}
	if n := len(followCalls(t, argsLog, "history events c1 t1")); n < 3 {
		t.Fatalf("%d polls", n)
	}
}

// A follower that waited for a turn that never came: the send's failure ends it.
func TestAFailedSendIsFoundWhenTheFollowerGivesUp(t *testing.T) {
	old := hostFollowWait
	hostFollowWait = 0
	t.Cleanup(func() { hostFollowWait = old })
	_, em, argsLog := startHostChat(t,
		fakeChatReply{match: "chat history events --follow", stderr: "turn not found", code: 2},
		fakeChatReply{match: "coder sessions command 9", stdout: `{"id":9,"status":"failed","error":"the host is stale"}`},
		fakeChatReply{match: "chat history refused", stdout: `{"recorded":true}`},
	)
	ev := waitFinished(t, em)
	var p chatevents.TurnFinishedPayload
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Status != chatevents.StatusFailed || p.Reason != "the host is stale" {
		t.Fatalf("finish = %+v", p)
	}
	if n := len(followCalls(t, argsLog, "chat history events")); n != 1 {
		t.Fatalf("%d journal reads", n)
	}
}

// A silent follower is killed and the journal read instead; closing the app
// ends a follower without stopping the turn.
func TestASilentFollowerIsReplacedAndShutdownEndsAFollower(t *testing.T) {
	hostTestTiming(t)
	stall := hostFollowStall
	hostFollowStall = 100 * time.Millisecond
	t.Cleanup(func() { hostFollowStall = stall })
	fin := hostEvent(t, "c1", "t1", 1, chatevents.EventTurnFinished, chatevents.TurnFinishedPayload{Status: chatevents.StatusCompleted, HistorySaved: true})
	_, em, _ := startHostChat(t,
		fakeChatReply{match: "chat history events --follow", hang: true},
		eventsReply(t, "c1", "t1", fin),
	)
	waitFinished(t, em)

	hostFollowStall = time.Minute
	a, _, argsLog := startHostChat(t, fakeChatReply{match: "chat history events --follow", hang: true})
	for i := 0; i < 200 && len(followCalls(t, argsLog, "--follow")) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	// Let the script reach its sleep: a signal during its fork would miss the
	// child, which then holds the pipe (the real follower starts none).
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	a.chatSup.stopAll()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("shutdown took %s", d)
	}
	if n := len(followCalls(t, argsLog, "coder sessions stop")); n != 0 {
		t.Fatal("shutdown stopped the host's turn")
	}
}

// A process that never starts is not left tracked as unreaped.
func TestAProcessThatDoesNotStartIsNotTracked(t *testing.T) {
	before := trackedChatGroups()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := defaultChatProcessLauncher(ctx, "/bin/sh", []string{"-c", "true"}, nil); err == nil {
		t.Fatal("started on a cancelled context")
	}
	if n := trackedChatGroups(); n != before {
		t.Fatalf("tracked %d, want %d", n, before)
	}
}

// A send that stays queued is not followed by a new process every second: each
// follower waits longer for the turn, and the failure is still looked for.
func TestAQueuedSendWaitsLongerForItsTurn(t *testing.T) {
	old, oldMax := hostFollowWait, hostFollowMaxWait
	hostFollowWait, hostFollowMaxWait = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { hostFollowWait, hostFollowMaxWait = old, oldMax })
	a, _, argsLog := startHostChat(t,
		fakeChatReply{match: "chat history events --follow", stderr: "turn not found", code: 2, sleep: "0.3"},
		fakeChatReply{match: "coder sessions command 9", stdout: `{"id":9,"status":"pending"}`},
	)
	deadline := time.Now().Add(10 * time.Second)
	for len(followCalls(t, argsLog, "--follow")) < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("calls = %q", readArgsLog(t, argsLog))
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.chatSup.stopAll()
	for i, want := range []string{"50ms", "100ms", "200ms", "200ms", "200ms"} {
		call := followCalls(t, argsLog, "--follow")[i]
		if !strings.HasPrefix(call, "--profile default ") || !strings.Contains(call, "--wait="+want+" ") {
			t.Errorf("follower %d = %q, want --wait=%s", i, call, want)
		}
	}
	if n := len(followCalls(t, argsLog, "--profile default --json coder sessions command 9")); n < 4 {
		t.Errorf("%d checks of the send", n)
	}
}
