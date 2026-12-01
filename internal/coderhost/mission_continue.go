package coderhost

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/tasks"
)

// MissionContinuation is the turn that continues a mission's lead after the operator approved or resumed its session:
// its turn id (one per revision, so starting it twice runs it once) and its message. The app and the CLI both use it.
func MissionContinuation(sessionID, rev int64) (turnID, message string) {
	return fmt.Sprintf("mission-%d-%d", sessionID, rev),
		fmt.Sprintf("Continue the approved mission session #%d. Read mission_status, then execute the ready work and verify the results.", sessionID)
}

// Why QueueMissionContinue queued nothing ("" when it queued the turn).
const (
	ContinueNotHost = "not_host" // the conversation is no host session that is not stopped
	ContinueBoss    = "boss"     // the lead is a boss: a message to it goes through the steer
	ContinuePursuit = "pursuit"  // the mission's pursuit is started: the pursuit loop alone wakes that lead
)

// QueueMissionContinue queues a mission lead's next turn for the host when its conversation is already a host session
// that is not stopped, is not a boss's (a message to a boss goes through the steer) and whose mission's pursuit is not
// started (the pursuit loop alone wakes that lead); otherwise nothing is queued and declined says why (ContinueNotHost,
// ContinueBoss, ContinuePursuit). The caller is the operator: the turn is the one the app starts after an approve or a resume.
func (s *Store) QueueMissionContinue(profileID, conversationID string, sessionID, rev int64) (c Command, declined string, err error) {
	x, found, err := s.GetSession(profileID, conversationID)
	if err != nil {
		return Command{}, "", err
	}
	if !found || x.State == StateStopped {
		return Command{}, ContinueNotHost, nil
	}
	if _, _, boss, err := tasks.BossFrontDesk(context.Background(), s.db, profileID, conversationID); err != nil {
		return Command{}, "", err
	} else if boss {
		return Command{}, ContinueBoss, nil
	}
	var pursuing int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM mission_pursuit WHERE session_id = ? AND enabled = 1`, sessionID).Scan(&pursuing); err != nil {
		return Command{}, "", err
	} else if pursuing > 0 {
		return Command{}, ContinuePursuit, nil
	}
	turn, msg := MissionContinuation(sessionID, rev)
	c, err = s.Enqueue(Command{ProfileID: profileID, ConversationID: conversationID, Kind: KindSend, TurnID: turn, Message: msg})
	return c, "", err
}
