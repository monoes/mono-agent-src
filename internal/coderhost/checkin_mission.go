package coderhost

import (
	"database/sql"
	"fmt"
	"sync"

	"github.com/monoes/mono-agent/internal/missionpursuit"
	"github.com/monoes/mono-agent/internal/tasks"
)

// missionFact is the progress of the task session a master's conversation is
// working (a mission), as the check-in digest shows it. Like the rest of the
// digest it is the host's own record: a state word and counts. The session's
// title, goal and every task's text are agent-written and never reach the digest.
type missionFact struct {
	State    string `json:"state"`
	Done     int    `json:"done"`
	Review   int    `json:"review"`
	Total    int    `json:"total"`
	Verified int    `json:"verified"`
	Blocked  int    `json:"blocked"`
	// Child sessions of the mission's tasks (numbers only), from the host's own rows; omitted when zero so a
	// digest taken before they existed still compares equal.
	ChildRun    int `json:"childRun,omitempty"`
	ChildQueued int `json:"childQueued,omitempty"`
	ChildFailed int `json:"childFailed,omitempty"`
	// ChildrenOff: marks exist but the operator's switch is off, so none starts (ChildMarked of them).
	ChildrenOff bool `json:"childrenOff,omitempty"`
	ChildMarked int  `json:"-"`
	// Open is the work a lead can move: tasks not started or in progress, plus tasks handed back to review
	// that nobody has passed and that are not blocked. It is computed from disjoint statuses (a task keeps
	// verified=1 after the operator closes it, so Done and Verified overlap and must not be summed). It is
	// not part of the digest or of the change signal.
	Open int `json:"-"`
	// Held is the work that would be open but waits, directly or through other tasks, on a blocked task
	// (missionpursuit.HeldByBlockedCTE); FirstBlocked is the lowest id of a blocked task. Neither is part of the digest.
	Held         int   `json:"-"`
	FirstBlocked int64 `json:"-"`
	// Pursuing: the person started the mission's pursuit. The pursuit loop is then the only thing that wakes the lead, so
	// open() is false. Not part of the digest.
	Pursuing bool `json:"-"`
	// What the re-evaluation triggers compare (checkin_reeval.go): the OPEN direction sessions with their numbers,
	// the open research sessions, a cursor for each kind (the newest session id seen, so a session created after it
	// is new) and the share of the budget the tree spent. All are numbers from the host's rows, omitted when there are
	// none so that an older digest still compares equal. V says the snapshot has them (an older one has not: its
	// baseline is unknown); Sess is the mission session they were read for.
	V            int       `json:"v,omitempty"`
	Sess         int64     `json:"sess,omitempty"`
	Dirs         []dirFact `json:"dirs,omitempty"`
	DirCur       int64     `json:"dirCur,omitempty"`
	ResearchOpen []int64   `json:"researchOpen,omitempty"`
	ResearchCur  int64     `json:"researchCur,omitempty"`
	OpenCapped   bool      `json:"openCapped,omitempty"` // more than MaxOpenSessions were open: the oldest are not followed
	SpentPct     int       `json:"spentPct,omitempty"`
	// Found at this look by comparing with the last (never stored): re-evaluation reasons, and the changes they are
	// made of.
	Reeval      []string `json:"-"`
	NewDone     int      `json:"-"` // directions that finished since the last look
	NewStopped  int      `json:"-"` // directions that were stopped or failed since the last look
	NewResearch int      `json:"-"` // research sessions that finished since the last look
}

var (
	childrenReadyMu sync.Mutex
	childrenReady   func() bool
)

// SetMissionChildrenReady installs the launcher's answer to "can a child session start": until it says yes,
// marks are stored but neither counted nor announced, since nothing acts on them.
func SetMissionChildrenReady(f func() bool) {
	childrenReadyMu.Lock()
	childrenReady = f
	childrenReadyMu.Unlock()
}

// MissionChildrenReady says whether a marked task can get a session of its own now (false until set).
func MissionChildrenReady() bool {
	childrenReadyMu.Lock()
	f := childrenReady
	childrenReadyMu.Unlock()
	return f != nil && f()
}

// missionOf is the open (draft, running or paused) task session bound to the conversation, or nil. ok is
// false when the read failed (the caller keeps what it had). It is read-only and asks the database only
// for this profile's sessions of this conversation, not for every session of the profile.
func (h *Host) missionOf(profileID, conversationID string) (m *missionFact, ok bool) {
	return h.missionSince(profileID, conversationID, nil)
}

