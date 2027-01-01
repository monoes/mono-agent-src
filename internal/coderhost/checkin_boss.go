package coderhost

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/tasks"
)

// The boss of an open-ended run is checked in on by rules of its own (checkinPass hands it here). It is woken
//   - when a session below it finished its turn, failed or ended;
//   - when a request waits for it: a plan to approve, a budget request, an ask addressed to it;
//   - BossWakeInterval after it was last woken or its last turn ended.
//
// Only while its run is running and its own session is running: after Stop or the finish's begin nothing wakes it. A
// wake is not queued while the run's budget is used up (the run waits). The check-in settings of an attended chat
// (interval, triggers, the streak limit) do not apply to the boss: the run's own limits bound it.
//
// A wake that started a turn and was followed by no progress in the boss's tree counts (bossFact.Idle, kept in the
// check-in snapshot so a host restart keeps it); progress is what the boss cannot make cheaply itself (bossProgress). After
// MaxBossIdleWakes such wakes in a row the host stops waking the boss and tells the person (ItemBossPaused). Progress, or a
// turn of the person's, resets the count.

// BossWakeInterval is the boss's timer.
const BossWakeInterval = 30 * time.Minute

// MaxBossIdleWakes is how many wake-ups in a row may be followed by no progress before the boss is paused.
const MaxBossIdleWakes = 3

// ItemBossPaused is a running run whose boss the host stopped waking after MaxBossIdleWakes wakes with no progress.
// ref_id is the boss's task session. It is open while that session and its run run, the boss's count stands at
// MaxBossIdleWakes and no person has written to the boss since; it closes by itself when the tree makes progress.
const ItemBossPaused = "boss_paused"

// bossFact is what the host knows of the boss's tree at a look: numbers, states and ids from its own rows.
type bossFact struct {
	Session int64                 `json:"session"`
	Nodes   map[int64]bossNode    `json:"nodes,omitempty"`   // the task sessions below the boss
	Waiting []string              `json:"waiting,omitempty"` // requests waiting for the boss: plan:<session>, budget:<request>, ask:<ask>
	Person  []string              `json:"person,omitempty"`  // requests below the boss the charter keeps for the person (forThePerson)
	Stalls  map[string]childStall `json:"stalls,omitempty"`  // sessions below the boss that sit stalled, with the mentions made (checkin_boss_supervise.go)
	Idle    int                   `json:"idle,omitempty"`    // wakes in a row that started a turn and were followed by no progress
	Pending string                `json:"pending,omitempty"` // the turn of the last wake, queued with no progress: it counts once it started
}

// bossCTE is the task sessions below a boss (parameters: profile, boss session, profile).
const bossCTE = `WITH RECURSIVE tree(id) AS (SELECT id FROM task_sessions WHERE profile_id = ? AND parent_session_id = ?
	UNION ALL SELECT c.id FROM task_sessions c JOIN tree t ON c.parent_session_id = t.id WHERE c.profile_id = ?) `

// bossRows maps every conversation `boss new` made (tasks.BossAnyConversationSQL) to the id of its stamped task session
// while that session runs in the profile's running run, else to 0.
func (s *Store) bossRows(where string, args ...any) (map[string]int64, error) {
	return s.bossMap(`SELECT c.profile_id, c.id, COALESCE((SELECT s.id FROM task_sessions s
		JOIN doomsday_runs r ON r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id AND r.generation = s.doomsday_generation AND r.state = 'running'
		WHERE s.profile_id = c.profile_id AND s.conversation_id = c.id AND s.kind = 'mission' AND s.doomsday_charter_id <> '' AND s.archived_at = ''
		AND s.state = 'running' AND COALESCE(s.parent_session_id, 0) = 0 ORDER BY s.id DESC LIMIT 1), 0)
		FROM ai_chat_conversations c WHERE `+tasks.BossAnyConversationSQL("c")+where, args...)
}

