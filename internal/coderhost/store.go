// Package coderhost is the persistent side of coder sessions: the state of a
// coder conversation and the commands waiting for it live in the database, and
// the host process (`coder host run`) carries them out, so a session outlives
// the app and the terminal that sent to it. This package holds the store and
// the host loop; starting a turn process is the Launcher's job.
package coderhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/dbconn"
	"github.com/monoes/mono-agent/internal/procbind"
)

// State is where a session stands. A paused session starts no new turn; one
// that was paused while a turn ran keeps that turn (TurnPID is set) until it ends.
type State string

const (
	StateIdle        State = "idle"
	StateRunning     State = "running"
	StateWaitingUser State = "waiting_user"
	StatePaused      State = "paused"
	StateStopped     State = "stopped"
)

// Kind is what a command asks the host to do.
type Kind string

const (
	KindSend   Kind = "send"
	KindStop   Kind = "stop"
	KindPause  Kind = "pause"
	KindResume Kind = "resume"
)

// Command statuses.
const (
	CmdPending = "pending"
	CmdDone    = "done"
	CmdFailed  = "failed"
)

// Bounds on what one caller can queue.
const (
	MaxMessageBytes   = 256 << 10
	MaxPendingPerChat = 50
	// MaxPendingMaster is how many master-made sends may wait for one child; the rest of
	// MaxPendingPerChat stays for a person's.
	MaxPendingMaster = 5
	// MaxPendingMasterStops is how many stops masters may have waiting for one child.
	MaxPendingMasterStops = 2
	// MaxPendingAskNotes is how many ask-channel notes (a question to a lead, a lead's reply) may wait for one chat.
	MaxPendingAskNotes = 10
	// AskPersonReserve is how many of a chat's MaxPendingPerChat send slots the ask channel never takes.
	AskPersonReserve = 10
	MaxAttachments   = 10
	pendingBatch     = 200
	// MaxSendAge is how long a queued send stays valid.
	MaxSendAge = 6 * time.Hour
	// MaxCheckinAge is how long a check-in the host queued for itself stays valid: its digest is a
	// picture of a moment, so one that waited longer is dropped and the next pass takes a new one.
	MaxCheckinAge      = 15 * time.Minute
	timeLayout         = time.RFC3339Nano
	maxTurnIDLen       = 128
	maxConversationLen = 128
)

// ErrQueueFull is returned by Enqueue when a conversation already has
// MaxPendingPerChat commands waiting.
var ErrQueueFull = errors.New("coder host: too many commands are already waiting for this conversation")

// Command is one request to the host.
type Command struct {
	ID             int64    `json:"id"`
	ProfileID      string   `json:"profileId"`
	ConversationID string   `json:"conversationId"`
	Kind           Kind     `json:"kind"`
	TurnID         string   `json:"turnId,omitempty"`
	Message        string   `json:"message,omitempty"`
	Attachments    []string `json:"attachments,omitempty"`
	Status         string   `json:"status"`
	Error          string   `json:"error,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	// WantsMission says the person asked for this send to run as a mission. It is a
	// marker, never a confirmation: it only makes a missing or expired confirmation
	// record fail the command instead of running it as a plain turn.
	WantsMission bool `json:"wantsMission,omitempty"`
	// Issuer is the master (conversation id) that queued the command; "" for a person or the
	// host. The host runs such a command only while the target is still a child of the issuer.
	Issuer string `json:"issuer,omitempty"`
	// person says the command was built on a person-gated path of this package (see person_proof.go). Unexported, so no
	// other package can set it; enqueueOn refuses the person turn-id prefixes without it.
	person bool
	// pursuit says the command was built by the pursuit loop's own queue functions (EnqueueWithPursuit, EnqueueWithAccept). Unexported, so no
	// other package can set it; enqueueOn refuses a pursuit- turn id without it: a wake-up is the host's, never a caller's.
	pursuit bool
}

// Session is a coder conversation as the host tracks it.
type Session struct {
	ProfileID      string `json:"profileId"`
	ConversationID string `json:"conversationId"`
	State          State  `json:"state"`
	Role           string `json:"role"`
	Parent         string `json:"parentConversationId,omitempty"`
	Unattended     bool   `json:"unattended"`
	TurnID         string `json:"turnId,omitempty"`
	TurnPID        int    `json:"turnPid,omitempty"`
	TurnStamp      string `json:"-"`
	// TurnBound says the recorded process was started with peer-credential binding (migration 152). It is set together with the pid
	// by RecordTurnProcess, before the token exists, and tells recovery to stop the process instead of adopting it.
	TurnBound bool   `json:"-"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// Store is the coder_sessions and coder_session_commands tables.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// binder, when set, has its live entries ended after a session-token revocation commits (revoke_v2.go).
	binder *procbind.Binder
	// depthPolicy widens the depth limit for charter trees only (SetDepthPolicy); nil: MaxSessionDepth.
	depthPolicy DepthPolicy
	// livePolicy can only lower the live-session limit of a charter tree (SetLivePolicy); nil: MaxLiveSessionsPerTree.
	livePolicy LivePolicy
	// doomsday routes a boss's typed operations (SetDoomsdayRoute); nil: the mode is off and nothing changes.
	doomsday *DoomsdayRoute
	// dispatch gives the store's own dispatches (spawn, token mint) a ticket (SetDispatchGate); nil: no ticket.
	dispatch DispatchGate
	// v2 verifies session tokens of the v2 family (verify_v2.go); nil: v2 secrets are denied.
	v2 *procbind.V2Check
	// reopenCursor is the last question ReopenFailedAnswers looked at (updated with sync/atomic); the next pass starts after it,
	// so rows that keep failing take turns with the rows behind them.
	reopenCursor int64
	// afterPolicyRead lets a test act between SetPolicy's read and its write.
	afterPolicyRead func()
	// beforeReserveTx lets a test act between Reserve's checks and the transaction that reserves.
	beforeReserveTx func()
	// afterReserveReads runs inside Reserve's transaction, after its reads and before the reserving statement.
	afterReserveReads func()
	// afterCarve runs inside Reserve's and GrantBudget's transaction after the statement that took the carve or the
	// raise and before the check of the whole tree (tests only).
	afterCarve func(tx querier)
	// afterSpawnSessionCreated runs in SpawnSession between the task session's creation and the ledger write (tests only: a crash there).
	afterSpawnSessionCreated func()
	// afterSweepRead runs in SweepSpawnIntents between its read of the due intents and its claims (tests only).
	afterSweepRead func()
	// beforeSweepDelete runs in endSpawn between its checks and the guarded delete transaction (tests only).
	beforeSweepDelete func()
	// afterChildCreated runs in SpawnForTask once the child's conversation exists, before its budget is carved.
	afterChildCreated func()
	// beforeCleanupDelete runs in abandonSpawn right before the conversation's delete (tests only).
	beforeCleanupDelete func()
	// afterCleanupDelete runs in abandonSpawn right after it (tests only).
	afterCleanupDelete func()
	// afterStaleSelect runs in ResetStaleSpawning after it chose the stale reservations and before it expires them.
	afterStaleSelect func()
	// betweenCascadeCheckAndResume lets a test act between the pass's pausedByCascade check and its resume.
	betweenCascadeCheckAndResume func()
	// afterAskInsert runs in AskAncestor right after the ask row is written, before its person item or lead command
	// (tests only: an error is a crash there; nothing is compensated).
	afterAskInsert func() error
	// beforeAskReplyTx runs in ReplyAsk after its checks of the ask, before the reply is committed (tests only).
	beforeAskReplyTx func()
	// afterAnswerBeforeReply runs when an answer has been written and its reply command is not (tests only: an error is a crash there).
	afterAnswerBeforeReply func() error
	// onSpent sees the handle every Spent read goes through.
	onSpent func(q querier)
}

