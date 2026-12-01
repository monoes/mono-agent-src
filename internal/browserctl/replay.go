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

// BlockedAgainError is a replayed submit that sent nothing: the page's own
// handler cancelled it and tried to submit again, which the guard stopped.
type BlockedAgainError struct{}

func (*BlockedAgainError) Error() string {
	return "the approved submit was not made: the page's own handler stopped it and tried to submit again, which waits for its own approval"
}

// Unwrap makes it ErrNotSent: nothing was sent.
func (*BlockedAgainError) Unwrap() error { return ErrNotSent }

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

// blockedAgain reports a cancelled submit followed by a new attempt the guard
// stopped: nothing was sent.
func (w *replayWatch) blockedAgain() bool {
	if !w.cancelled() {
		return false
	}
	st, err := w.p.SubmitGuard(extension.SubmitGuardStatus)
	return err == nil && newestRecord(st) > w.seen
}

// scripted judges a submit the trigger made itself: form.submit() (how
// HowSubmit) runs no handler, so only the page's policy can refuse it; the
// submit event of requestSubmit() may be cancelled by the page.
func (w *replayWatch) scripted(how string) error {
	var readErr error
	for waited := time.Duration(0); ; waited += reactionPoll {
		time.Sleep(reactionPoll)
		readErr = w.read()
		sent := how == HowSubmit || (w.done.Prevented != nil && !*w.done.Prevented)
		if readErr != nil || w.done.Violated || sent || waited >= reactionWait {
			break
		}
	}
	if readErr != nil {
		if how == HowSubmit || w.movedOn(readErr) {
			return nil
		}
		return fmt.Errorf("submitted the form, but could not read how the page took it (%v); check the page before trying again", readErr)
	}
	w.end()
	switch {
	case w.done.Violated:
		return fmt.Errorf("%w: the page's security policy refuses the form's address", ErrNotSent)
	case how == HowSubmit, w.done.Prevented != nil && !*w.done.Prevented:
		return nil
	case w.blockedAgain():
		return &BlockedAgainError{}
	case !w.done.Changed:
		return &NoReactionError{}
	}
	return nil
}
