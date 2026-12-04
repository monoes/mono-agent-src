package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Task sessions (docs/mastermind/plans/2026-10-25-coder-missions-task-sessions.md).
//
// The trust rule they keep: the operator opens a session, not each task. Until the
// operator approves the plan the session is a draft, whose tasks nobody can take;
// approval is the operator's alone. After it the agents work inside the session and
// nowhere else, and what only the operator may do (approve, resume, budget, caps,
// access level, auto-close, archive, closing a task) stays hers.

const sessionCols = `id, profile_id, conversation_id, title, goal, state, access_level, budget_usd, spent_usd, max_tasks, max_depth,
	max_retries, auto_close_verified, created_by, approved_by, approved_at, archived_at, created_at, updated_at, client_id,
	parent_session_id, kind, approval_basis, doomsday_charter_id <> ''`

func (s *Store) scanSession(row rowScanner) (Session, error) {
	var se Session
	var conv, cid sql.NullString
	var parent sql.NullInt64
	var state, approvedAt, archivedAt, created, updated string
	var auto int
	if err := row.Scan(&se.ID, &se.ProfileID, &conv, &se.Title, &se.Goal, &state, &se.AccessLevel, &se.BudgetUSD, &se.SpentUSD,
		&se.MaxTasks, &se.MaxDepth, &se.MaxRetries, &auto, &se.CreatedBy, &se.ApprovedBy, &approvedAt, &archivedAt, &created, &updated, &cid, &parent, &se.Kind, &se.ApprovalBasis, &se.Boss); err != nil {
		return Session{}, err
	}
	se.ClientID, se.ParentSessionID = cid.String, parent.Int64
	se.ConversationID, se.State, se.AutoCloseVerified, se.Archived = conv.String, SessionState(state), auto == 1, archivedAt != ""
	var err error
	if approvedAt != "" {
		t, err := storedTime("approved_at", approvedAt)
		if err != nil {
			return Session{}, err
		}
		se.ApprovedAt = &t
	}
	if se.CreatedAt, err = storedTime("created_at", created); err != nil {
		return Session{}, err
	}
	if se.UpdatedAt, err = storedTime("updated_at", updated); err != nil {
		return Session{}, err
	}
	return se, nil
}