// NewStore wraps an open, migrated database.
func NewStore(db *sql.DB) *Store {
	s := &Store{db: db, now: time.Now, depthPolicy: defaultDepthPolicy(db), livePolicy: defaultLivePolicy(db)}
	if procbind.IssuanceOn() { // the only place a verifier is installed outside a test: v2 secrets are denied until issuance is on
		s.v2 = &procbind.V2Check{DB: db}
	}
	return s
}

func (s *Store) stamp() string { return s.now().UTC().Format(timeLayout) }

// Enqueue validates and queues a command. The host carries it out when the
// session allows it; a send to a busy or paused session waits.
func (s *Store) Enqueue(c Command) (Command, error) { return s.enqueueOn(s.db, c) }

// enqueueOn is Enqueue on a handle: a transaction of the caller's, so a command and the state change that
// goes with it commit together (the ask channel), or the store's own handle.
func (s *Store) enqueueOn(x querier, c Command) (Command, error) {
	switch c.Kind {
	case KindSend:
		if c.Message == "" {
			return c, errors.New("coder host: a send needs a message")
		}
		if len(c.Message) > MaxMessageBytes {
			return c, fmt.Errorf("coder host: the message is %d bytes; the limit is %d", len(c.Message), MaxMessageBytes)
		}
		if c.TurnID == "" || len(c.TurnID) > maxTurnIDLen {
			return c, errors.New("coder host: a send needs a turn id of at most 128 characters")
		}
		if len(c.Attachments) > MaxAttachments {
			return c, fmt.Errorf("coder host: at most %d attachments", MaxAttachments)
		}
	case KindStop, KindPause, KindResume:
	default:
		return c, fmt.Errorf("coder host: unknown command %q", c.Kind)
	}
	if c.ProfileID == "" || c.ConversationID == "" || len(c.ConversationID) > maxConversationLen {
		return c, errors.New("coder host: a command needs a profile and a conversation")
	}
	att, err := json.Marshal(append([]string{}, c.Attachments...))
	if err != nil {
		return c, err
	}
	// Sends and control commands are capped apart: a chat full of queued sends
	// must still take the stop or resume that would get it moving.
	var waiting int
	if err := x.QueryRow(`SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending' AND (kind = 'send') = ?`,
		c.ProfileID, c.ConversationID, c.Kind == KindSend).Scan(&waiting); err != nil {
		return c, err
	}
	if waiting >= MaxPendingPerChat {
		return c, ErrQueueFull
	}
	// Issuer is the authority for "a master made this", not the turn id: an issuer-tagged send can never
	// be a mission, and a master- turn id is the master tools' alone (a caller with no issuer cannot use it).
	if c.Issuer == "" && strings.HasPrefix(c.TurnID, MasterTurnPrefix) {
		return c, errors.New("coder host: turn ids starting with " + MasterTurnPrefix + " belong to the master tools")
	}
	if c.Kind == KindSend && strings.HasPrefix(c.TurnID, PursuitTurnPrefix) && !c.pursuit {
		return c, errors.New("coder host: turn ids starting with " + PursuitTurnPrefix + " belong to the pursuit loop's wake-ups")
	}
	if reservedPersonTurn(c.TurnID) && !c.person {
		return c, errors.New("coder host: turn ids starting with answer-p- or ask-p- belong to the person's own answers")
	}
	if c.WantsMission && (c.Kind != KindSend || HostMade(c.TurnID) || c.Issuer != "") {
		return c, errors.New("coder host: only a person's send can ask for a mission")
	}
	mark := 0
	if c.WantsMission {
		mark = 1
	}
	now := s.stamp()
	// Everything a master queues for a child (sends, pause, resume; not stop, which always has room) shares MaxPendingMaster
	// slots, taken by the INSERT itself so concurrent callers cannot pass the cap together; the rest
	// of MaxPendingPerChat stays for a person's.
	// A master's stops are few: one pending stop per issuer (a repeat is a no-op) and at most
	// MaxPendingMasterStops for a child, so a master cannot fill the person's slots; taken by the INSERT itself.
	masterStop := c.Kind == KindStop && c.Issuer != ""
	masterMade := (c.Issuer != "" && c.Kind != KindStop) || (c.Kind == KindSend && strings.HasPrefix(c.TurnID, MasterTurnPrefix))
	// A note the ask channel queues for an agent (a question to an ancestor lead, a lead's reply) is held to
	// MaxPendingAskNotes waiting in the chat, and never takes the last AskPersonReserve slots of its sends:
	// closing or expiring an ask frees the ask's slot, not the command's, so the cap counts the commands.
	askNote := c.Kind == KindSend && c.Issuer == "" && askGated(c.TurnID)
	res, err := x.Exec(`INSERT INTO coder_session_commands (profile_id, conversation_id, kind, turn_id, message, attachments, status, wants_mission, created_at, updated_at, issuer)
		SELECT ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?
		WHERE (? = 0 OR ((SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending'
			AND kind = 'send' AND issuer = '' AND substr(turn_id, 1, 6) IN ('ask-q-', 'ask-r-')) < ?
			AND (SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending' AND kind = 'send') < ?))
		AND (? = 0 OR (SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending'
			AND ((issuer != '' AND kind != 'stop') OR (kind = 'send' AND substr(turn_id, 1, ?) = ?))) < ?)
		AND (? = 0 OR (
			NOT EXISTS (SELECT 1 FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND kind = 'stop' AND status = 'pending' AND issuer = ?)
			AND (SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND kind = 'stop' AND status = 'pending' AND issuer != '') < ?))`,
		c.ProfileID, c.ConversationID, string(c.Kind), c.TurnID, c.Message, string(att), mark, now, now, c.Issuer,
		boolInt(askNote), c.ProfileID, c.ConversationID, MaxPendingAskNotes, c.ProfileID, c.ConversationID, MaxPendingPerChat-AskPersonReserve,
		boolInt(masterMade), c.ProfileID, c.ConversationID, len(MasterTurnPrefix), MasterTurnPrefix, MaxPendingMaster,
		boolInt(masterStop), c.ProfileID, c.ConversationID, c.Issuer, c.ProfileID, c.ConversationID, MaxPendingMasterStops)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if masterStop { // one pending stop from the same issuer makes a new one a no-op
			var id int64
			if x.QueryRow(`SELECT id FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND kind = 'stop' AND status = 'pending' AND issuer = ? ORDER BY id LIMIT 1`,
				c.ProfileID, c.ConversationID, c.Issuer).Scan(&id) == nil {
				if got, ok, err := getCommandOn(x, id); err == nil && ok {
					return got, nil
				}
			}
		}
		return c, ErrQueueFull
	}
	c.ID, _ = res.LastInsertId()
	c.Status, c.CreatedAt, c.UpdatedAt = CmdPending, now, now
	return c, nil
}

