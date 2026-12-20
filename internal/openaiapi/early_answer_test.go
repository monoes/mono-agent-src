package openaiapi

// A turn that ended well is answered on its done event, while its process is
// still there; everything the turn holds stays held until the process is gone.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
)

// lingering is a runner whose process stays after its events until exit is
// closed or the turn is cancelled.
type lingering struct {
	events []monomind.Event
	exit   chan struct{}
	after  func(res *monomind.TurnResult) // what Exec adds once the process has gone

	turns     atomic.Int32
	cancelled atomic.Int32
	cwd       atomic.Value
}

func newLingering(events ...monomind.Event) *lingering {
	return &lingering{events: events, exit: make(chan struct{})}
}

func (l *lingering) exec(ctx context.Context, o monomind.ExecOptions, onEvent func(monomind.Event)) (*monomind.TurnResult, error) {
	l.turns.Add(1)
	l.cwd.Store(o.Cwd)
	_ = os.WriteFile(filepath.Join(o.Cwd, "left"), []byte("x"), 0o600)
	res, _ := scriptedExec(l.events...)(ctx, o, onEvent)
	select {
	case <-l.exit:
	case <-ctx.Done():
		l.cancelled.Add(1)
	}
	if l.after != nil {
		l.after(res)
	}
	return res, nil
}

func (l *lingering) left() string { return filepath.Join(l.cwd.Load().(string), "left") }

func goodTurn(text string) []monomind.Event {
	return []monomind.Event{evStart(false, "monomind"), evText(text), evResult(text, monomind.StopEndTurn), evDone(0)}
}

func oneSlot(_ *Deps, c *Config) { c.MaxConcurrent = 1 }

const hiBody = `{"model":"claude","messages":[{"role":"user","content":"hi"}]}`

// within runs a request and fails the test when it has not answered in time.
func within(t *testing.T, d time.Duration, f func() *httpRecorder) *httpRecorder {
	t.Helper()
	ch := make(chan *httpRecorder, 1)
	go func() { ch <- f() }()
	select {
	case rec := <-ch:
		return rec
	case <-time.After(d):
		t.Fatal("the request was not answered")
		return nil
	}
}