// sessionTx reads one session of the profile, with its revision and counts.
func (s *Store) sessionTx(ctx context.Context, x dbx, profileID string, id int64) (Session, error) {
	se, err := s.scanSession(x.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM task_sessions WHERE profile_id = ? AND id = ?`, profileID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, sessionNotFound(id)
	}
	if err != nil {
		return Session{}, fmt.Errorf("tasks: reading session #%d: %w", id, err)
	}
	return s.fillSession(ctx, x, se)
}

func (s *Store) fillSession(ctx context.Context, x dbx, se Session) (Session, error) {
	if err := x.QueryRowContext(ctx, `SELECT COALESCE((SELECT rev FROM task_session_rev WHERE session_id = ?), 0)`, se.ID).Scan(&se.Rev); err != nil {
		return Session{}, fmt.Errorf("tasks: reading the session revision: %w", err)
	}
	c, err := s.sessionCounts(ctx, x, se.ID)
	if err != nil {
		return Session{}, err
	}
	se.Counts = c
	chain, err := s.sessionChain(ctx, x, se.ID)
	if err != nil {
		return Session{}, err
	}
	se.Depth = len(chain)
	return se, nil
}

// sessionCounts counts a session's tasks per column; archived ones and epics are not counted
// (epics are counted apart in Epics).
func (s *Store) sessionCounts(ctx context.Context, x dbx, id int64) (SessionCounts, error) {
	var c SessionCounts
	rows, err := x.QueryContext(ctx,
		`SELECT status, blocked, verified, kind = 'epic', COUNT(*) FROM tasks WHERE session_id = ? AND status <> 'archived' GROUP BY status, blocked, verified, kind = 'epic'`, id)
	if err != nil {
		return c, fmt.Errorf("tasks: counting a session: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var blocked, verified, epic, n int
		if err := rows.Scan(&st, &blocked, &verified, &epic, &n); err != nil {
			return c, fmt.Errorf("tasks: counting a session: %w", err)
		}
		if epic == 1 { // an epic only groups: it is never done, so it is not progress
			c.Epics += n
			continue
		}
		switch Status(st) {
		case StatusInbox:
			c.Inbox += n
		case StatusReady:
			c.Ready += n
		case StatusInProgress:
			c.InProgress += n
		case StatusReview:
			c.Review += n
		case StatusDone:
			c.Done += n
		}
		c.Total += n
		if blocked == 1 {
			c.Blocked += n
		}
		if verified == 1 {
			c.Verified += n
		}
	}
	if err := rows.Err(); err != nil {
		return c, fmt.Errorf("tasks: counting a session: %w", err)
	}
	return c, nil
}

// sessionEvent writes one row of a session's history.
func (s *Store) sessionEvent(ctx context.Context, x dbx, id int64, actor Actor, kind, note string) error {
	_, err := x.ExecContext(ctx, `INSERT INTO task_session_events (session_id, at, actor, kind, note) VALUES (?,?,?,?,?)`,
		id, s.stamp(), actor.Label(), kind, cutBytes(cleanText(note), MaxCommentBytes))
	if err != nil {
		return fmt.Errorf("tasks: writing a session event: %w", err)
	}
	return nil
}

// touchSession stamps the session's update time and moves its revision.
func (s *Store) touchSession(ctx context.Context, x dbx, id int64) error {
	if _, err := x.ExecContext(ctx, `UPDATE task_sessions SET updated_at = ? WHERE id = ?`, s.stamp(), id); err != nil {
		return fmt.Errorf("tasks: updating session #%d: %w", id, err)
	}
	return s.bumpSession(ctx, x, id)
}

// sessionWrite runs fn on session id in one write transaction and returns the session as
// it is afterwards. fn sees the session as it was; the revision moves once.
func (s *Store) sessionWrite(ctx context.Context, profileID string, id int64, fn func(x dbx, se Session) error) (Session, error) {
	return s.sessionWriteIf(ctx, profileID, id, func(x dbx, se Session) (bool, error) { return true, fn(x, se) })
}

// sessionWriteIf is sessionWrite where fn says whether it changed the session: when it did not, the session's
// revision and updated_at stay as they were (a revision-guarded approval must not be refused over a no-op).
func (s *Store) sessionWriteIf(ctx context.Context, profileID string, id int64, fn func(x dbx, se Session) (bool, error)) (Session, error) {
	var out Session
	err := s.tx(ctx, func(x dbx) error {
		if _, err := s.profileOf(ctx, x, profileID); err != nil {
			return err
		}
		se, err := s.sessionTx(ctx, x, profileID, id)
		if err != nil {
			return err
		}
		changed, err := fn(x, se)
		if err != nil {
			return err
		}
		if changed {
			if err := s.touchSession(ctx, x, id); err != nil {
				return err
			}
		}
		out, err = s.sessionTx(ctx, x, profileID, id)
		return err
	})
	if err != nil {
		return Session{}, err
	}
	return out, nil
}

// readerOf judges who reads sessions: the operator and agents do, a capture does not, and
// an agent bound to a session reads only that one (the others are not found).
func readerOf(actor Actor, session int64) error {
	switch actor.Kind {
	case Human, Agent:
	case Capture:
		return operatorOnly("read sessions")
	default:
		return invalid("unknown actor")
	}
	if session != 0 && actor.Session != 0 && actor.Session != session {
		return sessionNotFound(session)
	}
	return nil
}

func validAccess(level string) bool { return slices.Contains(AccessLevels, level) }

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// CreateSession starts a session, in the draft state. The operator and a named agent
// may; an agent that plans cannot set the budget, the caps or the access level (the
// operator does, before or after she approves), and an agent bound to a session cannot
// start another. A profile holds at most MaxOpenSessions sessions that are not archived.
func (s *Store) CreateSession(ctx context.Context, profileID string, in SessionInput, actor Actor) (Session, error) {
	switch actor.Kind {
	case Human:
	case Agent:
		if err := needName(actor); err != nil {
			return Session{}, err
		}
		if err := agentMayStart(actor, in.ParentSessionID); err != nil {
			return Session{}, err
		}
		// A budget is the operator's to set, at every level of the tree. Below a parent an agent may ask for a
		// lower task cap: withinParent refuses anything above the parent's, so this can only narrow. The access
		// level and the depth cap stay the operator's.
		if in.BudgetUSD != 0 {
			return Session{}, operatorOnly("set a session's budget: the operator sets it (task session budget ID --usd N)")
		}
		if in.AccessLevel != "" || in.MaxDepth != 0 || (in.ParentSessionID == 0 && in.MaxTasks != 0) {
			return Session{}, operatorOnly("set a session's access level or caps")
		}
	default:
		return Session{}, operatorOnly("start a session")
	}
	title := cutRunes(oneLine(in.Title), MaxTitleRunes)
	if title == "" {
		return Session{}, invalid("a session needs a title")
	}
	kind := in.Kind
	if kind == "" {
		kind = SessionKindBoard
	}
	if !slices.Contains(SessionKinds, kind) {
		return Session{}, invalid("unknown session kind %q (use %s)", echo(kind), strings.Join(SessionKinds, ", "))
	}
	if err := checkMissionKind(actor, kind); err != nil {
		return Session{}, err
	}
	if in.ParentSessionID < 0 {
		return Session{}, invalid("a parent session is an id above 0")
	}
	goal := cutBytes(cleanText(in.Goal), MaxGoalBytes)
	level := in.AccessLevel
	if level == "" {
		level = DefaultAccessLevel
	}
	if !validAccess(level) {
		return Session{}, invalid("unknown access level %q (use %s)", echo(level), strings.Join(AccessLevels, ", "))
	}
	if !finite(in.CarvedUSD) || in.CarvedUSD < 0 || in.CarvedUSD > MaxBudgetUSD {
		return Session{}, invalid("the carved budget is an amount in dollars, 0 to %.0f", MaxBudgetUSD)
	}
	if !finite(in.BudgetUSD) || in.BudgetUSD < 0 || in.BudgetUSD > MaxBudgetUSD {
		return Session{}, invalid("the budget is an amount in dollars, 0 to %.0f", MaxBudgetUSD)
	}
	maxTasks, maxDepth := in.MaxTasks, in.MaxDepth
	explicit := in // what the caller asked for, before the defaults and the parent's limits apply
	if maxTasks == 0 {
		maxTasks = DefaultSessionMaxTasks
	}
	if maxDepth == 0 {
		maxDepth = DefaultSessionMaxDepth
	}
	if err := checkCaps(maxTasks, maxDepth, DefaultSessionMaxRetries); err != nil {
		return Session{}, err
	}
	var conv any
	if c := strings.TrimSpace(in.ConversationID); c != "" {
		conv = cutRunes(c, MaxNameLen*2)
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID != "" && !clientIDRE.MatchString(clientID) {
		return Session{}, invalid("client id must be 1 to %d letters, digits, - or _", MaxClientIDLen)
	}
	var out Session
	err := s.tx(ctx, func(x dbx) error {
		if _, err := s.profileOf(ctx, x, profileID); err != nil {
			return err
		}
		if c, ok := conv.(string); ok && actor.Kind == Agent {
			if actor.Conversation == "" || c != actor.Conversation {
				return invalid("an agent links a session only to its own chat")
			}
			var n int
			if err := x.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_chat_conversations WHERE id = ? AND profile_id = ?`, c, profileID).Scan(&n); err != nil {
				return fmt.Errorf("tasks: looking up the conversation: %w", err)
			}
			if n == 0 {
				return invalid("conversation %q is not a chat of this profile", echo(c))
			}
		}
		if clientID != "" {
			var existing int64
			err := x.QueryRowContext(ctx, `SELECT id FROM task_sessions WHERE profile_id = ? AND client_id = ?`, profileID, clientID).Scan(&existing)
			if err == nil {
				found, err := s.sessionTx(ctx, x, profileID, existing)
				if err != nil {
					return err
				}
				// An agent never gets back a session of another chat (or of none, when it asked
				// for a chat): a key another chat used is refused, whatever the session holds.
				if actor.Kind == Agent && (found.ConversationID != strings.TrimSpace(in.ConversationID) || !s.dedupeFits(ctx, x, found, in, kind, actor)) {
					return invalid("client id %q is already used: pick another", echo(clientID))
				}
				out, out.Deduped = found, true
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("tasks: looking up a session by client id: %w", err)
			}
		}
		var open int
		if err := x.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_sessions WHERE profile_id = ? AND archived_at = ''`, profileID).Scan(&open); err != nil {
			return fmt.Errorf("tasks: counting sessions: %w", err)
		}
		if open >= MaxOpenSessions {
			return limit("this profile already has %d sessions that are not archived: archive some first", MaxOpenSessions)
		}
		if in.BeforeInsert != nil {
			if err := in.BeforeInsert(ctx, x); err != nil {
				return err
			}
		}
		budget := in.BudgetUSD
		if in.CarvedUSD > 0 {
			budget = in.CarvedUSD
		}
		var parent any
		if in.ParentSessionID != 0 {
			par, err := s.checkParent(ctx, x, profileID, in.ParentSessionID, actor)
			if err != nil {
				return err
			}
			top, err := s.ceilingAt(ctx, x, profileID, par.ID)
			if err != nil {
				return err
			}
			if level, maxTasks, maxDepth, budget, err = withinParent(top.asParent(par), explicit, level, maxTasks, maxDepth, budget); err != nil {
				return err
			}
			if err := s.checkChildFence(ctx, x, par, actor); err != nil {
				return err
			}
			if err := s.checkDirectionCap(ctx, x, profileID, par, kind, actor); err != nil {
				return err
			}
			parent = par.ID
		}
		stamp := s.stamp()
		var cid any
		if clientID != "" {
			cid = clientID
		}
		res, err := x.ExecContext(ctx,
			`INSERT INTO task_sessions (profile_id, conversation_id, title, goal, access_level, budget_usd, max_tasks, max_depth, max_retries, created_by, created_at, updated_at, client_id, parent_session_id, kind)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			profileID, conv, title, goal, level, budget, maxTasks, maxDepth, DefaultSessionMaxRetries, actor.Label(), stamp, stamp, cid, parent, kind)
		if err != nil {
			return fmt.Errorf("tasks: adding a session: %w", err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("tasks: adding a session: %w", err)
		}
		if err := s.sessionEvent(ctx, x, id, actor, "created", createdNote(actor)); err != nil {
			return err
		}
		if err := s.bumpSession(ctx, x, id); err != nil {
			return err
		}
		out, err = s.sessionTx(ctx, x, profileID, id)
		return err
	})
	if err != nil {
		return Session{}, err
	}
	return out, nil
}