// bossConversations maps every conversation `boss new` made to 0, without asking whether its run is running: what a
// check-in pass leaves alone when bossRows does not read.
func (s *Store) bossConversations() (map[string]int64, error) {
	return s.bossMap(`SELECT c.profile_id, c.id, 0 FROM ai_chat_conversations c WHERE ` + tasks.BossAnyConversationSQL("c"))
}

func (s *Store) bossMap(query string, args ...any) (map[string]int64, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var profile, conv string
		var id int64
		if err := rows.Scan(&profile, &conv, &id); err != nil {
			return nil, err
		}
		out[profile+"\x00"+conv] = id
	}
	return out, rows.Err()
}

// bossOf says whether the conversation is a boss's and, if its run is running, its task session.
func (s *Store) bossOf(profileID, conversationID string) (session int64, isBoss bool, err error) {
	m, err := s.bossRows(` AND c.profile_id = ? AND c.id = ?`, profileID, conversationID)
	if err != nil {
		return 0, false, err
	}
	session, isBoss = m[profileID+"\x00"+conversationID]
	return session, isBoss, nil
}

// bossTree reads the boss's tree for a look.
func (s *Store) bossTree(profileID string, boss int64) (bossFact, error) {
	f := bossFact{Session: boss, Nodes: map[int64]bossNode{}}
	rows, err := s.db.Query(bossCTE+`SELECT s.id, s.state,
		(SELECT COUNT(*) FROM tasks WHERE session_id = s.id AND status = 'done'),
		(SELECT COUNT(*) FROM tasks WHERE session_id = s.id AND verified = 1),
		(SELECT COUNT(*) FROM tasks WHERE session_id = s.id AND status = 'review')
		FROM task_sessions s WHERE s.id IN tree ORDER BY s.id`, profileID, boss, profileID)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var id int64
		var n bossNode
		if err := rows.Scan(&id, &n.State, &n.Done, &n.Verified, &n.Review); err != nil {
			rows.Close()
			return f, err
		}
		f.Nodes[id] = n
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return f, err
	}
	tree := []any{profileID, boss, profileID, profileID}
	for _, q := range []struct {
		kind, query string
		args        []any
	}{
		{"plan", bossCTE + `SELECT DISTINCT t.id FROM coder_session_person_items i JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
			WHERE i.profile_id = ? AND i.kind = '` + ItemPlanApproval + `' AND t.state = 'draft' AND t.archived_at = '' AND t.id IN tree ORDER BY t.id`, tree},
		{"budget", bossCTE + `SELECT id FROM coder_budget_requests WHERE profile_id = ? AND status = 'open' AND session_id IN tree ORDER BY id`, tree},
		{"ask", `SELECT id FROM coder_session_asks WHERE profile_id = ? AND ancestor_session = ? AND status = 'open' ORDER BY id`, []any{profileID, boss}},
	} {
		ids, err := s.int64s(q.query, q.args...)
		if err != nil {
			return f, err
		}
		for _, id := range ids {
			w := q.kind + ":" + strconv.FormatInt(id, 10)
			if s.forThePerson(profileID, q.kind, id) {
				f.Person = append(f.Person, w)
			} else {
				f.Waiting = append(f.Waiting, w)
			}
		}
	}
	return f, nil
}

