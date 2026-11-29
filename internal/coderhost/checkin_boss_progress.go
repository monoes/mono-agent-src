package coderhost

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

// bossNode is one task session below the boss at a look: its state and its counts of tasks done, verified and in review.
type bossNode struct {
	State    string `json:"state"`
	Done     int    `json:"done,omitempty"`
	Verified int    `json:"verified,omitempty"`
	Review   int    `json:"review,omitempty"`
}

// sessionEnded says whether a task session's state is an end.
func sessionEnded(state string) bool {
	return state == string(tasks.SessionDone) || state == string(tasks.SessionFailed) || state == string(tasks.SessionStopped)
}

// bossProgress says whether the boss's tree made progress between two looks. Progress is what the boss cannot make
// cheaply by itself:
//   - a session below it has more tasks done, verified or in review than at the last look (a new session counts from 0);
//   - a session below it that the last look saw open reached done, failed or stopped;
//   - a plan that waited was approved (its session now runs), whoever approved it: the boss's approval is spent against
//     the charter's per-ask limits and moves the work on;
//   - a budget request that waited was granted (the boss's grant is spent the same way) or declined (only the person
//     declines);
//   - an ask that waited was answered by someone other than the boss: the person, or a lead below it.
//
// Not progress, though some of it still wakes the boss (bossEvents): a session's turn ending or its turn status changing,
// a session spawned, a new request, an ask the boss answered itself, a request voided or expired, a change of the strategy
// ledger. So a boss that only pokes or spawns sessions turn after turn is paused after MaxBossIdleWakes wake-ups.
func (s *Store) bossProgress(profileID, bossConv string, before, now *bossFact) (bool, error) {
	for id, n := range now.Nodes {
		o, known := before.Nodes[id]
		if n.Done > o.Done || n.Verified > o.Verified || n.Review > o.Review {
			return true, nil
		}
		if known && !sessionEnded(o.State) && sessionEnded(n.State) {
			return true, nil
		}
	}
	still := map[string]bool{}
	for _, w := range append(append([]string{}, now.Waiting...), now.Person...) {
		still[w] = true
	}
	for _, w := range append(append([]string{}, before.Waiting...), before.Person...) {
		if still[w] {
			continue
		}
		kind, idStr, _ := strings.Cut(w, ":")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			continue
		}
		switch kind {
		case "plan":
			if now.Nodes[id].State == string(tasks.SessionRunning) {
				return true, nil
			}
		case "budget":
			var status string
			err := s.db.QueryRow(`SELECT status FROM coder_budget_requests WHERE profile_id = ? AND id = ?`, profileID, id).Scan(&status)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			if status == "granted" || status == "declined" {
				return true, nil
			}
		case "ask":
			var status, by string
			err := s.db.QueryRow(`SELECT status, answered_by FROM coder_session_asks WHERE profile_id = ? AND id = ?`, profileID, id).Scan(&status, &by)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			if status == askAnswered && by != "boss" && by != "lead:"+bossConv {
				return true, nil
			}
		}
	}
	return false, nil
}

// turnStarted says whether the turn of a queued wake started (it has a row of its own).
func (s *Store) turnStarted(profileID, conversationID, turnID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM ai_chat_turns WHERE profile_id = ? AND conversation_id = ? AND id = ?`, profileID, conversationID, turnID).Scan(&n)
	return n > 0, err
}

// forThePerson says whether a request below the boss (kind plan, budget or ask) is one the live charter keeps for the
// person: over a per-ask limit, by the test the boss tools apply (ops.Enforcer.ForThePerson). With no route (the mode
// off in this process) or a read that fails it is the boss's: it is named to the boss, whose tool then says what it says.
func (s *Store) forThePerson(profileID, kind string, id int64) bool {
	ctx := context.Background()
	r := s.doomsdayFor(ctx, profileID)
	if r == nil || r.Enforcer == nil {
		return false
	}
	op := ops.OpAskAnswer
	switch kind {
	case "budget":
		op = ops.OpSpendGrant
	case "plan":
		op = ops.OpPlanApprove
		// a plan's facts are read as the lead of its parent, the one session that may approve it
		var parent int64
		var conv sql.NullString
		if err := s.db.QueryRow(`SELECT p.id, p.conversation_id FROM task_sessions t JOIN task_sessions p ON p.id = t.parent_session_id AND p.profile_id = t.profile_id
			WHERE t.profile_id = ? AND t.id = ?`, profileID, id).Scan(&parent, &conv); err != nil || conv.String == "" {
			return false
		}
		ctx = context.WithValue(ctx, bossActorKey{}, leadActor(conv.String, parent, conv.String))
	}
	over, err := r.Enforcer.ForThePerson(ctx, profileID, op, id)
	return err == nil && len(over) > 0
}