func checkCaps(maxTasks, maxDepth, maxRetries int) error {
	switch {
	case maxTasks < 1 || maxTasks > MaxSessionTasksCeiling:
		return invalid("max tasks is 1 to %d", MaxSessionTasksCeiling)
	case maxDepth < 1 || maxDepth > MaxSessionDepthCeiling:
		return invalid("max depth is 1 to %d", MaxSessionDepthCeiling)
	case maxRetries < 0 || maxRetries > MaxSessionRetriesCeiling:
		return invalid("max retries is 0 to %d", MaxSessionRetriesCeiling)
	}
	return nil
}

// GetSession returns a session of the profile with its counts and revision.
func (s *Store) GetSession(ctx context.Context, profileID string, id int64, actor Actor) (Session, error) {
	if err := readerOf(actor, id); err != nil {
		return Session{}, err
	}
	var out Session
	err := s.snapshot(ctx, func(x dbx) error {
		var err error
		out, err = s.sessionTx(ctx, x, profileID, id)
		return err
	})
	if err != nil {
		return Session{}, err
	}
	return out, nil
}

// ListSessionsChecked lists the profile's sessions, newest first; archived ones only when asked
// for. An agent bound to a session lists that one only. A row that cannot be read whole (a parent
// cycle, a chain too deep) is left out and named in the second result, not a failure of the list.
func (s *Store) ListSessionsChecked(ctx context.Context, profileID string, f SessionFilter, actor Actor) ([]Session, []SessionSkip, error) {
	if err := readerOf(actor, 0); err != nil {
		return nil, nil, err
	}
	q := `SELECT ` + sessionCols + ` FROM task_sessions WHERE profile_id = ?`
	args := []any{profileID}
	if f.State != "" {
		q += ` AND state = ?`
		args = append(args, string(f.State))
	}
	if !f.IncludeArchived {
		q += ` AND archived_at = ''`
	}
	if actor.Session != 0 {
		q += ` AND id = ?`
		args = append(args, actor.Session)
	}
	if f.subtreeOf != 0 {
		// UNION, not UNION ALL, and a depth cap: a hand-made cycle of parents cannot loop
		q += ` AND id IN (WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 1 FROM task_sessions WHERE id = ? AND profile_id = ?
			UNION
			SELECT t.id, sub.depth + 1 FROM task_sessions t JOIN sub ON t.parent_session_id = sub.id
			WHERE t.profile_id = ? AND sub.depth < ?) SELECT id FROM sub)`
		args = append(args, f.subtreeOf, profileID, profileID, s.walkLimit(ctx, f.subtreeOf))
	}
	q += ` ORDER BY id DESC`
	out := []Session{}
	var skipped []SessionSkip
	err := s.snapshot(ctx, func(x dbx) error {
		rows, err := x.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("tasks: reading sessions: %w", err)
		}
		var list []Session
		for rows.Next() {
			se, err := s.scanSession(rows)
			if err != nil {
				rows.Close()
				return fmt.Errorf("tasks: reading sessions: %w", err)
			}
			list = append(list, se)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("tasks: reading sessions: %w", err)
		}
		for _, se := range list {
			full, err := s.fillSession(ctx, x, se)
			if err != nil {
				if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrLimit) {
					return err // the database failed, not the row
				}
				skipped = append(skipped, SessionSkip{ID: se.ID, ConversationID: se.ConversationID, Reason: err.Error()})
				continue
			}
			out = append(out, full)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return out, skipped, nil
}

// SessionRev is a session's board revision: 0 until its first write.
func (s *Store) SessionRev(ctx context.Context, id int64) (int64, error) {
	var rev int64
	err := s.db.QueryRowContext(ctx, `SELECT rev FROM task_session_rev WHERE session_id = ?`, id).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("tasks: reading the session revision: %w", err)
	}
	return rev, nil
}

// SessionEvents returns the session's history, oldest first, the newest limit of them
// when limit is above 0.
func (s *Store) SessionEvents(ctx context.Context, profileID string, id int64, limit int, actor Actor) ([]SessionEvent, error) {
	if err := readerOf(actor, id); err != nil {
		return nil, err
	}
	out := []SessionEvent{}
	err := s.snapshot(ctx, func(x dbx) error {
		if _, err := s.sessionTx(ctx, x, profileID, id); err != nil {
			return err
		}
		q := `SELECT id, at, actor, kind, note FROM (SELECT id, at, actor, kind, note FROM task_session_events WHERE session_id = ? ORDER BY id DESC`
		args := []any{id}
		if limit > 0 {
			q += ` LIMIT ?`
			args = append(args, limit)
		}
		rows, err := x.QueryContext(ctx, q+`) ORDER BY id`, args...)
		if err != nil {
			return fmt.Errorf("tasks: reading session events: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var e SessionEvent
			var at string
			if err := rows.Scan(&e.ID, &at, &e.Actor, &e.Kind, &e.Note); err != nil {
				return fmt.Errorf("tasks: reading session events: %w", err)
			}
			if e.At, err = storedTime("time of a session event", at); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
