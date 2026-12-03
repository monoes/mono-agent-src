package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Dropping a blocked task. A blocked task never settles, so every task that waits on it waits for good. The mission's lead
// may propose to drop it, optionally with one replacement; nothing changes until the person approves. On approval the task
// is archived with the reason (archived is not done or verified: it never counts as finished work), the replacement takes its
// place like the part of a split (its parent, its dependencies, its notes unless given), and what waited for the task now
// waits for the replacement, or for nothing. On deny the proposal is closed and the task stays as it is.

// Task event kinds of a drop.
const (
	EventDropProposed = "drop_proposed"
	EventDropDenied   = "drop_denied"
	EventDropped      = "dropped"
)

// DropProposal is a lead's pending proposal to drop a blocked task. EventID names it: the person's approval passes it
// back, so a proposal made after the person read the item is not approved by mistake.
type DropProposal struct {
	EventID     int64            `json:"eventId"`
	By          string           `json:"by"`
	Reason      string           `json:"reason"`
	Replacement *DropReplacement `json:"replacement,omitempty"`
}

// DropReplacement is the task proposed to take a dropped task's place. Notes, when empty, are the dropped task's.
type DropReplacement struct {
	Title      string `json:"title"`
	Acceptance string `json:"acceptance"`
	Notes      string `json:"notes,omitempty"`
}

type dropNote struct {
	Reason      string           `json:"reason"`
	Replacement *DropReplacement `json:"replacement,omitempty"`
}

// ProposeTaskDrop records the lead's proposal to drop blocked task id, with a reason and an optional replacement. Only the
// in-process mission lead of the session may (Actor.MissionPlanner); a worker, a verifier and the operator are refused
// (the operator answers the proposal instead). A newer proposal replaces a pending one.
func (s *Store) ProposeTaskDrop(ctx context.Context, profileID string, sessionID, id int64, reason string, repl *DropReplacement, actor Actor) (DropProposal, error) {
	if actor.Kind != Agent || !actor.MissionPlanner || actor.Verifier || actor.Task != 0 || actor.Session != sessionID {
		return DropProposal{}, operatorOnly("propose to drop a task: only the mission's lead proposes it, and only the person approves it")
	}
	n := dropNote{Reason: cutBytes(cleanText(reason), MaxCommentBytes)}
	if blank(n.Reason) {
		return DropProposal{}, invalid("a proposal to drop a task needs a reason: the person reads it")
	}
	if repl != nil {
		p := DropReplacement{Title: cleanTitle(repl.Title), Acceptance: cutBytes(cleanText(repl.Acceptance), MaxAcceptanceBytes), Notes: cutBytes(cleanText(repl.Notes), MaxNotesBytes)}
		if p.Title == "" || blank(p.Acceptance) {
			return DropProposal{}, invalid("the replacement needs a title and acceptance criteria")
		}
		n.Replacement = &p
	}
	body, err := json.Marshal(n)
	if err != nil {
		return DropProposal{}, err
	}
	var out DropProposal
	err = s.tx(ctx, func(x dbx) error {
		cur, err := s.blockedInRunning(ctx, x, profileID, sessionID, id)
		if err != nil {
			return err
		}
		if err := s.event(ctx, x, cur.ID, s.stamp(), actor.Label(), EventDropProposed, string(cur.Status), string(cur.Status), string(body)); err != nil {
			return err
		}
		if err := s.sessionEvent(ctx, x, sessionID, actor, EventDropProposed, fmt.Sprintf("#%d %s", cur.ID, cur.Title)); err != nil {
			return err
		}
		p, ok, err := pendingDrop(ctx, x, cur.ID)
		if err == nil && !ok {
			err = fmt.Errorf("tasks: the proposal to drop #%d was not stored", cur.ID)
		}
		out = p
		return err
	})
	return out, err
}

// PendingDrop is the open proposal to drop task id of the session, if any.
func (s *Store) PendingDrop(ctx context.Context, profileID string, sessionID, id int64, actor Actor) (DropProposal, bool, error) {
	if err := readerOf(actor, sessionID); err != nil {
		return DropProposal{}, false, err
	}
	var out DropProposal
	var ok bool
	err := s.snapshot(ctx, func(x dbx) error {
		if _, err := s.sessionTx(ctx, x, profileID, sessionID); err != nil {
			return err
		}
		if err := s.inSession(ctx, x, sessionID, []int64{id}); err != nil {
			return err
		}
		var err error
		out, ok, err = pendingDrop(ctx, x, id)
		return err
	})
	return out, ok, err
}

