package coderhost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
// A wake that finds nothing changed in the boss's tree since the last one counts (bossFact.Idle, kept in the check-in
// snapshot so a host restart keeps it). After MaxBossIdleWakes such wakes in a row the host stops waking the boss and
// tells the person (ItemBossPaused). Any change in the tree, or a turn of the person's, resets the count.

// BossWakeInterval is the boss's timer.
const BossWakeInterval = 30 * time.Minute

// MaxBossIdleWakes is how many wakes in a row may find nothing new before the boss is paused.
const MaxBossIdleWakes = 3

// ItemBossPaused is a running run whose boss the host stopped waking after MaxBossIdleWakes wakes with nothing new.
// ref_id is the boss's task session. It is open while that session and its run run, the boss's count stands at
// MaxBossIdleWakes and no person has written to the boss since; it closes by itself when the tree moves.
const ItemBossPaused = "boss_paused"

// bossFact is what the host knows of the boss's tree at a look: numbers, states and ids from its own rows.
type bossFact struct {
	Session int64    `json:"session"`
	Tree    string   `json:"tree"`              // digest of the task sessions below the boss: their states and task counts
	Ledger  string   `json:"ledger"`            // digest of the run's strategy directions and epochs
	Waiting []string `json:"waiting,omitempty"` // requests waiting for the boss: plan:<session>, budget:<request>, ask:<ask>
	Idle    int      `json:"idle,omitempty"`    // wakes in a row that found nothing new
}

// bossCTE is the task sessions below a boss (parameters: profile, boss session, profile).
const bossCTE = `WITH RECURSIVE tree(id) AS (SELECT id FROM task_sessions WHERE profile_id = ? AND parent_session_id = ?
	UNION ALL SELECT c.id FROM task_sessions c JOIN tree t ON c.parent_session_id = t.id WHERE c.profile_id = ?) `

