package coderhost

// ItemFinishDecide is an open-ended run whose boss asked to finish and the host's check did not settle it (#1861): the boss's
// finish checks are used up, or a check could not run on this host. The person decides: `doomsday finish --begin` finishes
// the run, or it goes on. ref_id is the boss's task session. It is open while its run runs and closes by itself when the run
// stops, for its finish or otherwise. The item carries no text: the run's audit rows say what the checks found.
const ItemFinishDecide = "finish_decide"

// RaiseFinishDecide tells the person that the boss's finish waits for them. It is idempotent per boss session.
func (s *Store) RaiseFinishDecide(profileID, conversationID string, bossSession int64) error {
	return s.addPersonItem(profileID, conversationID, ItemFinishDecide, "", bossSession)
}

// openFinishDecideItems: the boss's session is the run's (not archived, same conversation) and its run still runs.
func (s *Store) openFinishDecideItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		WHERE i.profile_id = ? AND i.kind = ? AND t.archived_at = '' AND t.conversation_id = i.conversation_id
		AND EXISTS (SELECT 1 FROM doomsday_runs r WHERE r.profile = t.profile_id AND r.charter_id = t.doomsday_charter_id AND r.generation = t.doomsday_generation AND r.state = 'running')
		ORDER BY i.id LIMIT ?`, profileID, ItemFinishDecide, listLimitMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PersonItem
	for rows.Next() {
		it := PersonItem{ProfileID: profileID, Kind: ItemFinishDecide}
		if err := rows.Scan(&it.ID, &it.ConversationID, &it.RefID, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
