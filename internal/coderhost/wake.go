package coderhost

import "time"

// wakePoll is how often the host looks, between two passes, for a command that
// was queued since. The look is one row by primary key, so it can be far more
// frequent than a pass (Host.Poll), which also sweeps and checks in.
const wakePoll = 50 * time.Millisecond

// missionSettle is how old a pending mission send is before it wakes a pass: its
// confirmation is recorded right after the command, and a pass before that would
// only hold it until the next one.
const missionSettle = 150 * time.Millisecond

// newestCommand is the id of the newest queued command (0: none) and whether it
// is ready for a pass. An unreadable database is not ready.
func (s *Store) newestCommand() (int64, bool) {
	var id int64
	var status, created string
	var mission bool
	err := s.db.QueryRow(`SELECT id, status, wants_mission, created_at FROM coder_session_commands ORDER BY id DESC LIMIT 1`).
		Scan(&id, &status, &mission, &created)
	if err != nil {
		return 0, false
	}
	if mission && status == CmdPending {
		if t, err := time.Parse(timeLayout, created); err == nil && s.now().Sub(t) < missionSettle {
			return id, false
		}
	}
	return id, true
}