func (s *Store) int64s(query string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// bossWakeBlocked says why the boss may not be woken now, or "": its run's budget is used up (the run waits), or a read
// failed (readFailed).
func (s *Store) bossWakeBlocked(profileID string, boss int64) string {
	rb, ok, err := tasks.NewStore(s.db).RunBudgetOf(context.Background(), profileID, boss)
	if err != nil {
		return readFailed + "the run's budget does not read: " + err.Error()
	}
	if ok && rb.Bounded() && (rb.Spent() || rb.Over()) {
		return "the run's budget is used up: the run waits and the boss is not woken"
	}
	return ""
}

// bossWakeStillAllowed re-checks, when a boss's wake is about to run, what allowed it to be queued (boss: its task session
// while its run is running, else 0). The streak limit of an attended chat is not asked.
func (h *Host) bossWakeStillAllowed(x Session, boss int64, now time.Time) string {
	if boss == 0 {
		return "the boss's run is not running: nothing wakes the boss"
	}
	if !x.Unattended {
		return "the session is no longer unattended"
	}
	if why := h.Store.bossWakeBlocked(x.ProfileID, boss); why != "" {
		return why
	}
	settings, err := h.Store.GetSettings(x.ProfileID, x.ConversationID)
	if err != nil {
		return readFailed + "the session's settings do not read: " + err.Error()
	}
	if !withinActiveHours(settings.ActiveHours, now) {
		return "outside the session's active hours"
	}
	return ""
}

// bossCheckin is checkinOne for the boss of a running run (boss is its task session).
func (h *Host) bossCheckin(now time.Time, m Session, children []Session, boss int64) {
	if !m.Unattended || m.State != StateIdle || m.TurnID != "" || h.Store.PendingFor(m.ProfileID, m.ConversationID) > 0 {
		return
	}
	settings, err := h.Store.GetSettings(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: boss check-in for %s: settings: %v", m.ConversationID, err)
		return
	}
	prev, err := h.Store.GetCheckin(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		return
	}
	cur := h.snapshotOf(now, m.ProfileID, children, settings.SilentMinutes)
	fact, err := h.Store.bossTree(m.ProfileID, boss)
	if err != nil {
		h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		return
	}
	cur.Boss = &fact
	nowStr := now.UTC().Format(timeLayout)
	save := func(s snapshot) {
		b, _ := json.Marshal(s)
		if err := h.Store.SaveCheckin(m.ProfileID, m.ConversationID, Checkin{At: nowStr, Snapshot: string(b)}); err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		}
	}
	var before snapshot
	_ = json.Unmarshal([]byte(prev.Snapshot), &before)
	last, _ := time.Parse(timeLayout, prev.At)
	if prev.At == "" || now.Before(last) || before.Boss == nil || before.Boss.Session != boss {
		save(cur) // first sight of this boss, or the clock went back: the baseline
		return
	}
	streak, lastTurnEnd, lastFailed, err := h.Store.CheckinStreak(m.ProfileID, m.ConversationID)
	if err != nil {
		h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		return
	}
	// A boss that has had no turn yet waits for its first one (the start queues it); a wake is not its charter.
	if lastTurnEnd.IsZero() || now.Sub(last) < MinCheckinGap || now.Sub(lastTurnEnd) < MinCheckinGap || !withinActiveHours(settings.ActiveHours, now) {
		return
	}
	// The last wake, queued with no progress, counts only if its turn started: a wake refused at its launch is no wake-up.
	idle := before.Boss.Idle
	if p := before.Boss.Pending; p != "" {
		started, err := h.Store.turnStarted(m.ProfileID, m.ConversationID, p)
		if err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
			return
		}
		if started {
			idle++
		}
	}
	progress := streak == 0 // a turn of the person's
	if !progress {
		if progress, err = h.Store.bossProgress(m.ProfileID, m.ConversationID, before.Boss, cur.Boss); err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
			return
		}
	}
	if progress {
		idle = 0
	}
	cur.Boss.Idle = idle
	if before.Boss.Idle >= MaxBossIdleWakes && idle == 0 {
		h.Store.dropBossPaused(m.ProfileID, m.ConversationID) // also while the run waits for its budget below
	}
	clearIdle := func() {
		if before.Boss.Idle == 0 || idle != 0 {
			return
		}
		// Persist the cleared idle count while keeping prev.At and before.Boss.Nodes intact so the
		// wake timer is not shifted, the next scheduled wake still sees the progress as fresh, and
		// openBossPausedItems stops surfacing a stale synthetic boss_paused item immediately.
		cleared := before
		bossCopy := *before.Boss
		bossCopy.Idle = 0
		bossCopy.Pending = ""
		cleared.Boss = &bossCopy
		b, _ := json.Marshal(cleared)
		if err := h.Store.SaveCheckin(m.ProfileID, m.ConversationID, Checkin{At: prev.At, Snapshot: string(b)}); err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		}
	}
	if h.Store.bossWakeBlocked(m.ProfileID, boss) != "" {
		clearIdle()
		return
	}
	keep, next, stallEvents, escalate := superviseChildren(before.Boss.Stalls, before.Children, cur.Children, now)
	cur.Boss.Stalls = keep
	h.escalateStalled(m.ProfileID, boss, cur.Children, escalate)
	events := bossEvents(before, cur)
	events = append(events, stallEvents...)
	if lastFailed || before.EnqFail {
		events = nil // after a wake that did not complete, or one that could not be queued, only the timer brings the next
	}
	since := last
	if lastTurnEnd.After(since) {
		since = lastTurnEnd
	}
	due := now.Sub(since) >= BossWakeInterval
	if len(events) == 0 && !due {
		clearIdle()
		return
	}
	if idle >= MaxBossIdleWakes {
		// Woken as often as it may be with nothing new: it is not woken again until its tree moves, and the person is told.
		if err := addPersonItem(h.Store.db, m.ProfileID, m.ConversationID, ItemBossPaused, "", boss, h.Store.stamp()); err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		}
		save(cur)
		return
	}
	if fresh, ok, err := h.Store.GetSession(m.ProfileID, m.ConversationID); err != nil || !ok || !fresh.Unattended ||
		fresh.State != StateIdle || fresh.TurnID != "" || h.Store.PendingFor(m.ProfileID, m.ConversationID) > 0 {
		return
	}
	if again, isBoss, err := h.Store.bossOf(m.ProfileID, m.ConversationID); err != nil || !isBoss || again != boss || h.Store.bossWakeBlocked(m.ProfileID, boss) != "" {
		return
	}
	reason := fmt.Sprintf("%d minutes since you were last woken", int(BossWakeInterval/time.Minute))
	if len(events) > 0 {
		reason = strings.Join(events, "; ")
	}
	turn := make([]byte, 8)
	_, _ = rand.Read(turn)
	turnID := CheckinTurnPrefix + hex.EncodeToString(turn)
	shown := idle
	if !progress {
		cur.Boss.Pending, shown = turnID, idle+1
	}
	cur.Boss.Stalls = next // the mentions of this wake count once it is queued
	curJSON, _ := json.Marshal(cur)
	if _, err := h.Store.EnqueueWithCheckin(Command{
		ProfileID: m.ProfileID, ConversationID: m.ConversationID, Kind: KindSend,
		TurnID: turnID, Message: bossDigestText(reason, cur, shown) + h.steerLine(m.ProfileID, len(cur.Children)),
	}, Checkin{At: nowStr, Snapshot: string(curJSON)}); err != nil {
		h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		retry := before
		retry.EnqFail = true
		save(retry)
	}
}

