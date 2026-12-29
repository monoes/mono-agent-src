package coderhost

import (
	"github.com/monoes/mono-agent/internal/missionpursuit"
)

// ItemPursuitWaiting is a started pursuit that waits for the person (#1833): a limit is reached, a setting must change, or the goal
// check's criteria that are theirs wait for their answers. ref_id is the mission's task_sessions id. One item stands for one wait:
// when the reason changes the item is made again, so the person is told of the new reason too, and it goes when the wait ends.
// It is open while the session runs, the pursuit is started and not paused, and the reason the host last recorded is still one
// that waits for the person and the one the item was raised for (its reason column, #1862). The item carries no text: the
// pursuit status (task session pursuit status) and the goal check (task session goal check) say what to do, from host-written
// facts only.
const ItemPursuitWaiting = "pursuit_waiting"

// pursuitWaitRaisesItem says whether a waiting reason is one the person must clear. A blocked task has an item of its own
// (ItemBlockedTask); a running goal check and a ledger that does not read clear by themselves.
func pursuitWaitRaisesItem(waiting string) bool {
	return waiting != pursuitWaitingBlocked && missionpursuit.NeedsOf(false, waiting, true, true) == missionpursuit.NeedsYou
}

// syncPursuitWaitItem keeps the mission's item in step with the reason the gate recorded: an item raised for another reason
// goes, and a reason that waits for the person has one, which carries that reason. Called after the gate stored the reason;
// a failure is logged and the next gate tries again (the listing never shows an item under a reason it was not raised for).
func (h *Host) syncPursuitWaitItem(m pursuitMission, waiting string) {
	if _, err := h.Store.db.Exec(`DELETE FROM coder_session_person_items WHERE profile_id = ? AND kind = ? AND ref_id = ? AND reason <> ?`,
		m.Profile, ItemPursuitWaiting, m.ID, waiting); err != nil {
		h.logf("coder host: pursuit of session %d: dropping the person item of the old wait: %v", m.ID, err)
		return
	}
	if !pursuitWaitRaisesItem(waiting) {
		return
	}
	if _, err := h.Store.db.Exec(`INSERT OR IGNORE INTO coder_session_person_items (profile_id, conversation_id, kind, ref_id, created_at, reason) VALUES (?, ?, ?, ?, ?, ?)`,
		m.Profile, m.Conv, ItemPursuitWaiting, m.ID, h.Store.stamp(), waiting); err != nil {
		h.logf("coder host: pursuit of session %d: telling the person it waits for them: %v", m.ID, err)
	}
}

// dropPursuitWaitItems removes every pursuit item: a host whose pursuit loop is off runs no gate, so nothing would keep them in
// step with the pursuit (#1862). The loop raises them again when it runs. Called when the host starts with the loop off.
func (h *Host) dropPursuitWaitItems() {
	if _, err := h.Store.db.Exec(`DELETE FROM coder_session_person_items WHERE kind = ?`, ItemPursuitWaiting); err != nil {
		h.logf("coder host: the pursuit loop is off: dropping the pursuits' person items: %v", err)
	}
}

// openPursuitWaitItems: the mission session runs, its pursuit is started and not paused, and the reason the host recorded last
// waits for the person and is the one the item was raised for.
func (s *Store) openPursuitWaitItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at, w.waiting FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		JOIN mission_pursuit p ON p.session_id = t.id
		JOIN mission_pursuit_state w ON w.session_id = t.id
		WHERE i.profile_id = ? AND i.kind = ? AND t.state = 'running' AND t.archived_at = '' AND p.enabled = 1 AND p.paused_by = ''
		AND i.reason = w.waiting
		ORDER BY i.id LIMIT ?`, profileID, ItemPursuitWaiting, listLimitMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PersonItem
	for rows.Next() {
		it := PersonItem{ProfileID: profileID, Kind: ItemPursuitWaiting}
		var waiting string
		if err := rows.Scan(&it.ID, &it.ConversationID, &it.RefID, &it.CreatedAt, &waiting); err != nil {
			return nil, err
		}
		if pursuitWaitRaisesItem(waiting) {
			out = append(out, it)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	var live []PersonItem
	for _, it := range out {
		if !s.sessionEnded(profileID, it.ConversationID) {
			live = append(live, it)
		}
	}
	return live, nil
}