func TestAGoodTurnIsAnsweredBeforeItsProcessExitsAndKeepsWhatItHolds(t *testing.T) {
	for name, body := range map[string]string{
		"plain":  hiBody,
		"stream": `{"model":"claude","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			l := newLingering(goodTurn("hello")...)
			h := newHarness(t, l.exec, oneSlot)
			secret := h.key(t, "default", "app", false)

			rec := within(t, 5*time.Second, func() *httpRecorder { return post(h, anyPolicy, secret, body) })
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if name == "stream" && !strings.HasSuffix(rec.Body.String(), "data: [DONE]\n\n") {
				t.Fatalf("the stream did not end: %s", rec.Body)
			}
			if _, err := os.Stat(l.left()); err != nil {
				t.Errorf("the folder of a live process was emptied: %v", err)
			}
			if _, _, ok := h.g.limiter.tryAcquire(); ok {
				t.Fatal("the slot of a live process is free")
			}
			if h.g.Drain(50 * time.Millisecond) {
				t.Error("a live process must still count as a turn in flight")
			}
			if l.cancelled.Load() != 0 {
				t.Error("the end of the request cancelled an answered turn")
			}

			// The next request waits for the slot instead of being told the server is busy.
			next := make(chan *httpRecorder, 1)
			go func() { next <- post(h, anyPolicy, secret, body) }()
			select {
			case rec := <-next:
				t.Fatalf("the next request did not wait: %d %s", rec.Code, rec.Body)
			case <-time.After(100 * time.Millisecond):
			}
			if l.turns.Load() != 1 {
				t.Fatal("a second turn started in a slot that is still in use")
			}
			close(l.exit)
			if rec := <-next; rec.Code != http.StatusOK {
				t.Fatalf("the next request: %d %s", rec.Code, rec.Body)
			}
			if !h.g.Drain(5 * time.Second) {
				t.Fatal("the turns did not end")
			}
			if _, err := os.Stat(l.left()); !os.IsNotExist(err) {
				t.Errorf("the folder was not emptied after the process was gone: %v", err)
			}
			if _, _, ok := h.g.limiter.tryAcquire(); !ok {
				t.Error("the slot was not freed")
			}
		})
	}
}

func TestShutdownEndsAnAnsweredTurnAndWaitsForIt(t *testing.T) {
	l := newLingering(goodTurn("hello")...)
	h := newHarness(t, l.exec)
	within(t, 5*time.Second, func() *httpRecorder { return post(h, anyPolicy, h.key(t, "default", "app", false), hiBody) })
	if !h.g.Shutdown(5 * time.Second) {
		t.Fatal("Shutdown did not see the turn end")
	}
	if l.cancelled.Load() != 1 {
		t.Error("Shutdown did not end the answered turn")
	}
}

func TestWhatFailsAfterTheAnswerIsLogged(t *testing.T) {
	l := newLingering(goodTurn("hello")...)
	l.after = func(res *monomind.TurnResult) {
		res.Err = &monomind.ProtocolError{Code: monomind.ErrRunnerError, Message: "monomind exited: exit status 3"}
	}
	close(l.exit)
	h := newHarness(t, l.exec)
	rec := post(h, anyPolicy, h.key(t, "default", "app", false), hiBody)
	if !h.g.Drain(5 * time.Second) {
		t.Fatal("the turn did not end")
	}
	logs := strings.Join(h.logged(), "\n")
	want := "req=" + rec.Header().Get("X-Request-Id") + " answered, then the turn failed: code=" + monomind.ErrRunnerError
	if rec.Code != http.StatusOK || !strings.Contains(logs, want) || !strings.Contains(logs, "exit status 3") {
		t.Fatalf("status %d, want a log line %q in:\n%s", rec.Code, want, logs)
	}
}

func TestAnAnsweredTurnThatDoesNotExitIsStopped(t *testing.T) {
	old := exitGrace
	exitGrace = 50 * time.Millisecond
	t.Cleanup(func() { exitGrace = old })
	l := newLingering(goodTurn("hello")...)
	h := newHarness(t, l.exec)
	within(t, 5*time.Second, func() *httpRecorder { return post(h, anyPolicy, h.key(t, "default", "app", false), hiBody) })
	if !h.g.Drain(5*time.Second) || l.cancelled.Load() != 1 {
		t.Fatal("the process that stayed was not stopped")
	}
	if logs := strings.Join(h.logged(), "\n"); !strings.Contains(logs, "was still running") {
		t.Fatalf("not logged:\n%s", logs)
	}
}

// Only a clean done is answered early: any other turn is answered when its
// process is gone.
func TestOtherTurnsAreAnsweredWhenTheProcessIsGone(t *testing.T) {
	old := legEndGrace
	legEndGrace = time.Millisecond
	t.Cleanup(func() { legEndGrace = old })
	fatal := evError(monomind.ErrRunnerError, "boom")
	call := monomind.Event{V: 1, Type: monomind.EventToolCall, ID: "tc", Name: "surprise"}
	for name, events := range map[string][]monomind.Event{
		"result without done": {evStart(false, "monomind"), evText("x"), evResult("x", monomind.StopEndTurn)},
		"nonzero done":        {evStart(false, "monomind"), evText("x"), evDone(1)},
		"error then done 0":   {evStart(false, "monomind"), fatal, evDone(0)},
		"call with no tools":  {evStart(false, "monomind"), call, evText("x"), evDone(0)},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLingering(events...)
			h := newHarness(t, l.exec)
			secret := h.key(t, "default", "app", false)
			ch := make(chan *httpRecorder, 1)
			go func() { ch <- post(h, anyPolicy, secret, hiBody) }()
			select {
			case rec := <-ch:
				t.Fatalf("answered while the process was there: %d %s", rec.Code, rec.Body)
			case <-time.After(150 * time.Millisecond):
			}
			close(l.exit)
			<-ch
		})
	}
}

func TestALegIsAnsweredEarlyOnlyWhenItDidNotEndAtACall(t *testing.T) {
	body := toolChatBody("codex/gpt-6-astra", weatherTools, weatherQuestion)

	t.Run("an answer", func(t *testing.T) {
		l := newLingering(goodTurn("sunny")...)
		h := toolHarness(t, l.exec)
		rec := within(t, 5*time.Second, func() *httpRecorder { return post(h, anyPolicy, h.key(t, "default", "app", false), body) })
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sunny") {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		close(l.exit)
	})

	// The leg cancels itself at the call, and monomind does not wait for the agent
	// CLI on a cancel: a follow-up must not resume a session that is still written.
	t.Run("a call", func(t *testing.T) {
		release := make(chan struct{})
		h := toolHarness(t, func(ctx context.Context, _ monomind.ExecOptions, onEvent func(monomind.Event)) (*monomind.TurnResult, error) {
			res := &monomind.TurnResult{}
			for _, ev := range []monomind.Event{evStart(false, "monomind"),
				{V: 1, Type: monomind.EventToolCall, ID: "tc", Name: "get_weather", Args: []byte(`{"city":"Paris"}`)}, evDone(0)} {
				onEvent(ev)
				monomind.ApplyEventToResult(res, ev)
			}
			<-release
			return res, nil
		})
		secret := h.key(t, "default", "app", false)
		ch := make(chan *httpRecorder, 1)
		go func() { ch <- post(h, anyPolicy, secret, body) }()
		select {
		case rec := <-ch:
			t.Fatalf("answered while the process was there: %d %s", rec.Code, rec.Body)
		case <-time.After(150 * time.Millisecond):
		}
		close(release)
		if rec := <-ch; rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "tool_calls") {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
	})
}