// bossEvents names, with their ids, what wakes the boss early: a session below it that finished its turn, failed or
// ended, and a request that started waiting for it.
func bossEvents(before, now snapshot) []string {
	ended := func(status string) bool {
		return status == "completed" || status == "failed" || status == "interrupted"
	}
	old := map[string]childFact{}
	for _, c := range before.Children {
		old[c.ID] = c
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range now.Children {
		seen[c.ID] = true
		o, known := old[c.ID]
		if !ended(c.Status) || (known && c.LastTurn == o.LastTurn && ended(o.Status)) {
			continue
		}
		if c.Status == "completed" {
			out = append(out, "session "+c.ID+" finished its turn")
		} else {
			out = append(out, "session "+c.ID+" failed")
		}
	}
	for _, c := range before.Children {
		if !seen[c.ID] {
			out = append(out, "session "+c.ID+" ended")
		}
	}
	for _, w := range now.Boss.Waiting {
		if !slices.Contains(before.Boss.Waiting, w) {
			out = append(out, waitingWords(w))
		}
	}
	return out
}

// waitingWords is a waiting request in words, with the tool that answers it.
func waitingWords(w string) string {
	kind, id, _ := strings.Cut(w, ":")
	switch kind {
	case "plan":
		return "the plan of session #" + id + " waits for your approval (read it with session_boss_pending, then session_boss_approve_plan)"
	case "budget":
		return "budget request #" + id + " waits for you (read it with session_boss_pending, then session_boss_grant_budget)"
	}
	return "ask #" + id + " waits for your answer (session_boss_answer_ask)"
}

// bossDigestText is the boss's wake message: facts from the host's rows only.
// idle is the count of wake-ups in a row with no progress, this one included.
func bossDigestText(reason string, s snapshot, idle int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[CHECK-IN] Boss wake-up (%s).\n", reason)
	if len(s.Children) == 0 {
		b.WriteString("No session runs below you now.\n")
	} else {
		b.WriteString("The sessions below you, as the host sees them now:\n")
		childLines(&b, s)
	}
	if len(s.Boss.Waiting) > 0 {
		words := make([]string, 0, len(s.Boss.Waiting))
		for _, w := range s.Boss.Waiting {
			words = append(words, waitingWords(w))
		}
		b.WriteString("Waiting for you: " + strings.Join(words, "; ") + ".\n")
	}
	if idle > 0 {
		fmt.Fprintf(&b, "Wake-ups in a row with nothing new in your run: %d of %d; after that the host stops waking you and tells the person.\n", idle, MaxBossIdleWakes)
	}
	b.WriteString("Decide what the run needs next and act through your own tools: approve, grant and answer inside the charter, spawn or stop sessions, " +
		"re-evaluate the directions and record them in the strategy ledger, or finish through the boss finish tools. You direct; you do not do the work. " +
		"Do not redo finished work. This message was written by the host, not by the person or by any of these sessions.")
	return b.String()
}

// dropBossPaused removes a boss's pause items once its tree made progress, so a later pause is a new item.
func (s *Store) dropBossPaused(profileID, conversationID string) {
	_, _ = s.db.Exec(`DELETE FROM coder_session_person_items WHERE profile_id = ? AND conversation_id = ? AND kind = ?`,
		profileID, conversationID, ItemBossPaused)
}

// openRealBossPausedItems returns persisted ItemBossPaused items: the boss's session and its run still run, the boss
// is not stopped, its count is at MaxBossIdleWakes, its newest turn is still the host's, and it does not already have
// an open ItemFinishDecide item awaiting the person.
func (s *Store) openRealBossPausedItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at, c.checkin_snapshot FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		JOIN coder_sessions c ON c.profile_id = i.profile_id AND c.conversation_id = i.conversation_id
		WHERE i.profile_id = ? AND i.kind = ? AND t.state = 'running' AND t.archived_at = '' AND t.conversation_id = i.conversation_id
		AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = t.profile_id AND r.charter_id = t.doomsday_charter_id AND r.generation = t.doomsday_generation AND r.state = 'running')
		AND NOT EXISTS (SELECT 1 FROM coder_session_commands cmd WHERE cmd.profile_id = i.profile_id AND cmd.conversation_id = i.conversation_id AND cmd.status IN ('pending', 'running'))
		AND NOT EXISTS (SELECT 1 FROM coder_session_person_items f WHERE f.profile_id = i.profile_id AND f.kind = ? AND f.ref_id = i.ref_id)
		ORDER BY i.id LIMIT ?`, profileID, ItemBossPaused, ItemFinishDecide, listLimitMax)
	if err != nil {
		return nil, err
	}
	type cand struct {
		it   PersonItem
		snap sql.NullString
	}
	var cands []cand
	for rows.Next() {
		c := cand{it: PersonItem{ProfileID: profileID, Kind: ItemBossPaused}}
		if err := rows.Scan(&c.it.ID, &c.it.ConversationID, &c.it.RefID, &c.it.CreatedAt, &c.snap); err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var out []PersonItem
	for _, c := range cands {
		var snap snapshot
		_ = json.Unmarshal([]byte(c.snap.String), &snap)
		if snap.Boss == nil || snap.Boss.Session != c.it.RefID || snap.Boss.Idle < MaxBossIdleWakes || s.sessionStopped(profileID, c.it.ConversationID) {
			continue
		}
		if streak, _, _, err := s.CheckinStreak(profileID, c.it.ConversationID); err == nil && streak == 0 {
			continue
		}
		out = append(out, c.it)
	}
	return out, nil
}

// openBossPausedItems lists open ItemBossPaused rows for the Human in Loop inbox, plus synthetic entries (id = -session)
// for any running open-ended boss that is idle with all children idle after at least one idle wake.
func (s *Store) openBossPausedItems(profileID string) ([]PersonItem, error) {
	out, err := s.openRealBossPausedItems(profileID)
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]bool, len(out))
	for _, it := range out {
		seen[it.RefID] = true
	}
	// Also surface any running open-ended boss that is currently idle with all children idle
	// and has already had at least one idle check-in (snap.Boss.Idle >= 1), so the user sees
	// the boss's latest question/instructions in Human in Loop immediately instead of waiting
	// for MaxBossIdleWakes.
	idleRows, err := s.db.Query(`SELECT t.id, c.conversation_id, c.updated_at, c.checkin_snapshot
		FROM task_sessions t
		JOIN coder_sessions c ON c.profile_id = t.profile_id AND c.conversation_id = t.conversation_id
		WHERE t.profile_id = ? AND t.state = 'running' AND t.archived_at = '' AND c.state = 'idle'
		AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = t.profile_id AND r.charter_id = t.doomsday_charter_id AND r.generation = t.doomsday_generation AND r.state = 'running')
		AND NOT EXISTS (SELECT 1 FROM coder_session_commands cmd WHERE cmd.profile_id = t.profile_id AND cmd.conversation_id = c.conversation_id AND cmd.status IN ('pending', 'running'))
		AND NOT EXISTS (SELECT 1 FROM coder_session_person_items f WHERE f.profile_id = t.profile_id AND f.kind = ? AND f.ref_id = t.id)
		ORDER BY t.id LIMIT ?`, profileID, ItemFinishDecide, listLimitMax)
	if err == nil {
		defer idleRows.Close()
		for idleRows.Next() {
			var sid int64
			var conv, updatedAt string
			var snapRaw sql.NullString
			if err := idleRows.Scan(&sid, &conv, &updatedAt, &snapRaw); err != nil || seen[sid] {
				continue
			}
			var snap snapshot
			_ = json.Unmarshal([]byte(snapRaw.String), &snap)
			if snap.Boss == nil || snap.Boss.Session != sid || snap.Boss.Idle < 1 || s.sessionStopped(profileID, conv) {
				continue
			}
			if streak, _, _, err := s.CheckinStreak(profileID, conv); err == nil && streak == 0 {
				continue
			}
			allIdle := true
			for _, ch := range snap.Children {
				if (ch.State != StateIdle && ch.State != StateStopped) || ch.Queued > 0 {
					allIdle = false
					break
				}
			}
			if !allIdle {
				continue
			}
			out = append(out, PersonItem{
				ID:             -sid, // synthetic id for live idle boss awaiting user decision
				ProfileID:      profileID,
				ConversationID: conv,
				Kind:           ItemBossPaused,
				RefID:          sid,
				CreatedAt:      updatedAt,
			})
		}
	}
	return out, nil
}

// BossWakePaused says whether the host stopped waking the boss of the session's run (a persisted ItemBossPaused at
// MaxBossIdleWakes, not a synthetic idle-boss inbox item).
func (s *Store) BossWakePaused(profileID string, bossSession int64) (bool, error) {
	items, err := s.openRealBossPausedItems(profileID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(items, func(it PersonItem) bool { return it.RefID == bossSession }), nil
}