// bossRows maps every conversation `boss new` made (tasks.BossAnyConversationSQL) to the id of its stamped task session
// while that session runs in the profile's running run, else to 0.
func (s *Store) bossRows(where string, args ...any) (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT c.profile_id, c.id, COALESCE((SELECT s.id FROM task_sessions s
		JOIN doomsday_runs r ON r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id AND r.generation = s.doomsday_generation AND r.state = 'running'
		WHERE s.profile_id = c.profile_id AND s.conversation_id = c.id AND s.kind = 'mission' AND s.doomsday_charter_id <> '' AND s.archived_at = ''
		AND s.state = 'running' AND COALESCE(s.parent_session_id, 0) = 0 ORDER BY s.id DESC LIMIT 1), 0)
		FROM ai_chat_conversations c WHERE `+tasks.BossAnyConversationSQL("c")+where, args...)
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
	f := bossFact{Session: boss}
	tree := sha256.New()
	rows, err := s.db.Query(bossCTE+`SELECT s.id, s.state, s.archived_at <> '', COALESCE((SELECT GROUP_CONCAT(x, ',') FROM
		(SELECT status || '/' || verified || '/' || blocked || '=' || COUNT(*) AS x FROM tasks WHERE session_id = s.id GROUP BY status, verified, blocked ORDER BY 1)), '')
		FROM task_sessions s WHERE s.id IN tree ORDER BY s.id`, profileID, boss, profileID)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var id int64
		var state, counts string
		var archived bool
		if err := rows.Scan(&id, &state, &archived, &counts); err != nil {
			rows.Close()
			return f, err
		}
		fmt.Fprintf(tree, "%d:%s:%v:%s\n", id, state, archived, counts)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return f, err
	}
	f.Tree = hex.EncodeToString(tree.Sum(nil)[:12])
	for _, q := range []struct{ kind, query string }{
		{"plan", bossCTE + `SELECT DISTINCT t.id FROM coder_session_person_items i JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
			WHERE i.profile_id = ? AND i.kind = '` + ItemPlanApproval + `' AND t.state = 'draft' AND t.archived_at = '' AND t.id IN tree ORDER BY t.id`},
		{"budget", bossCTE + `SELECT id FROM coder_budget_requests WHERE profile_id = ? AND status = 'open' AND session_id IN tree ORDER BY id`},
	} {
		ids, err := s.int64s(q.query, profileID, boss, profileID, profileID)
		if err != nil {
			return f, err
		}
		for _, id := range ids {
			f.Waiting = append(f.Waiting, q.kind+":"+strconv.FormatInt(id, 10))
		}
	}
	asks, err := s.int64s(`SELECT id FROM coder_session_asks WHERE profile_id = ? AND ancestor_session = ? AND status = 'open' ORDER BY id`, profileID, boss)
	if err != nil {
		return f, err
	}
	for _, id := range asks {
		f.Waiting = append(f.Waiting, "ask:"+strconv.FormatInt(id, 10))
	}
	var ledger string
	err = s.db.QueryRow(`SELECT COALESCE((SELECT GROUP_CONCAT(x, ',') FROM (SELECT d.direction_id || ':' || d.state AS x FROM doomsday_strategy_directions d
		WHERE d.profile = b.profile_id AND d.generation = b.doomsday_generation ORDER BY 1)), '') || '|' ||
		COALESCE((SELECT GROUP_CONCAT(x, ',') FROM (SELECT e.epoch_seq || ':' || e.state AS x FROM doomsday_strategy_epochs e
		WHERE e.profile = b.profile_id AND e.generation = b.doomsday_generation ORDER BY e.epoch_seq)), '')
		FROM task_sessions b WHERE b.profile_id = ? AND b.id = ?`, profileID, boss).Scan(&ledger)
	if err != nil {
		return f, err
	}
	sum := sha256.Sum256([]byte(ledger))
	f.Ledger = hex.EncodeToString(sum[:12])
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
	if h.Store.bossWakeBlocked(m.ProfileID, boss) != "" {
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
	moved := streak == 0 || bossMoved(before, cur)
	if !moved {
		cur.Boss.Idle = before.Boss.Idle
	}
	if before.Boss.Idle >= MaxBossIdleWakes && cur.Boss.Idle == 0 {
		h.Store.dropBossPaused(m.ProfileID, m.ConversationID)
	}
	events := bossEvents(before, cur)
	if lastFailed || before.EnqFail {
		events = nil // after a wake that did not complete, or one that could not be queued, only the timer brings the next
	}
	since := last
	if lastTurnEnd.After(since) {
		since = lastTurnEnd
	}
	due := now.Sub(since) >= BossWakeInterval
	if len(events) == 0 && !due {
		return
	}
	if cur.Boss.Idle >= MaxBossIdleWakes {
		// Woken as often as it may be with nothing new: it is not woken again until its tree moves, and the person is told.
		if err := addPersonItem(h.Store.db, m.ProfileID, m.ConversationID, ItemBossPaused, "", boss, h.Store.stamp()); err != nil {
			h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		}
		save(cur)
		return
	}
	if !moved {
		cur.Boss.Idle++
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
	curJSON, _ := json.Marshal(cur)
	if _, err := h.Store.EnqueueWithCheckin(Command{
		ProfileID: m.ProfileID, ConversationID: m.ConversationID, Kind: KindSend,
		TurnID: CheckinTurnPrefix + hex.EncodeToString(turn), Message: bossDigestText(reason, cur) + h.steerLine(m.ProfileID, len(cur.Children)),
	}, Checkin{At: nowStr, Snapshot: string(curJSON)}); err != nil {
		h.logf("coder host: boss check-in for %s: %v", m.ConversationID, err)
		retry := before
		retry.EnqFail = true
		save(retry)
	}
}

// bossMoved says whether anything changed in the boss's tree between two looks.
func bossMoved(before, now snapshot) bool {
	sig := func(s snapshot) string {
		var b strings.Builder
		for _, c := range s.Children {
			fmt.Fprintf(&b, "%s:%s:%s:%s;", c.ID, c.State, c.LastTurn, c.Status)
		}
		return b.String()
	}
	return sig(before) != sig(now) || before.Boss.Tree != now.Boss.Tree || before.Boss.Ledger != now.Boss.Ledger || !slices.Equal(before.Boss.Waiting, now.Boss.Waiting)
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
		return "the plan of session #" + id + " waits for your approval (session_boss_approve_plan)"
	case "budget":
		return "budget request #" + id + " waits for you (session_boss_grant_budget)"
	}
	return "ask #" + id + " waits for your answer (session_boss_answer_ask)"
}

// bossDigestText is the boss's wake message: facts from the host's rows only.
func bossDigestText(reason string, s snapshot) string {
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
	if s.Boss.Idle > 0 {
		fmt.Fprintf(&b, "Wake-ups in a row with nothing new in your run: %d of %d; after that the host stops waking you and tells the person.\n", s.Boss.Idle, MaxBossIdleWakes)
	}
	b.WriteString("Decide what the run needs next and act through your own tools: approve, grant and answer inside the charter, spawn or stop sessions, " +
		"re-evaluate the directions and record them in the strategy ledger, or finish through the boss finish tools. You direct; you do not do the work. " +
		"Do not redo finished work. This message was written by the host, not by the person or by any of these sessions.")
	return b.String()
}

// dropBossPaused removes a boss's pause items once its tree moved, so a later pause is a new item.
func (s *Store) dropBossPaused(profileID, conversationID string) {
	_, _ = s.db.Exec(`DELETE FROM coder_session_person_items WHERE profile_id = ? AND conversation_id = ? AND kind = ?`,
		profileID, conversationID, ItemBossPaused)
}

// openBossPausedItems: the boss's session and its run still run, the boss is not stopped, its count is at
// MaxBossIdleWakes and its newest turn is still the host's.
func (s *Store) openBossPausedItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at, c.checkin_snapshot FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		JOIN coder_sessions c ON c.profile_id = i.profile_id AND c.conversation_id = i.conversation_id
		WHERE i.profile_id = ? AND i.kind = ? AND t.state = 'running' AND t.archived_at = '' AND t.conversation_id = i.conversation_id
		AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = t.profile_id AND r.charter_id = t.doomsday_charter_id AND r.generation = t.doomsday_generation AND r.state = 'running')
		ORDER BY i.id LIMIT ?`, profileID, ItemBossPaused, listLimitMax)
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

// BossWakePaused says whether the host stopped waking the boss of the session's run (an open ItemBossPaused).
func (s *Store) BossWakePaused(profileID string, bossSession int64) (bool, error) {
	items, err := s.openBossPausedItems(profileID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(items, func(it PersonItem) bool { return it.RefID == bossSession }), nil
}
