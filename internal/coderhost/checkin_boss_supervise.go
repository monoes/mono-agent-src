package coderhost

import (
	"fmt"
	"sort"
	"time"
)

// Supervision of the boss's spawned sessions (#1953). The boss's wake events (bossEvents) name a session that newly ended
// or failed a turn and a request that newly waits for it; a session that simply sits (silent, parked on a question or an
// approval, paused, or left failed) raised nothing, and showed up only as a line in the 30-minute digest, with nobody
// counting how often it had been pointed out. This pass makes each such session an event of its own, bounded:
//
//   - a session is stalled when it is silent for the boss's silent_minutes, waiting for a person (waiting_user), paused,
//     or idle after a failed turn (stallKind);
//   - it is named to the boss at most once per ChildStallInterval, with what it may do about it (stallWords), so a stall
//     that persists is no flood and an interval of the boss's own timer is not shortened by it;
//   - the wake rides the boss's existing wake path (MinCheckinGap, active hours, the run's budget, MaxBossIdleWakes), so
//     it adds no way to spend that the run's limits do not already cover. It is on by default for that reason: it only
//     adds to the reasons for a wake the run already pays for, and a boss woken MaxBossIdleWakes times with no progress is
//     paused as before;
//   - after ChildStallMaxAttempts mentions that did not clear the stall, the host raises a person item (ItemChildStuck)
//     naming the session and stops mentioning it, until it recovers.
//
// Nothing here answers, approves or grants: a stalled session whose request is the person's (a permission, a risky
// action, spend over the charter's limits) is for the person, and the prompt says so.

// ChildStallInterval is the least time between two mentions of the same stalled session to the boss.
var ChildStallInterval = 15 * time.Minute

// ChildStallMaxAttempts is how many mentions of one stall may pass without it clearing before the person is told.
var ChildStallMaxAttempts = 3

// ItemChildStuck is a session below a boss that stayed stalled through ChildStallMaxAttempts of the boss's wake-ups.
// conversation_id is the stalled session's conversation, ref_id the boss's task session. It is open while the boss's run
// and the boss run and the stalled session is not stopped; the host deletes it when the session is no longer stalled.
const ItemChildStuck = "child_stuck"

// childStall is what the host keeps of one stalled session between looks.
type childStall struct {
	Kind     string `json:"kind"`
	Attempts int    `json:"attempts"`     // mentions to the boss so far
	At       string `json:"at,omitempty"` // the last mention
}

// stallKind says why a session is stalled, or "".
func stallKind(c childFact) string {
	switch {
	case c.State == StateStopped:
		return ""
	case c.State == StateWaitingUser:
		return "waiting"
	case c.State == StatePaused:
		return "paused"
	case c.State == StateRunning && c.Silent:
		return "silent"
	case c.State == StateIdle && c.Status == "failed" && c.Queued == 0:
		return "failed"
	}
	return ""
}

// stallWords is one stalled session in words for the boss's prompt.
func stallWords(c childFact, st childStall, max int) string {
	why := map[string]string{
		"waiting": "it waits for an answer or a decision (answer it only if it is yours to answer with session_boss_answer_ask; a permission, a risky action or anything the charter keeps for the person is the person's, do not approve it yourself)",
		"paused":  "it is paused (resume it only if you paused it; a pause by the person stays)",
		"silent":  fmt.Sprintf("it has had no activity for %d minutes (steer it, or stop it and respawn the work)", c.SilentMi),
		"failed":  "its last turn failed (read why, then retry it with a changed instruction, hand the work to another session, or stop it)",
	}[st.Kind]
	return fmt.Sprintf("session %s is stalled: %s [mention %d of %d; after that the person is told]", c.ID, why, st.Attempts, max)
}