// DropTaskAsPerson is the person's approval of the proposal named eventID: the task is archived with the reason, the
// replacement (if any) is added, and the task's dependents wait for the replacement instead, or for nothing. The operator
// only; an agent is refused whatever it holds. The replacement of an integration check stays one (its title keeps the
// "Integration" prefix the mission's finish looks for), and a replacement is refused when the session is already past its
// max tasks.
func (s *Store) DropTaskAsPerson(ctx context.Context, profileID string, sessionID, id, eventID int64, actor Actor) (dropped Task, replacement *Task, err error) {
	return s.DropTaskAsPersonWith(ctx, profileID, sessionID, id, eventID, actor, nil)
}

// DropTaskAsPersonWith is DropTaskAsPerson with also run last in the drop's transaction, with the dropped task and its
// replacement: telling the lead is queued there, so a drop is never left untold. If also fails nothing is dropped.
func (s *Store) DropTaskAsPersonWith(ctx context.Context, profileID string, sessionID, id, eventID int64, actor Actor, also func(ctx context.Context, x Queryer, dropped Task, replacement *Task) error) (dropped Task, replacement *Task, err error) {
	if actor.Kind != Human {
		return Task{}, nil, operatorOnly("approve dropping a task as the person")
	}
	err = s.tx(ctx, func(x dbx) error {
		cur, err := s.blockedInRunning(ctx, x, profileID, sessionID, id)
		if err != nil {
			return err
		}
		p, ok, err := pendingDrop(ctx, x, id)
		if err != nil {
			return err
		}
		if !ok || p.EventID != eventID {
			return &sessionError{ErrPlanChanged, fmt.Sprintf("the proposal to drop task #%d is not the one you read (open proposal: %d): nothing was dropped; read the inbox again (`task session person inbox`)", id, p.EventID)}
		}
		se, err := s.openSession(ctx, x, profileID, sessionID)
		if err != nil {
			return err
		}
		dependents, err := dependentsOf(ctx, x, id)
		if err != nil {
			return err
		}
		var to []int64
		if p.Replacement != nil {
			if se.Counts.Stored() > se.MaxTasks { // the dropped task leaves the count as the replacement joins it
				return limit("session #%d is past its %d tasks: the replacement is not added and nothing was dropped; the operator raises its max tasks", sessionID, se.MaxTasks)
			}
			notes := cur.Notes
			if p.Replacement.Notes != "" {
				notes = p.Replacement.Notes
			}
			title := p.Replacement.Title
			if isIntegrationCheck(cur) && !hasIntegrationPrefix(title) {
				title = cleanTitle(integrationCheckTitle + ": " + title)
			}
			in := SessionTaskInput{Kind: cur.Kind, ParentID: cur.ParentID, SuggestedExecutor: cur.SuggestedExecutor}
			nid, err := s.insertSessionTask(ctx, x, profileID, se, StatusReady, in, title, notes, p.Replacement.Acceptance, SourceAgent, actor)
			if err != nil {
				return err
			}
			if err := s.insertDeps(ctx, x, nid, cur.DependsOn); err != nil {
				return err
			}
			to = []int64{nid}
		}
		for _, d := range dependents {
			if err := s.dropDeps(ctx, x, d, []int64{id}); err != nil {
				return err
			}
			if err := s.insertDeps(ctx, x, d, to); err != nil {
				return err
			}
		}
		note := "dropped by the person: " + p.Reason
		if len(to) > 0 {
			note += "; replaced by " + idList(to)
		}
		if err := s.moveTx(ctx, x, profileID, cur, StatusArchived, Placement{Bottom: true}, actor, EventDropped, note); err != nil {
			return err
		}
		if err := s.sessionEvent(ctx, x, sessionID, actor, EventDropped, fmt.Sprintf("#%d %s", id, note)); err != nil {
			return err
		}
		if err := s.touchSession(ctx, x, sessionID); err != nil {
			return err
		}
		if dropped, err = s.sessionTaskTx(ctx, x, profileID, id); err != nil {
			return err
		}
		if len(to) > 0 {
			t, err := s.sessionTaskTx(ctx, x, profileID, to[0])
			if err != nil {
				return err
			}
			replacement = &t
		}
		if also != nil {
			return also(ctx, x, dropped, replacement)
		}
		return nil
	})
	if err != nil {
		return Task{}, nil, err
	}
	return dropped, replacement, nil
}

