package coderhost

import (
	"encoding/json"
	"time"
)

// A mission lead with open work that nobody is moving (no task child session running or queued) and whose snapshot did
// not change is still woken when check-ins skip unchanged looks: a check-in turn that failed (a rate limit) or that only
// started workers which ended with it would otherwise leave the mission asleep for good. It is woken at most
// MaxRewakes times, RewakeBackoff after the end of its last turn; any change resets the count, and so does a turn of
// the person's. After the last retry the lead is no longer woken and the person is told with an ItemStalledMission.

// MaxRewakes is how many times a stuck mission lead is woken with nothing changed before the person is told.
const MaxRewakes = 3

// RewakeBackoff is the wait before each retry, measured from the end of the lead's last turn.
var RewakeBackoff = [MaxRewakes]time.Duration{15 * time.Minute, 30 * time.Minute, 60 * time.Minute}

// ItemStalledMission is a running mission whose lead was woken MaxRewakes times with no progress. ref_id is the
// task_sessions id. It is open while that session runs, the lead's count stands at MaxRewakes and no person has written
// to the lead since; it closes by itself when the mission moves or the person writes.
const ItemStalledMission = "stalled_mission"

// stuck says whether the mission has open work a lead can move and nothing else is moving it.
func (m *missionFact) stuck() bool {
	return m.open() && m.ChildRun == 0 && m.ChildQueued == 0
}

// raiseStalled tells the person that a mission stopped being woken. It is idempotent per mission session.
func (s *Store) raiseStalled(profileID, conversationID string, session int64) error {
	return addPersonItem(s.db, profileID, conversationID, ItemStalledMission, "", session, s.stamp())
}

// dropStalled removes a lead's stalled-mission items once its count is reset, so a later stall is a new item.
func (s *Store) dropStalled(profileID, conversationID string) {
	_, _ = s.db.Exec(`DELETE FROM coder_session_person_items WHERE profile_id = ? AND conversation_id = ? AND kind = ?`,
		profileID, conversationID, ItemStalledMission)
}

// openStalledItems: the mission still runs, the lead is not stopped, its count is at MaxRewakes and its newest turn is
// still the host's (a person's turn since closes the item at once, before the next look resets the count).
func (s *Store) openStalledItems(profileID string) ([]PersonItem, error) {
	rows, err := s.db.Query(`SELECT i.id, i.conversation_id, i.ref_id, i.created_at, c.checkin_snapshot FROM coder_session_person_items i
		JOIN task_sessions t ON t.id = i.ref_id AND t.profile_id = i.profile_id
		JOIN coder_sessions c ON c.profile_id = i.profile_id AND c.conversation_id = i.conversation_id
		WHERE i.profile_id = ? AND i.kind = ? AND t.state = 'running' AND t.archived_at = '' ORDER BY i.id LIMIT ?`,
		profileID, ItemStalledMission, listLimitMax)
	if err != nil {
		return nil, err
	}
	type cand struct {
		it   PersonItem
		snap string
	}
	var cands []cand
	for rows.Next() {
		c := cand{it: PersonItem{ProfileID: profileID, Kind: ItemStalledMission}}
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
		_ = json.Unmarshal([]byte(c.snap), &snap)
		if snap.Rewake < MaxRewakes || s.sessionStopped(profileID, c.it.ConversationID) {
			continue
		}
		if streak, _, _, err := s.CheckinStreak(profileID, c.it.ConversationID); err == nil && streak == 0 {
			continue
		}
		out = append(out, c.it)
	}
	return out, nil
}