// Pending returns the commands still waiting, in the order they were queued.
// Sends to a chat that is paused or has a turn are left out, so a pile of
// blocked sends cannot push a later resume or stop (or another chat's send) out
// of the window; they are picked up on a later pass, once the chat is free.
func (s *Store) Pending() ([]Command, error) { return s.pendingWhere("", nil) }

// pendingWhere is Pending narrowed by extra (a SQL condition on c, or "") and its args.
func (s *Store) pendingWhere(extra string, args []any) ([]Command, error) {
	rows, err := s.db.Query(`SELECT id, profile_id, conversation_id, kind, turn_id, message, attachments, status, error, wants_mission, created_at, updated_at, issuer
		FROM coder_session_commands c WHERE status = 'pending'
		AND (kind != 'send' OR NOT EXISTS (SELECT 1 FROM coder_sessions s
			WHERE s.profile_id = c.profile_id AND s.conversation_id = c.conversation_id AND (s.state = 'paused' OR s.turn_pid > 0 OR s.turn_id != '')))`+extra+`
		ORDER BY id LIMIT ?`, append(args, pendingBatch)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Command
	for rows.Next() {
		var c Command
		var kind, att string
		if err := rows.Scan(&c.ID, &c.ProfileID, &c.ConversationID, &kind, &c.TurnID, &c.Message, &att, &c.Status, &c.Error, &c.WantsMission, &c.CreatedAt, &c.UpdatedAt, &c.Issuer); err != nil {
			return nil, err
		}
		c.Kind = Kind(kind)
		_ = json.Unmarshal([]byte(att), &c.Attachments)
		c.readMark()
		out = append(out, c)
	}
	return out, rows.Err()
}

// CancelPendingSends fails the sends still waiting for a chat that were queued
// before command beforeID (a stop), so a stopped session does not start the
// next queued turn. It returns how many it cancelled.
func (s *Store) CancelPendingSends(profileID, conversationID string, beforeID int64, reason string) (int, error) {
	ids := s.pendingMissionIDs(`profile_id = ? AND conversation_id = ? AND id < ?`, profileID, conversationID, beforeID)
	res, err := s.db.Exec(`UPDATE coder_session_commands SET status = 'failed', error = ?, updated_at = ?
		WHERE profile_id = ? AND conversation_id = ? AND kind = 'send' AND status = 'pending' AND id < ?`,
		reason, s.stamp(), profileID, conversationID, beforeID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	s.revokeCommands(ids)
	return int(n), nil
}

// CancelChildMasterSends fails the master-made sends still waiting for the children of a master
// (it was stopped), with the reason.
func (s *Store) CancelChildMasterSends(profileID, master, reason string) error {
	_, err := s.db.Exec(`UPDATE coder_session_commands SET status = 'failed', error = ?, updated_at = ?
		WHERE profile_id = ? AND kind = 'send' AND status = 'pending' AND issuer = ?`,
		reason, s.stamp(), profileID, master)
	return err
}

// expiredMarker is the error of a send that waited too long. A send the max_concurrent cap
// holds can expire like any other; ReopenFailedAnswers does not count that against an answer.
const expiredMarker = "expired before the host could run it"

// ExpireSends fails the sends that have waited longer than MaxSendAge, so a
// message queued while no host ran does not start a full-access turn days later.
func (s *Store) ExpireSends() error { return s.ExpireSendsExcept(nil) }

// ExpireSendsExcept is ExpireSends that spares a master's send (issuer set) to a chat of busy past MaxCheckinAge:
// that chat's own turn is running, so the send is waiting for work that is legitimately going on, not abandoned. A turn may run for an hour; a send that waited behind it is still
// held to MaxSendAge, and to every check it passes when it runs (the master alive and above the child, the
// host-made turn limits, the caps). Each busy pair is (profile, conversation).
func (s *Store) ExpireSendsExcept(busy [][2]string) error {
	ids := s.pendingMissionIDs(tsLapsed("created_at", s.now().Add(-MaxSendAge)))
	issued := `issuer != '' AND ` + tsLapsed("created_at", s.now().Add(-MaxCheckinAge))
	args := []any{s.stamp()}
	for _, p := range busy {
		issued += ` AND NOT (profile_id = ? AND conversation_id = ?)`
		args = append(args, p[0], p[1])
	}
	_, err := s.db.Exec(`UPDATE coder_session_commands SET status = 'failed', error = '`+expiredMarker+`', updated_at = ?
		WHERE kind = 'send' AND status = 'pending' AND (`+tsLapsed("created_at", s.now().Add(-MaxSendAge))+` OR (substr(turn_id, 1, 8) IN ('checkin-', 'pursuit-') AND `+tsLapsed("created_at", s.now().Add(-MaxCheckinAge))+`) OR (`+issued+`))`,
		args...)
	s.revokeCommands(ids)
	return err
}

// GetCommand returns one command.
func (s *Store) GetCommand(id int64) (Command, bool, error) { return getCommandOn(s.db, id) }

// getCommandOn is GetCommand on a handle: the caller's transaction, or the store's own.
func getCommandOn(x querier, id int64) (Command, bool, error) {
	rows, err := x.Query(`SELECT id, profile_id, conversation_id, kind, turn_id, message, attachments, status, error, wants_mission, created_at, updated_at, issuer
		FROM coder_session_commands WHERE id = ?`, id)
	if err != nil {
		return Command{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Command{}, false, rows.Err()
	}
	var c Command
	var kind, att string
	if err := rows.Scan(&c.ID, &c.ProfileID, &c.ConversationID, &kind, &c.TurnID, &c.Message, &att, &c.Status, &c.Error, &c.WantsMission, &c.CreatedAt, &c.UpdatedAt, &c.Issuer); err != nil {
		return Command{}, false, err
	}
	c.Kind = Kind(kind)
	_ = json.Unmarshal([]byte(att), &c.Attachments)
	c.readMark()
	return c, true, nil
}

// SetCommand records how a command ended.
func (s *Store) SetCommand(id int64, status, errText string) error {
	_, err := s.db.Exec(`UPDATE coder_session_commands SET status = ?, error = ?, updated_at = ? WHERE id = ?`, status, errText, s.stamp(), id)
	return err
}

// setCommandIfPending ends a command only while it is still pending (a compare-and-set), and
// says whether it did: a command another process already ended keeps its status.
func (s *Store) setCommandIfPending(id int64, status, errText string) (bool, error) {
	res, err := s.db.Exec(`UPDATE coder_session_commands SET status = ?, error = ?, updated_at = ? WHERE id = ? AND status = 'pending'`, status, errText, s.stamp(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

const sessionCols = `profile_id, conversation_id, state, role, parent_conversation_id, unattended, turn_id, turn_pid, turn_stamp, turn_bound, created_at, updated_at`

func scanSession(sc interface{ Scan(...any) error }) (Session, error) {
	var x Session
	var state string
	var un, bound int
	err := sc.Scan(&x.ProfileID, &x.ConversationID, &state, &x.Role, &x.Parent, &un, &x.TurnID, &x.TurnPID, &x.TurnStamp, &bound, &x.CreatedAt, &x.UpdatedAt)
	x.State, x.Unattended, x.TurnBound = State(state), un != 0, bound != 0
	return x, err
}

// GetSession returns a session; ok is false when the host has none yet.
func (s *Store) GetSession(profileID, conversationID string) (Session, bool, error) {
	x, err := scanSession(s.db.QueryRow(`SELECT `+sessionCols+` FROM coder_sessions WHERE profile_id = ? AND conversation_id = ?`, profileID, conversationID))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	return x, err == nil, err
}

// EnsureSession returns the session, creating an idle one first.
func (s *Store) EnsureSession(profileID, conversationID string) (Session, error) {
	now := s.stamp()
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO coder_sessions (profile_id, conversation_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		profileID, conversationID, now, now); err != nil {
		return Session{}, err
	}
	x, _, err := s.GetSession(profileID, conversationID)
	return x, err
}

// ensureSessionOn is EnsureSession's insert on a connection that is inside a transaction (a *sql.Conn, or the task store's
// transaction that binds a run's boss).
func ensureSessionOn(ctx context.Context, conn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, profileID, conversationID, now string) error {
	_, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO coder_sessions (profile_id, conversation_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		profileID, conversationID, now, now)
	return err
}

// ConversationExists says whether the conversation a command or session names is still there.
func (s *Store) ConversationExists(profileID, conversationID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM ai_chat_conversations WHERE id = ? AND profile_id = ?`, conversationID, profileID).Scan(&n)
	return n > 0, err
}

// SweepOrphans removes the sessions and waiting commands whose conversation is gone. Deleting a
// conversation does this itself, in its transaction; this catches a row the host re-created from
// a command it had read just before the delete. It returns how many rows it removed.
func (s *Store) SweepOrphans() (int, error) {
	total := 0
	// The records of the mission sends that go are revoked once they are gone.
	defer s.revokeCommands(s.pendingMissionIDs(`NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_commands.conversation_id AND c.profile_id = coder_session_commands.profile_id)`))
	n, err := s.sweepOrphanTokens()
	if err != nil {
		return total, err
	}
	total += n
	for _, q := range []string{
		`DELETE FROM coder_session_commands WHERE status = 'pending' AND NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_commands.conversation_id AND c.profile_id = coder_session_commands.profile_id)`,
		`DELETE FROM coder_sessions WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_sessions.conversation_id AND c.profile_id = coder_sessions.profile_id)`,
		`DELETE FROM coder_session_decisions WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_decisions.conversation_id AND c.profile_id = coder_session_decisions.profile_id)`,
		`DELETE FROM coder_session_questions WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_questions.conversation_id AND c.profile_id = coder_session_questions.profile_id)`,
		`DELETE FROM coder_session_person_items WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_person_items.conversation_id AND c.profile_id = coder_session_person_items.profile_id)`,
		`DELETE FROM coder_session_turn_caps WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_turn_caps.conversation_id AND c.profile_id = coder_session_turn_caps.profile_id)`,
		`DELETE FROM coder_session_host_turns WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_host_turns.conversation_id AND c.profile_id = coder_session_host_turns.profile_id)`,
		`DELETE FROM coder_session_spawns WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_session_spawns.parent AND c.profile_id = coder_session_spawns.profile_id)`,
		`UPDATE coder_mission_children SET state = 'gone', end_reason = 'deleted', ended_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE state IN ('spawning', 'spawned') AND child_conversation_id <> '' AND NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_mission_children.child_conversation_id AND c.profile_id = coder_mission_children.profile_id)`,
		`DELETE FROM coder_mission_events WHERE session_id IN (SELECT p.session_id FROM coder_mission_policy p WHERE p.profile_id = coder_mission_events.profile_id AND NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = p.lead_conversation_id AND c.profile_id = p.profile_id))`,
		`DELETE FROM coder_mission_children WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_mission_children.lead_conversation_id AND c.profile_id = coder_mission_children.profile_id)`,
		`DELETE FROM coder_mission_policy WHERE NOT EXISTS (SELECT 1 FROM ai_chat_conversations c WHERE c.id = coder_mission_policy.lead_conversation_id AND c.profile_id = coder_mission_policy.profile_id)`,
		// A child whose master is gone (the delete demotes them in its own transaction; this catches what an older build or a hand edit left) is a solo session, as that delete makes it.
		// It runs after the mission rows of a deleted lead are removed, and it leaves a child that a live mission row still names: that child keeps running as a mission child and its carve keeps holding the mission's budget.
		`UPDATE coder_sessions SET role = 'solo', parent_conversation_id = '' WHERE role = 'child' AND NOT EXISTS (SELECT 1 FROM coder_sessions m WHERE m.profile_id = coder_sessions.profile_id AND m.conversation_id = coder_sessions.parent_conversation_id)
			AND NOT EXISTS (SELECT 1 FROM coder_mission_children k WHERE k.profile_id = coder_sessions.profile_id AND k.state IN ('spawning', 'spawned') AND (k.child_conversation_id = coder_sessions.conversation_id OR k.pending_conversation_id = coder_sessions.conversation_id))`,
	} {
		res, err := s.db.Exec(q)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
	}
	return total, nil
}

// RecordTurnProcess makes the identity of a turn's process durable on the session: the launcher calls it as soon as the process
// exists, so a host that restarts before the start has finished still finds the pid and the start stamp (and adopts or stops the
// process) instead of settling the session beside it. It writes only for the session's CURRENT turn and only once: a newer turn's
// row is never touched, and a repeat of the same record is a no-op.
func (s *Store) RecordTurnProcess(profileID, conversationID, turnID string, pid int, stamp string, bound bool) error {
	if pid <= 1 {
		return fmt.Errorf("coder host: %d is not a turn's pid", pid)
	}
	b := 0
	if bound {
		b = 1
	}
	res, err := s.db.Exec(`UPDATE coder_sessions SET turn_pid = ?, turn_stamp = ?, turn_bound = ?, updated_at = ?
		WHERE profile_id = ? AND conversation_id = ? AND turn_id = ? AND turn_pid = 0`, pid, stamp, b, s.stamp(), profileID, conversationID, turnID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	cur, ok, err := s.GetSession(profileID, conversationID)
	if err != nil {
		return err
	}
	if ok && cur.TurnID == turnID && cur.TurnPID == pid && cur.TurnStamp == stamp && cur.TurnBound == bound {
		return nil // already recorded
	}
	return fmt.Errorf("coder host: the session of %s no longer names turn %s without a process", conversationID, turnID)
}

// SaveSession writes a session's state and current turn.
func (s *Store) SaveSession(x Session) error {
	if x.TurnPID < 0 || x.TurnPID == 1 {
		return fmt.Errorf("coder host: %d is not a turn's pid", x.TurnPID)
	}
	bound := 0
	if x.TurnBound {
		bound = 1
	}
	_, err := s.db.Exec(`UPDATE coder_sessions SET state = ?, turn_id = ?, turn_pid = ?, turn_stamp = ?, turn_bound = ?, updated_at = ? WHERE profile_id = ? AND conversation_id = ?`,
		string(x.State), x.TurnID, x.TurnPID, x.TurnStamp, bound, s.stamp(), x.ProfileID, x.ConversationID)
	return err
}

// StopIfIdle marks a session stopped only if, at the moment of the write, it is idle, names no turn, records no turn process and has no
// command pending: one statement, so a command that arrives between a caller's look and this write keeps the
// session as it is. It says whether the session was stopped.
func (s *Store) StopIfIdle(profileID, conversationID string) (bool, error) {
	res, err := s.db.Exec(`UPDATE coder_sessions SET state = ?, updated_at = ?
		WHERE profile_id = ? AND conversation_id = ? AND state = ? AND turn_id = '' AND turn_pid = 0
		AND NOT EXISTS (SELECT 1 FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending')`,
		string(StateStopped), s.stamp(), profileID, conversationID, string(StateIdle), profileID, conversationID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListSessions returns the sessions of a profile ("" for all), most recently
// changed first.
func (s *Store) ListSessions(profileID string) ([]Session, error) {
	q, args := `SELECT `+sessionCols+` FROM coder_sessions`, []any{}
	if profileID != "" {
		q, args = q+` WHERE profile_id = ?`, append(args, profileID)
	}
	rows, err := s.db.Query(q+` ORDER BY updated_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ConversationInfo is a conversation's folder and access level as the coder
// conversation row has them. ok is false when there is no such conversation. An
// access the row does not carry is read from its mode: a coder conversation
// without one is the full level.
func (s *Store) ConversationInfo(profileID, conversationID string) (cwd, access string, ok bool, err error) {
	var mode string
	e := s.db.QueryRow(`SELECT cwd, access, mode FROM ai_chat_conversations WHERE id = ? AND profile_id = ?`, conversationID, profileID).Scan(&cwd, &access, &mode)
	if errors.Is(e, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if e != nil {
		return "", "", false, e
	}
	switch access {
	case "scoped", "coding", "workspace", "full":
	default:
		access = "scoped"
		if mode == "coder" {
			access = "full"
		}
	}
	return cwd, access, true, nil
}

// ConversationTitle is the name the person gave the conversation, "" when it has none.
func (s *Store) ConversationTitle(profileID, conversationID string) (string, error) {
	var t string
	err := s.db.QueryRow(`SELECT title FROM ai_chat_conversations WHERE id = ? AND profile_id = ?`, conversationID, profileID).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return t, err
}

// SetRole links a session into the master/child structure: "solo" (no links),
// "master" (may have children) or "child" of a master. It refuses what the design
// forbids: a child needs a master of the same profile that allows children, a
// master has no parent, no session is its own parent, the master's max_children
// holds, and a session that has children (stopped ones count) cannot become
// something else. The reasons come from reading first; the change itself is one
// statement that re-checks the rules, so two callers cannot both slip through.
func (s *Store) SetRole(profileID, conversationID, role, parent string) error {
	if _, err := s.EnsureSession(profileID, conversationID); err != nil {
		return err
	}
	var children int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM coder_sessions WHERE profile_id = ? AND parent_conversation_id = ?`, profileID, conversationID).Scan(&children); err != nil {
		return err
	}
	switch role {
	case "solo", "master":
		if parent != "" {
			return fmt.Errorf("a %s session has no parent", role)
		}
		if role == "solo" && children > 0 {
			return errors.New("this session has child sessions; move them first")
		}
		res, err := s.db.Exec(`UPDATE coder_sessions SET role = ?, parent_conversation_id = '', updated_at = ?
			WHERE profile_id = ? AND conversation_id = ?
			AND (? = 'master' OR NOT EXISTS (SELECT 1 FROM coder_sessions k WHERE k.profile_id = ? AND k.parent_conversation_id = ?))`,
			role, s.stamp(), profileID, conversationID, role, profileID, conversationID)
		return s.applied(res, err, "this session has child sessions; move them first")
	case "child":
		if parent == "" || parent == conversationID {
			return errors.New("a child needs another session as its master")
		}
		if children > 0 {
			return errors.New("this session has child sessions, so it cannot be a child itself")
		}
		p, ok, err := s.GetSession(profileID, parent)
		if err != nil {
			return err
		}
		if !ok || (p.Role != "master" && p.Role != "child") || p.State == StateStopped {
			return errors.New("the master must be a running master session of this profile")
		}
		ps, err := s.GetSettings(profileID, parent)
		if err != nil {
			return err
		}
		if p.Role == "child" && ps.MaxChildren == 0 {
			return errors.New("the master must be a running master session of this profile")
		}
		if lvl, ok := s.level(profileID, parent); !ok || lvl+1 > min(s.effectiveMaxDepth(profileID, parent, ps.MaxDepth), s.depthCeiling(profileID, parent)) {
			return errors.New("the master's max_depth does not allow children")
		}
		res, err := s.db.Exec(`UPDATE coder_sessions SET role = 'child', parent_conversation_id = ?, updated_at = ?
			WHERE profile_id = ? AND conversation_id = ?
			AND NOT EXISTS (SELECT 1 FROM coder_sessions k WHERE k.profile_id = ? AND k.parent_conversation_id = ?)
			AND (SELECT COUNT(*) FROM coder_sessions sib WHERE sib.profile_id = ? AND sib.parent_conversation_id = ? AND sib.conversation_id != ? AND sib.state != 'stopped') < ?
			AND EXISTS (SELECT 1 FROM coder_sessions m WHERE m.profile_id = ? AND m.conversation_id = ? AND m.role IN ('master', 'child') AND m.state != 'stopped')`,
			parent, s.stamp(), profileID, conversationID,
			profileID, conversationID,
			profileID, parent, conversationID, ps.MaxChildren,
			profileID, parent)
		return s.applied(res, err, fmt.Sprintf("the master cannot take another child (max_children is %d) or changed meanwhile", ps.MaxChildren))
	}
	return fmt.Errorf("role is solo, master or child, not %q", role)
}

// applied turns "no row changed" into the refusal reason.
func (s *Store) applied(res sql.Result, err error, reason string) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New(reason)
	}
	return nil
}