// missionSince is missionOf that also finds what changed in the directions and research since the last look (was).
func (h *Host) missionSince(profileID, conversationID string, was *missionFact) (m *missionFact, ok bool) {
	db := h.Store.db
	var id int64
	var state string
	err := db.QueryRow(`SELECT id, state FROM task_sessions WHERE profile_id = ? AND conversation_id = ? AND archived_at = ''
		AND state IN ('draft','running','paused') AND `+LeadSessionSQL+` ORDER BY id DESC LIMIT 1`, profileID, conversationID).Scan(&id, &state)
	if err == sql.ErrNoRows {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	rows, err := db.Query(missionpursuit.HeldByBlockedCTE+`SELECT status, blocked, verified, `+missionpursuit.HeldByBlockedCol+`, COUNT(*)
		FROM tasks WHERE session_id = ? AND status <> 'archived' AND kind <> 'epic' GROUP BY 1, 2, 3, 4`, id, id)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	f := &missionFact{State: state}
	if on, err := h.sessionPursuing(id); err != nil {
		return nil, false
	} else {
		f.Pursuing = on
	}
	for rows.Next() {
		var st string
		var blocked, verified, held, n int
		if err := rows.Scan(&st, &blocked, &verified, &held, &n); err != nil {
			return nil, false
		}
		f.Total += n
		if blocked == 1 {
			f.Blocked += n
		}
		if verified == 1 {
			f.Verified += n
		}
		open := false
		switch tasks.Status(st) {
		case tasks.StatusDone:
			f.Done += n
		case tasks.StatusReview:
			f.Review += n
			open = verified == 0 && blocked == 0 // handed back, nobody has passed it yet
		case tasks.StatusInbox, tasks.StatusReady, tasks.StatusInProgress:
			open = blocked == 0
		}
		switch {
		case open && held != 0:
			f.Held += n // it waits on a blocked task: nothing the lead does starts it
		case open:
			f.Open += n
		}
	}
	if rows.Err() != nil {
		return nil, false
	}
	if f.Blocked > 0 {
		if err := db.QueryRow(`SELECT COALESCE(MIN(id), 0) FROM tasks WHERE session_id = ? AND blocked = 1 AND status NOT IN ('done', 'archived') AND kind <> 'epic'`,
			id).Scan(&f.FirstBlocked); err != nil {
			return nil, false
		}
	}
	cc, err := h.Store.ChildCounts(profileID, id)
	if err != nil {
		return nil, false
	}
	f.ChildRun, f.ChildQueued, f.ChildFailed = cc.Live, cc.Queued, cc.Failed
	if err = h.fillDirections(f, id, was); err != nil {
		return nil, false
	}
	if on, err := h.Store.MissionChildrenEnabled(); err != nil {
		return nil, false
	} else if !on {
		f.ChildrenOff, f.ChildMarked = cc.Queued > 0, cc.Queued
		f.ChildQueued = 0 // the operator's switch is off: a mark is stored and starts nothing
	}
	if !MissionChildrenReady() {
		f.ChildQueued = 0 // nothing starts while the launcher cannot bind a child: a mark is not a queued session
	}
	return f, true
}

// missionLine is the digest's line for a mission: numbers and a state word only.
func missionLine(m *missionFact) string {
	if m == nil {
		return ""
	}
	kids := ""
	if m.ChildrenOff {
		kids = fmt.Sprintf(" Task child sessions: off (operator setting), %d marked task(s) run in your turn.", m.ChildMarked)
	}
	if m.ChildRun+m.ChildQueued+m.ChildFailed > 0 {
		kids = fmt.Sprintf(" Task child sessions: %d running, %d queued, %d failed.", m.ChildRun, m.ChildQueued, m.ChildFailed)
	}
	return fmt.Sprintf("Mission (your task session): %s; %d of %d task(s) done, %d in review, %d verified, %d blocked.%s Closing tasks and approving a plan stay the operator's.\n",
		m.State, m.Done, m.Total, m.Review, m.Verified, m.Blocked, kids) + waitingLine(m) + reevalLine(m.Reeval)
}

// waitingLine says in plain words why nothing is open for the lead, from the host's own counts and state; "" when work is
// open, the pursuit loop speaks for the mission, or there is no plan yet.
func waitingLine(m *missionFact) string {
	if m.Pursuing {
		return ""
	}
	switch {
	case m.State == string(tasks.SessionDraft):
		return "Waiting: the plan is not approved yet; only the operator approves it.\n"
	case m.State == string(tasks.SessionPaused):
		return "Waiting: the mission is paused; only the operator resumes it.\n"
	case m.State != string(tasks.SessionRunning) || m.Open > 0 || m.Total == 0:
		return ""
	case m.Blocked > 0 && m.FirstBlocked > 0:
		return fmt.Sprintf("Waiting for the person: task #%d is blocked (%d blocked task(s) wait for the operator, %d task(s) wait on them). "+
			"You may propose to drop or replace a blocked task (mission_task_drop_propose); only the person approves it.\n", m.FirstBlocked, m.Blocked, m.Held)
	case m.Blocked > 0:
		return fmt.Sprintf("Waiting: nothing is open for you; %d blocked task(s) wait for the operator.\n", m.Blocked)
	}
	return "Waiting: nothing is open for you; the mission waits for the operator's close (mission_finish proposes it).\n"
}

// open says whether a running mission still has work the lead can move (see missionFact.Open). A blocked task
// waits for the operator and a verified one for the operator's close: nothing a lead does hastens either.
func (m *missionFact) open() bool {
	return m != nil && !m.Pursuing && m.State == string(tasks.SessionRunning) && m.Open > 0
}

// movedSince says whether the mission moved forward since the look was: more tasks done, verified, or handed back to
// review (done and review together, so a task closing from review is no step back). A first look (was nil) is not.
func (m *missionFact) movedSince(was *missionFact) bool {
	if m == nil || was == nil {
		return false
	}
	return m.Done > was.Done || m.Verified > was.Verified || m.Done+m.Review > was.Done+was.Review
}

// lastTurnCompleted says whether the session's newest turn completed (not failed, interrupted or cancelled).
func (h *Host) lastTurnCompleted(m Session) bool {
	_, status := h.Store.LastTurn(m.ProfileID, m.ConversationID)
	return status == "completed"
}

// turnFits says whether the budget lets the session's next turn start: a turn it would refuse (or a budget that does
// not read) is not queued early.
func (h *Host) turnFits(m Session) bool {
	_, _, err := h.Store.TurnCap(m.ProfileID, m.ConversationID)
	return err == nil
}

// leadWithOpenWork is the rule that lets a session without children be checked in on: its
// conversation is bound to a RUNNING task session (not draft, not paused) that has open work. A draft
// session waits for the person's plan approval and a paused one for the person to resume it; neither is
// woken. A failed read is "no": nothing is queued on a guess.
func (h *Host) leadWithOpenWork(profileID, conversationID string) bool {
	m, ok := h.missionOf(profileID, conversationID)
	return ok && m.open()
}

// liveChildren counts the host-made children of a session that are not stopped, as the check-in pass sees them.
func (h *Host) liveChildren(profileID, conversationID string) (int, error) {
	rows, err := h.Store.db.Query(`SELECT conversation_id FROM coder_sessions WHERE profile_id = ? AND parent_conversation_id = ? AND state <> ?`,
		profileID, conversationID, string(StateStopped))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		if hostID.MatchString(id) {
			n++
		}
	}
	return n, rows.Err()
}

// checkinTargetStillValid is the one rule for who may be checked in on, used when a check-in is looked at,
// when it is about to be queued and when it is about to run. It returns why not, or "". The session
// must be unattended and not a child; with live children it must be a master; with none (a lead) its
// conversation must be bound to a RUNNING task session with open work. Either way its mission must have budget
// left (wrapUpKept).
func (h *Host) checkinTargetStillValid(x Session, liveChildren int) string {
	switch {
	case h.conversationPursuing(x.ProfileID, x.ConversationID):
		return "the session's mission is in pursuit: the pursuit loop wakes it, not a check-in"
	case !x.Unattended:
		return "the session is no longer an unattended master"
	case x.Role == "child":
		return "the session is no longer an unattended master"
	case liveChildren > 0:
		if x.Role != "master" {
			return "the session is no longer an unattended master"
		}
	case !h.leadWithOpenWork(x.ProfileID, x.ConversationID):
		return "the session has no running mission with open work"
	}
	return h.wrapUpKept(x.ProfileID, x.ConversationID)
}
