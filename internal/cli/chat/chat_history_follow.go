package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// `chat history events --follow` keeps one process reading a turn's journal, so
// a reader does not pay a process start for every look (the desktop app follows
// the coder host's turns with it).

// How often a followed journal is read, slower once nothing has arrived for a
// while, and how long the follower stays silent before it writes a heartbeat.
// Variables so tests can shorten them.
var (
	followPoll      = 50 * time.Millisecond
	followIdlePoll  = 100 * time.Millisecond
	followIdleAfter = 30 * time.Second
	followHeartbeat = 2 * time.Second
)

// followAccount is the account check made before every read; a test swaps it.
var followAccount = account.Require

type followOptions struct {
	profileID, conversationID, turnID, agent string

	afterSeq int64
	pageSize int
	wait     time.Duration // how long to wait for a turn that does not exist yet
	json     bool
}

// followEvents writes each event of the turn after afterSeq as one line, in
// order, as it is committed, and returns once the turn has ended. Every read is
// scoped to the profile and made only while the account gate passes.
//
// With json a `{}` line is written when nothing else was for followHeartbeat:
// it tells the reader the follower is alive, and a follower whose reader is
// gone ends on the failed write instead of outliving it.
func followEvents(ctx context.Context, w io.Writer, store *ai.AIStore, o followOptions) error {
	start := time.Now()
	lastEvent, lastWrite := start, start
	seq, found := o.afterSeq, false
	for {
		if err := followAccount(ctx); err != nil {
			return err
		}
		// The turn is read before its events: a turn seen as ended has all of
		// its events committed by then.
		t, err := store.GetTurn(o.turnID, o.profileID)
		if err == nil && t.ConversationID != o.conversationID {
			err = ai.ErrTurnNotFound
		}
		switch {
		case err == nil:
			found = true
			evs, err := store.GetEvents(o.conversationID, o.turnID, o.profileID, seq, o.pageSize)
			if err != nil {
				return err
			}
			for _, ev := range evs {
				rec := ev.Record()
				seq = rec.Seq
				if o.agent == "" || eventAgentID(rec) == o.agent {
					if err := writeFollowed(w, rec, o.json); err != nil {
						return err
					}
					lastWrite = time.Now()
				}
				if rec.Type == chatevents.EventTurnFinished {
					return nil
				}
			}
			if len(evs) > 0 {
				lastEvent = time.Now()
			}
			if len(evs) == o.pageSize {
				continue
			}
			if len(evs) == 0 && t.Status != "active" {
				return nil
			}
		case found || !errors.Is(err, ai.ErrTurnNotFound) || time.Since(start) >= o.wait:
			return chatStoreErr(err)
		}
		if o.json && time.Since(lastWrite) >= followHeartbeat {
			if _, err := io.WriteString(w, "{}\n"); err != nil {
				return err
			}
			lastWrite = time.Now()
		}
		pause := followPoll
		if time.Since(lastEvent) >= followIdleAfter {
			pause = followIdlePoll
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

func writeFollowed(w io.Writer, rec chatevents.Record, asJSON bool) error {
	if !asJSON {
		_, err := fmt.Fprintf(w, "%4d  %s  %-15s %s\n", rec.Seq, rec.At, rec.Type, rec.Payload)
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