// Checkin is what the scheduler remembers about a master.
type Checkin struct {
	At       string // when it last looked ("" = never)
	Snapshot string // its children as it saw them then
}

// GetCheckin returns a session's check-in memory.
func (s *Store) GetCheckin(profileID, conversationID string) (Checkin, error) {
	var c Checkin
	err := s.db.QueryRow(`SELECT checkin_at, checkin_snapshot FROM coder_sessions WHERE profile_id = ? AND conversation_id = ?`, profileID, conversationID).Scan(&c.At, &c.Snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return Checkin{}, nil
	}
	return c, err
}

// SaveCheckin records that the scheduler looked now, and what it saw.
func (s *Store) SaveCheckin(profileID, conversationID string, c Checkin) error {
	_, err := s.db.Exec(`UPDATE coder_sessions SET checkin_at = ?, checkin_snapshot = ? WHERE profile_id = ? AND conversation_id = ?`, c.At, c.Snapshot, profileID, conversationID)
	return err
}

// EnqueueWithCheckin queues a command and records the scheduler's look in ONE transaction, so a failure of either leaves
// neither: the command is never queued against a baseline that was not saved.
func (s *Store) EnqueueWithCheckin(c Command, k Checkin) (Command, error) {
	// BEGIN IMMEDIATE: the waiting commands are counted before the command is inserted, and a writer that commits in
	// between would make the write fail at once with SQLITE_BUSY_SNAPSHOT, which busy_timeout does not wait for (#1460).
	var got Command
	err := dbconn.WithWriteTx(context.Background(), s.db, func(conn *sql.Conn) error {
		tx := connQuerier{conn}
		var err error
		if got, err = s.enqueueOn(tx, c); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE coder_sessions SET checkin_at = ?, checkin_snapshot = ? WHERE profile_id = ? AND conversation_id = ?`, k.At, k.Snapshot, c.ProfileID, c.ConversationID)
		return err
	})
	if err != nil {
		return c, err
	}
	return got, nil
}

// TurnActivity is the time of a running turn's newest journal event, or when the
// turn began if it has none yet; the zero time when there is no such turn.
func (s *Store) TurnActivity(profileID, conversationID, turnID string) time.Time {
	var at, began sql.NullString
	_ = s.db.QueryRow(`SELECT MAX(created_at) FROM ai_chat_events WHERE profile_id = ? AND conversation_id = ? AND turn_id = ?`, profileID, conversationID, turnID).Scan(&at)
	_ = s.db.QueryRow(`SELECT created_at FROM ai_chat_turns WHERE profile_id = ? AND conversation_id = ? AND id = ?`, profileID, conversationID, turnID).Scan(&began)
	var newest time.Time
	for _, v := range []sql.NullString{at, began} {
		if t, err := time.Parse(time.RFC3339Nano, v.String); v.Valid && err == nil && t.After(newest) {
			newest = t
		}
	}
	return newest
}

// LastTurn is a conversation's newest turn (a system notice's promptless turn, ai.RecordSystemNotice, is not a turn of the work): its id and status ("" when it has none).
func (s *Store) LastTurn(profileID, conversationID string) (id, status string) {
	_ = s.db.QueryRow(`SELECT id, status FROM ai_chat_turns WHERE profile_id = ? AND conversation_id = ? AND NOT (prompt = '' AND id LIKE 'system-%') ORDER BY created_at DESC, rowid DESC LIMIT 1`, profileID, conversationID).Scan(&id, &status)
	return id, status
}

// PendingFor counts the commands still waiting for a conversation.
func (s *Store) PendingFor(profileID, conversationID string) int {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM coder_session_commands WHERE profile_id = ? AND conversation_id = ? AND status = 'pending'`, profileID, conversationID).Scan(&n); err != nil {
		return 1 << 30 // unreadable counts as busy: nothing is queued on a guess
	}
	return n
}

// CheckinStreak is how many of a conversation's newest turns in a row were
// scheduled check-ins (no message from a person between them), and when the
// newest turn of any kind ended or was last touched; failed says whether the
// newest check-in turn did not complete.
func (s *Store) CheckinStreak(profileID, conversationID string) (streak int, lastTurnAt time.Time, lastFailed bool, err error) {
	rows, err := s.db.Query(`SELECT id, status, updated_at FROM ai_chat_turns WHERE profile_id = ? AND conversation_id = ? AND NOT (prompt = '' AND id LIKE 'system-%') ORDER BY created_at DESC, rowid DESC LIMIT 600`, profileID, conversationID)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	defer rows.Close()
	marked := s.hostTurnSet(profileID, conversationID)
	first := true
	for rows.Next() {
		var id, status, upd string
		if err := rows.Scan(&id, &status, &upd); err != nil {
			return 0, time.Time{}, false, err
		}
		if first {
			lastTurnAt, _ = time.Parse(time.RFC3339Nano, upd)
		}
		if !HostMade(id) && !marked[id] {
			break
		}
		if first {
			lastFailed = status == "failed" || status == "interrupted"
		}
		first = false
		streak++
	}
	return streak, lastTurnAt, lastFailed, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// MarkHostTurn records that a turn started from a send a master queued, whatever its turn id.
func (s *Store) MarkHostTurn(profileID, conversationID, turnID string) {
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO coder_session_host_turns (profile_id, conversation_id, turn_id) VALUES (?, ?, ?)`, profileID, conversationID, turnID)
}

func (s *Store) hostTurnSet(profileID, conversationID string) map[string]bool {
	out := map[string]bool{}
	rows, err := s.db.Query(`SELECT turn_id FROM coder_session_host_turns WHERE profile_id = ? AND conversation_id = ?`, profileID, conversationID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

// enqueueCascadeResume queues the pass's own resume unless a person's pause stands, decided by the INSERT itself
// so a person's pause queued after the pass looked is not followed by a resume queued behind its back. The INSERT also
// holds the dedup (one pending cascade resume) and the control cap Enqueue applies, so concurrent passes or hosts
// cannot race the pass's own pre-check.
func (s *Store) enqueueCascadeResume(profileID, conv, turnID string) (bool, error) {
	now := s.stamp()
	res, err := s.db.Exec(`INSERT INTO coder_session_commands (profile_id, conversation_id, kind, turn_id, message, attachments, status, wants_mission, created_at, updated_at, issuer)
		SELECT ?, ?, 'resume', ?, '', '[]', 'pending', 0, ?, ?, ''
		WHERE NOT `+personPauseLive+`
		AND NOT EXISTS (SELECT 1 FROM coder_session_commands d WHERE d.profile_id = ? AND d.conversation_id = ? AND d.kind = 'resume' AND d.status = 'pending' AND d.issuer = '' AND d.turn_id = ?)
		AND (SELECT COUNT(*) FROM coder_session_commands k WHERE k.profile_id = ? AND k.conversation_id = ? AND k.status = 'pending' AND k.kind != 'send') < ?`,
		profileID, conv, turnID, now, now, profileID, conv, turnID, int64(math.MaxInt64), turnID, int64(math.MaxInt64),
		profileID, conv, turnID, profileID, conv, MaxPendingPerChat)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
