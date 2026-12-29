package coderhost

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/tasks"
)

// BossStopChildResult is what BossStopChild stopped and cleaned up.
type BossStopChildResult struct {
	Session           int64   `json:"session"`
	State             string  `json:"state"`
	Conversation      string  `json:"conversation,omitempty"`
	StoppedSessions   []int64 `json:"stoppedSessions"`
	ClosedPersonItems int     `json:"closedPersonItems"`
}

// BossStopChild stops a descendant child task session (and any open task sessions below it),
// stops their linked coder sessions, and cancels/closes open person items belonging to those
// stopped child sessions so they cannot block finish.begin.
//
// The caller must be the verified lead of a running open-ended run (LeadScope, never OperatorScope).
// The boss cannot stop its own session or any session outside its descendant tree.
func (s *Store) BossStopChild(ctx context.Context, sc CallerScope, profileID string, session int64, reason string) (BossStopChildResult, error) {
	if session <= 0 {
		return BossStopChildResult{}, fmt.Errorf("%w: session is required", ErrInvalid)
	}
	if s.doomsdayFor(ctx, profileID) == nil {
		return BossStopChildResult{}, ErrDoomsdayOff
	}
	sid, err := s.LeadMission(sc, profileID)
	if err != nil {
		return BossStopChildResult{}, err
	}
	if session == sid {
		return BossStopChildResult{}, fmt.Errorf("%w: you cannot stop your own session", ErrNotYours)
	}
	anc, err := s.ancestorsOf(profileID, session)
	if err != nil {
		return BossStopChildResult{}, err
	}
	if !containsNode(anc, sid) {
		return BossStopChildResult{}, fmt.Errorf("%w: that session is not below you", ErrNotYours)
	}

	type subNode struct {
		id       int64
		state    string
		archived string
		conv     string
	}
	rows, err := s.db.QueryContext(ctx, `WITH RECURSIVE sub(id, state, archived_at, conversation_id, lvl) AS (
			SELECT id, state, archived_at, COALESCE(conversation_id, ''), 0
			FROM task_sessions WHERE profile_id = ? AND id = ?
			UNION ALL
			SELECT c.id, c.state, c.archived_at, COALESCE(c.conversation_id, ''), sub.lvl + 1
			FROM task_sessions c JOIN sub ON c.parent_session_id = sub.id
			WHERE c.profile_id = ? AND sub.lvl < ?
		)
		SELECT id, state, archived_at, conversation_id FROM sub ORDER BY lvl DESC, id DESC`,
		profileID, session, profileID, maxTreeWalk)
	if err != nil {
		return BossStopChildResult{}, err
	}
	var nodes []subNode
	for rows.Next() {
		var n subNode
		if err := rows.Scan(&n.id, &n.state, &n.archived, &n.conv); err != nil {
			rows.Close()
			return BossStopChildResult{}, err
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return BossStopChildResult{}, err
	}
	rows.Close()
	if len(nodes) == 0 {
		return BossStopChildResult{}, fmt.Errorf("%w: no such session", ErrNotYours)
	}

	ts := tasks.NewStore(s.db)
	bossConv := sc.ConversationID()
	bossCaller := Caller{ProfileID: profileID, ConversationID: bossConv}
	_ = strings.TrimSpace(reason)

	var (
		stoppedIDs  []int64
		closedItems int
		rootConv    string
		rootState   = string(tasks.SessionStopped)
	)
	for _, n := range nodes {
		if n.id == session {
			rootConv = n.conv
			if n.archived != "" {
				return BossStopChildResult{}, fmt.Errorf("%w: session #%d is already archived", ErrInvalid, session)
			}
			if n.state == string(tasks.SessionDone) || n.state == string(tasks.SessionFailed) {
				return BossStopChildResult{}, fmt.Errorf("%w: session #%d is already %s", ErrInvalid, session, n.state)
			}
		}
	}
	for _, n := range nodes {
		if n.archived == "" && (n.state == string(tasks.SessionDraft) || n.state == string(tasks.SessionRunning) || n.state == string(tasks.SessionPaused)) {
			actor := leadActor(bossConv, n.id, n.conv)
			if _, err := ts.StopSession(ctx, profileID, n.id, actor); err != nil {
				return BossStopChildResult{}, err
			}
			stoppedIDs = append(stoppedIDs, n.id)
		}
		if n.conv != "" && s.IsDescendant(profileID, bossConv, n.conv) {
			if stopped, _ := s.StopIfIdle(profileID, n.conv); !stopped && !s.sessionStopped(profileID, n.conv) {
				_, _ = s.ControlChild(bossCaller, n.conv, KindStop)
			}
		}
		// Void open budget requests for this stopped child session.
		_ = s.voidSessionBudgetRequests(ctx, profileID, n.id)
		// Clear open person items tied to this child session:
		// 1) plan approval items pointing at this task session (even if conversation_id is the boss's)
		if res, err := s.db.ExecContext(ctx, `DELETE FROM coder_session_person_items WHERE profile_id = ? AND kind = ? AND ref_id = ?`,
			profileID, ItemPlanApproval, n.id); err == nil {
			if k, _ := res.RowsAffected(); k > 0 {
				closedItems += int(k)
			}
		}
		// 2) blocked-task items pointing at tasks of this task session
		if res, err := s.db.ExecContext(ctx, `DELETE FROM coder_session_person_items WHERE profile_id = ? AND kind = ?
			AND ref_id IN (SELECT id FROM tasks WHERE profile_id = ? AND session_id = ?)`,
			profileID, ItemBlockedTask, profileID, n.id); err == nil {
			if k, _ := res.RowsAffected(); k > 0 {
				closedItems += int(k)
			}
		}
		// 3) any remaining person items filed on the child's conversation (parked questions, critical asks, budget requests, child_stuck, etc.)
		if n.conv != "" {
			if res, err := s.db.ExecContext(ctx, `DELETE FROM coder_session_person_items WHERE profile_id = ? AND conversation_id = ?`,
				profileID, n.conv); err == nil {
				if k, _ := res.RowsAffected(); k > 0 {
					closedItems += int(k)
				}
			}
		}
	}
	if stoppedIDs == nil {
		stoppedIDs = []int64{}
	}
	return BossStopChildResult{
		Session:           session,
		State:             rootState,
		Conversation:      rootConv,
		StoppedSessions:   stoppedIDs,
		ClosedPersonItems: closedItems,
	}, nil
}
