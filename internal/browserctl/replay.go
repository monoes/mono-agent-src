package browserctl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

// How a replayed submit went (resubmit), as the page and its guard tell it.

// MaybeSentError is a replayed submit that reached the page's code without a
// clear outcome: it may have been sent. It never wraps ErrNotSent, so its
// approval stays used.
type MaybeSentError struct{ Why string }

func (e *MaybeSentError) Error() string {
	return "the submit may have been sent: " + e.Why + "; the approval is used up, so check the page before asking for it again"
}

// triedAgain is why a replay may have sent when the guard stopped a new
// attempt after it.
const triedAgain = "the page tried to submit again, which waits for its own approval"

// ReportBlocked records the submits the guard blocked since the last report
// and returns them as an *AwaitingApproval; nil when there are none.
func (s *Session) ReportBlocked(ctx context.Context, db *sql.DB) error { return s.takeBlocked(ctx, db) }

// newestRecord is the sequence number of the guard's newest record.
func newestRecord(st *extension.SubmitGuardState) (seq int64) {
	if st != nil {
		for _, b := range st.Blocked {
			seq = max(seq, b.Seq)
		}
	}
	return seq
}

// replayWatch reads the watch triggerJS left in the isolated world ctxID.
type replayWatch struct {
	p      *extension.ExtensionPage
	ctxID  int
	before string // the tab's address before the replay
	seen   int64  // the guard's newest record before it
	done   struct {
		Fired       bool  `json:"fired"`
		Blocked     bool  `json:"blocked"`
		Misdirected bool  `json:"misdirected"`
		Changed     bool  `json:"changed"`
		Violated    bool  `json:"violated"`
		Prevented   *bool `json:"prevented"`
		Gone        bool  `json:"gone"`
	}
}

func (w *replayWatch) read() error {
	fin, err := evalIn(w.p, w.ctxID, peekJS)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(fin)
	w.done.Fired, w.done.Blocked, w.done.Misdirected, w.done.Changed, w.done.Gone = false, false, false, false, false
	w.done.Violated, w.done.Prevented = false, nil
	if err := json.Unmarshal(raw, &w.done); err != nil {
		return err
	}
	if w.done.Gone {
		return errors.New("the click watch is gone: its page context was destroyed")
	}
	return nil
}

// end takes the watch down.
func (w *replayWatch) end() { _, _ = evalIn(w.p, w.ctxID, collectJS) }

// movedOn reports that reading failed because the tab went to another page.
func (w *replayWatch) movedOn(readErr error) bool {
	now, err := w.p.GetURL()
	return pageGone(readErr) && err == nil && now != w.before
}

// cancelled reports that the page cancelled the form's submit event.
func (w *replayWatch) cancelled() bool { return w.done.Prevented != nil && *w.done.Prevented }

// newAttempt reports that the guard stopped another submit since the replay.
func (w *replayWatch) newAttempt() bool {
	st, err := w.p.SubmitGuard(extension.SubmitGuardStatus)
	return err == nil && newestRecord(st) > w.seen
}

// poll reads the watch every reactionPoll until done says so, reading fails or
// reactionWait has passed. A cancelled submit is given the whole time: the page
// may yet try another way.
func (w *replayWatch) poll(done func() bool) error {
	for waited := time.Duration(0); ; waited += reactionPoll {
		if err := w.read(); err != nil {
			return err
		}
		if (done() && !w.cancelled()) || waited >= reactionWait {
			return nil
		}
		time.Sleep(reactionPoll)
	}
}

// unread judges a replay whose reading failed: a page that moved on is the
// usual sign of a submit that worked, but only if the tab's address really
// changed.
func (w *replayWatch) unread(readErr error, sent bool) error {
	switch {
	case w.newAttempt():
		return &MaybeSentError{Why: triedAgain}
	case sent || w.movedOn(readErr):
		return nil
	}
	return &MaybeSentError{Why: fmt.Sprintf("how the page took it could not be read (%v)", readErr)}
}

// clicked judges a click that was pressed and released on the submit control.
func (w *replayWatch) clicked() error {
	// Stop waiting at the first sign.
	if err := w.poll(func() bool { return w.done.Blocked || w.done.Misdirected || w.done.Changed }); err != nil {
		return w.unread(err, false)
	}
	w.end()
	// Fired first: a stray click elsewhere that was cancelled does not
	// undo a click that reached the control.
	switch {
	case w.done.Blocked:
		return &MaybeSentError{Why: "what the form would send changed as it was clicked, and the click was stopped there"}
	case !w.done.Fired && w.done.Misdirected:
		return &MaybeSentError{Why: "the click landed on another element and was stopped there"}
	case !w.done.Fired:
		return &MaybeSentError{Why: "the click was not seen to reach the submit control"}
	case w.newAttempt():
		return &MaybeSentError{Why: triedAgain}
	case !w.done.Changed:
		return &NoReactionError{}
	}
	return nil
}

// scripted judges a submit the trigger made itself: form.submit() (how
// HowSubmit) runs no submit handler, so only the page's policy can refuse it;
// the submit event of requestSubmit() may be cancelled by the page.
func (w *replayWatch) scripted(how string) error {
	sent := func() bool { return how == HowSubmit || (w.done.Prevented != nil && !*w.done.Prevented) }
	time.Sleep(reactionPoll) // the page and its guard answer after the evaluation
	if err := w.poll(func() bool { return w.done.Violated || sent() }); err != nil {
		return w.unread(err, how == HowSubmit)
	}
	w.end()
	switch {
	case w.done.Violated:
		return &MaybeSentError{Why: "the page's security policy refused the form's address"}
	case w.newAttempt():
		return &MaybeSentError{Why: triedAgain}
	case sent():
		return nil
	case !w.done.Changed:
		return &NoReactionError{}
	}
	return nil
}