// integrationCheckTitle is the title a mission's integration check starts with: the finish takes a check task whose title
// starts with "Integration" for it (internal/dynorg).
const integrationCheckTitle = "Integration check"

func isIntegrationCheck(t Task) bool { return t.Kind == KindCheck && hasIntegrationPrefix(t.Title) }

func hasIntegrationPrefix(title string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "integration")
}

// DenyTaskDrop is the person's no to the open proposal: it is closed with the note and the task stays blocked.
func (s *Store) DenyTaskDrop(ctx context.Context, profileID string, sessionID, id int64, note string, actor Actor) error {
	if actor.Kind != Human {
		return operatorOnly("deny dropping a task as the person")
	}
	note = cutBytes(cleanText(note), MaxCommentBytes)
	if blank(note) {
		return invalid("denying a proposal needs a note: the lead reads it")
	}
	return s.tx(ctx, func(x dbx) error {
		cur, err := s.blockedInRunning(ctx, x, profileID, sessionID, id)
		if err != nil {
			return err
		}
		if _, ok, err := pendingDrop(ctx, x, id); err != nil {
			return err
		} else if !ok {
			return invalid("task #%d has no open proposal to drop it", id)
		}
		if err := s.event(ctx, x, id, s.stamp(), actor.Label(), EventDropDenied, string(cur.Status), string(cur.Status), note); err != nil {
			return err
		}
		return s.sessionEvent(ctx, x, sessionID, actor, EventDropDenied, fmt.Sprintf("#%d %s", id, cur.Title))
	})
}

// blockedInRunning reads task id for a drop: a task of the running session that is blocked and not done or archived.
func (s *Store) blockedInRunning(ctx context.Context, x dbx, profileID string, sessionID, id int64) (Task, error) {
	se, err := s.sessionTx(ctx, x, profileID, sessionID)
	if err != nil {
		return Task{}, err
	}
	if se.Archived || se.State != SessionRunning {
		return Task{}, sessionNotReady("session #%d is %s, not running", sessionID, se.State)
	}
	if err := s.inSession(ctx, x, sessionID, []int64{id}); err != nil {
		return Task{}, err
	}
	cur, err := s.sessionTaskTx(ctx, x, profileID, id)
	if err != nil {
		return Task{}, err
	}
	if !cur.Blocked || cur.Status == StatusDone || cur.Status == StatusArchived {
		return Task{}, invalid("task #%d is not blocked: only a blocked task is dropped", id)
	}
	return cur, nil
}

// pendingDrop is the newest drop proposal of a task when no denial or drop came after it.
func pendingDrop(ctx context.Context, x dbx, id int64) (DropProposal, bool, error) {
	var p DropProposal
	var note string
	err := x.QueryRowContext(ctx, `SELECT id, actor, note FROM task_events WHERE task_id = ? AND kind = ?
		AND id > COALESCE((SELECT MAX(id) FROM task_events WHERE task_id = ? AND kind IN (?, ?)), 0) ORDER BY id DESC LIMIT 1`,
		id, EventDropProposed, id, EventDropDenied, EventDropped).Scan(&p.EventID, &p.By, &note)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DropProposal{}, false, nil
		}
		return DropProposal{}, false, fmt.Errorf("tasks: reading the drop proposal of #%d: %w", id, err)
	}
	var n dropNote
	if err := json.Unmarshal([]byte(note), &n); err != nil {
		return DropProposal{}, false, fmt.Errorf("tasks: the drop proposal of #%d does not read: %w", id, err)
	}
	p.Reason, p.Replacement = n.Reason, n.Replacement
	return p, true, nil
}