// superviseChildren compares the sessions below the boss with what was kept of earlier looks. keep is the stalls to
// store when nothing is queued (a mention not made is not counted), next the ones to store when this look's wake is
// queued, events the mentions this look makes, and escalate the sessions whose attempts are used up and that stay stalled.
func superviseChildren(before map[string]childStall, prevKids, children []childFact, now time.Time) (keep, next map[string]childStall, events []string, escalate []string) {
	keep, next = map[string]childStall{}, map[string]childStall{}
	old := map[string]childFact{}
	for _, c := range prevKids {
		old[c.ID] = c
	}
	for _, c := range children {
		kind := stallKind(c)
		if kind == "" {
			continue
		}
		if o, known := old[c.ID]; kind == "failed" && (!known || o.LastTurn != c.LastTurn) {
			continue // a turn that just failed is the wake's own reason (bossEvents); it is a stall if it is still there next look
		}
		prev := before[c.ID]
		if prev.Kind != kind {
			prev = childStall{Kind: kind}
		}
		keep[c.ID], next[c.ID] = prev, prev
		last, _ := time.Parse(timeLayout, prev.At)
		if prev.At != "" && now.Before(last.Add(ChildStallInterval)) {
			continue // mentioned lately
		}
		if prev.Attempts >= ChildStallMaxAttempts {
			escalate = append(escalate, c.ID)
			continue
		}
		st := prev
		st.Attempts++
		st.At = now.UTC().Format(timeLayout)
		next[c.ID] = st
		events = append(events, stallWords(c, st, ChildStallMaxAttempts))
	}
	sort.Strings(escalate)
	return keep, next, events, escalate
}

// escalateStalled raises the person item of each session and clears it for any session of this
// boss that recovered or stopped (stopped sessions are omitted from children).
func (h *Host) escalateStalled(profileID string, boss int64, children []childFact, escalate []string) {
	stalled := map[string]bool{}
	for _, c := range children {
		if stallKind(c) != "" {
			stalled[c.ID] = true
		}
	}
	for _, id := range escalate {
		if err := addPersonItem(h.Store.db, profileID, id, ItemChildStuck, "", boss, h.Store.stamp()); err != nil {
			h.logf("coder host: boss supervision for %s: %v", id, err)
		}
	}
	rows, err := h.Store.db.Query(`SELECT conversation_id FROM coder_session_person_items WHERE profile_id = ? AND kind = ? AND ref_id = ?`,
		profileID, ItemChildStuck, boss)
	if err != nil {
		return
	}
	var clear []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && !stalled[id] {
			clear = append(clear, id)
		}
	}
	rows.Close()
	for _, id := range clear {
		_, _ = h.Store.db.Exec(`DELETE FROM coder_session_person_items WHERE profile_id = ? AND conversation_id = ? AND kind = ? AND ref_id = ?`,
			profileID, id, ItemChildStuck, boss)
	}
}

// openChildStuckItems: the boss's session and its run still run and the stalled session is not stopped.
func (s *Store) openChildStuckItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		WHERE i.profile_id = ? AND i.kind = ? AND t.state = 'running' AND t.archived_at = ''
		AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = t.profile_id AND r.charter_id = t.doomsday_charter_id AND r.generation = t.doomsday_generation AND r.state = 'running')
		AND NOT EXISTS (SELECT 1 FROM coder_sessions cs WHERE cs.profile_id = i.profile_id AND cs.conversation_id = i.conversation_id AND cs.state IN ('paused', 'stopped'))
		ORDER BY i.id LIMIT ?`, profileID, ItemChildStuck, listLimitMax)
	if err != nil {
		return nil, err
	}
	var cands []PersonItem
	for rows.Next() {
		it := PersonItem{ProfileID: profileID, Kind: ItemChildStuck}
		if err := rows.Scan(&it.ID, &it.ConversationID, &it.RefID, &it.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, it)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var out []PersonItem
	for _, it := range cands {
		if !s.sessionStopped(profileID, it.ConversationID) {
			out = append(out, it)
		}
	}
	return out, nil
}
