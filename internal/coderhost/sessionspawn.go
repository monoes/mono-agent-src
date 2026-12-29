package coderhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/tasks"
)

// session_spawn for a lead (docs/mastermind/plans/2026-10-26-coder-session-host.md, 3.2, and
// 2026-10-28-mission-research-directions.md, section 3): the lead of a mission or of a direction creates a child coder
// session, a whole conversation, together with a named task session of its own below the lead's task session. Both are
// made in one flow: the conversation first (every limit of a master's child applies: depth, max_children, the spawn
// rate, the live cap of the tree, access never above the parent's, the carve of the budget), then the task session,
// and a failure of the second removes the first. The advisory (spawnadvice.go) refuses a small piece of work once.
//
// Who may call: the lead scope of a verified session token with no task binding, as for the mission child tools, so a
// worker, a verifier and any helper the conductor started (its token is blanked) are refused. The spawner's task
// session must be running: a draft plan the operator has not approved spawns nothing.

// SessionKinds a lead may spawn. The mission itself and a plain board are not spawned.
var SpawnKinds = []string{tasks.SessionKindDirection, tasks.SessionKindResearch, tasks.SessionKindTask}

// A session made by a lead is never "giant" by default (the approval rules send giant work to a person): at most
// MaxSpawnedSessionTasks tasks, and a budget of at most SpawnShareMaxPct percent of what the lead's session has left,
// DefaultSpawnSharePct of it when the lead names none.
const (
	MaxSpawnedSessionTasks = 25
	SpawnShareMaxPct       = 40
	DefaultSpawnSharePct   = 20
)

// childShare is the budget of the new session, for its task session and its carve: what the lead asked for, else the
// default share of what its own session has left. What is left is the session's Commitment (spend, worker
// reservations and what its children hold), not only budget - spent. A lead whose session has no budget gets what it
// asked for (0: none).
func childShare(com tasks.Commitment, asked float64) (float64, error) {
	left, bounded := com.Left()
	if !bounded {
		return asked, nil
	}
	if left <= 0 {
		return 0, fmt.Errorf("%w: your session has no budget left to share", ErrLimit)
	}
	if asked <= 0 {
		return left * DefaultSpawnSharePct / 100, nil
	}
	if asked > left*SpawnShareMaxPct/100 {
		return 0, fmt.Errorf("%w: a new session takes at most %d%% of what yours has left ($%.2f of $%.2f); ask for less", ErrLimit, SpawnShareMaxPct, left*SpawnShareMaxPct/100, left)
	}
	return asked, nil
}

// MaxScopeTasks bounds the task ids one request names.
const MaxScopeTasks = 50

// SessionSpawnRequest is what the lead asks for.
type SessionSpawnRequest struct {
	Title     string
	Goal      string // the new session's goal, also its first message
	Kind      string // direction, research or task
	Reason    string // one of SpawnReasons
	TaskIDs   []int64
	BudgetUSD float64 // carved out of the lead's remaining budget, like session_spawn's
	Access    string  // at most the lead's, never full
	Runtime   string
	Model     string
}

// SessionSpawned is the new pair.
type SessionSpawned struct {
	Spawned
	TaskSessionID int64  `json:"taskSessionId"`
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	Depth         int    `json:"depth"`
}

// leadActor is the task-store identity of a lead that starts a session below its own: bound to its task session, with
// its chat named so the new session may link to it. The name is made from the chat id, so one lead cannot rename or
// stop what another started.
func leadActor(conversationID string, session int64, child string) tasks.Actor {
	name := "lead-" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, conversationID)
	return tasks.Actor{Kind: tasks.Agent, Name: name[:min(len(name), 40)], Session: session, Conversation: child}
}

// scopeHash identifies a request for the "refused once" memory: the same title, kind and tasks.
func scopeHash(kind, title string, ids []int64) string {
	sorted := slices.Clone(ids)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%v", kind, strings.ToLower(strings.Join(strings.Fields(title), " ")), sorted)))
	return hex.EncodeToString(h[:])
}

// LeadsOpenSession says whether the conversation leads an open task session (draft, running or paused).
func (s *Store) LeadsOpenSession(profileID, conversationID string) (bool, error) {
	open, err := s.openMissionSession(profileID, conversationID)
	return open != 0, err
}

// researchSpawnAccess resolves the access level of a research session.
// A research session defaults to coding (the lowest level that has shell, CLI and
// file-reading tools when launched by the host; scoped runs with no tools), may be
// explicitly requested as scoped for text-only work, and is never granted workspace
// or full access.
func researchSpawnAccess(asked string) (access string, scoped bool, err error) {
	switch asked {
	case "", ai.AccessCoding:
		return ai.AccessCoding, false, nil
	case ai.AccessScoped:
		return ai.AccessScoped, true, nil
	case ai.AccessWorkspace, ai.AccessFull:
		return "", false, fmt.Errorf("%w: a research session may have at most coding access (got %s)", ErrAccess, asked)
	default:
		return "", false, fmt.Errorf("%w: access %q is not a level", ErrInvalid, asked)
	}
}

// SpawnSession creates a child coder session of the caller with a task session of its own below the caller's. sc is
// the lead's scope (NewLeadScope), profile the call's profile.
func (s *Store) SpawnSession(ctx context.Context, sc CallerScope, profile string, req SessionSpawnRequest) (SessionSpawned, error) {
	sid, err := s.LeadMission(sc, profile)
	if err != nil {
		return SessionSpawned{}, err
	}
	c := sc.(LeadScope).Caller
	title := strings.Join(strings.Fields(req.Title), " ")
	switch {
	case title == "" || len([]rune(title)) > tasks.MaxTitleRunes:
		return SessionSpawned{}, fmt.Errorf("%w: a session needs a title of at most %d characters", ErrInvalid, tasks.MaxTitleRunes)
	case !slices.Contains(SpawnKinds, req.Kind):
		return SessionSpawned{}, fmt.Errorf("%w: kind is %s", ErrInvalid, strings.Join(SpawnKinds, ", "))
	case len(req.TaskIDs) > MaxScopeTasks:
		return SessionSpawned{}, fmt.Errorf("%w: at most %d tasks", ErrInvalid, MaxScopeTasks)
	case len(req.Goal) > MaxMessageBytes:
		return SessionSpawned{}, fmt.Errorf("%w: the goal is over %d bytes", ErrInvalid, MaxMessageBytes)
	case req.BudgetUSD < 0 || math.IsNaN(req.BudgetUSD) || math.IsInf(req.BudgetUSD, 0):
		return SessionSpawned{}, fmt.Errorf("%w: the budget must be a number of at least 0", ErrInvalid)
	}
	spawnAccess, spawnScoped := req.Access, false
	if req.Kind == tasks.SessionKindResearch {
		var rerr error
		if spawnAccess, spawnScoped, rerr = researchSpawnAccess(req.Access); rerr != nil {
			return SessionSpawned{}, rerr
		}
	}
	ts := tasks.NewStore(s.db)
	actor := leadActor(c.ConversationID, sid, "")
	se, err := ts.GetSession(ctx, profile, sid, actor)
	if err != nil {
		return SessionSpawned{}, errMissionRefused
	}
	if se.State != tasks.SessionRunning || se.Archived {
		return SessionSpawned{}, fmt.Errorf("%w: your session #%d is %s: sessions are spawned only from a running one (the operator approves the plan first)", ErrInvalid, sid, se.State)
	}
	com, err := ts.Commitment(ctx, profile, sid)
	if err != nil {
		return SessionSpawned{}, err
	}
	budget, err := childShare(com, req.BudgetUSD)
	if err != nil {
		return SessionSpawned{}, err
	}
	// A limit is checked before the advisory, so a refusal that cannot be repeated away does not use up the advisory's one.
	if _, err := s.spawnRoom(c); err != nil {
		s.recordSpawn(c, title, req, SpawnFacts{}, AdviceRefuse, err.Error())
		return SessionSpawned{}, err
	}
	facts, err := s.scopeFacts(ctx, ts, profile, sid, actor, req.TaskIDs)
	if err != nil {
		return SessionSpawned{}, err
	}
	hash := scopeHash(req.Kind, title, req.TaskIDs)
	var adv Advice
	if se.Boss {
		if !slices.Contains(SpawnReasons, req.Reason) {
			return SessionSpawned{}, fmt.Errorf("%w: reason must be one of %s", ErrInvalid, strings.Join(SpawnReasons, ", "))
		}
		adv = Advice{Decision: AdviceAccept, Why: "boss session orchestrates child teams"}
	} else {
		refused, err := s.advisedBefore(profile, c.ConversationID, hash)
		if err != nil {
			return SessionSpawned{}, err
		}
		adv, err = AdviseSpawn(facts, req.Reason, refused)
		if err != nil {
			return SessionSpawned{}, err
		}
		if adv.Decision == AdviceRefuse {
			if err := s.markAdvised(profile, c.ConversationID, hash); err != nil {
				return SessionSpawned{}, err
			}
			s.recordSpawn(c, title, req, facts, AdviceRefuse, adv.Why)
			return SessionSpawned{}, ErrSpawnAdvice
		}
	}
	// The spawn is not one operation: the conversation, its link and carve, the task session and then the acceptance row
	// are separate writes. An INTENT row (spawn_intent.go, one per lead) is written first and ends, in one transaction with the
	// acceptance row, only when everything is in place; a crash in between leaves the intent for the host's sweep, and
	// until then any further spawn of the same lead is refused. The acceptance is a master row nothing rotates out, so it is
	// written only once every check of the spawn (access, runtime, model, folder, the limits, the carve, the task
	// session) has passed, in the last step before the first message. A failed write undoes the spawn.
	intent, err := s.openSpawnIntent(profile, c.ConversationID, hash)
	if err != nil {
		return SessionSpawned{}, err
	}
	var made tasks.Session
	out, err := s.spawnWith(c, SpawnRequest{Scoped: spawnScoped, BudgetUSD: budget, Access: spawnAccess, Runtime: req.Runtime, Model: req.Model}, spawnHooks{
		keep:       draftOnlyGuard(profile),                // the undo never deletes a conversation whose task session the operator approved
		dynamicOrg: req.Kind == tasks.SessionKindDirection, // a direction plans and spawns; research runs solo (capped at coding), a task session does its scope
		admit:      spawnAdmission(profile, sid),
		onCreated:  func(conv string) error { return s.setIntentChild(intent, conv) },
		beforeMessage: func(conv string) error {
			var err error
			// The task session carries the carve as its budget, so its plan is judged on what it may spend, and a session the
			// boss of an open-ended run spawns is held to the tasks the charter lets the boss approve by itself.
			made, err = ts.CreateSession(ctx, profile, tasks.SessionInput{Title: title, Goal: req.Goal, ConversationID: conv, ParentSessionID: sid, Kind: req.Kind,
				MaxTasks: s.spawnMaxTasks(ctx, profile, c.ConversationID, sid, se.MaxTasks), CarvedUSD: budget},
				leadActor(c.ConversationID, sid, conv))
			if errors.Is(err, tasks.ErrLimit) {
				// The direction cap (mission_directions) is held by CreateSession, in the insert transaction.
				return fmt.Errorf("%w: %w", ErrLimit, err)
			}
			if err != nil {
				return err
			}
			if s.afterSpawnSessionCreated != nil {
				s.afterSpawnSessionCreated()
			}
			if err := s.finishSpawn(c, title, req, facts, adv.Why, intent); err != nil {
				return fmt.Errorf("the spawn was not recorded in the decisions ledger, so it was not made: %w", err)
			}
			return nil
		},
	})
	if err != nil {
		// The undo of spawnWith deleted the conversation; the rest (the draft task session, the intent) is ended here, and
		// when that fails too the intent stays, so the sweep finishes it and a repeat is refused until then.
		if cerr := s.endSpawnNow(ctx, intent); cerr != nil {
			err = fmt.Errorf("%w (cleanup unfinished, the host will retry: %v)", err, cerr)
		}
		s.recordSpawn(c, title, req, facts, AdviceRefuse, "not made: "+err.Error())
		return SessionSpawned{}, err
	}
	_ = s.clearAdvised(profile, c.ConversationID, hash)
	res := SessionSpawned{Spawned: out, TaskSessionID: made.ID, Kind: made.Kind, Title: made.Title, Depth: made.Depth}
	if req.Goal != "" {
		cmd, err := s.Enqueue(Command{ProfileID: profile, ConversationID: out.ConversationID, Kind: KindSend, TurnID: newMasterTurnID(), Message: req.Goal, Issuer: c.ConversationID})
		if err != nil {
			return res, fmt.Errorf("the session %s and its task session #%d were created but its first message was not queued: %w", out.ConversationID, made.ID, err)
		}
		res.CommandID, res.TurnID = cmd.ID, cmd.TurnID
	}
	return res, nil
}

// spawnAdmission is the carve's admission by the reservation store's rules, run inside the carve's transaction: the
// lead's whole commitment and every budgeted ancestor must carry the carve before it is written (tasks.AdmitHold),
// and with it written nothing may be committed past a budget (tasks.Overcommitted), or the carve is undone. The
// share the lead was offered (childShare) was read earlier and is only the advisory.
func spawnAdmission(profile string, sid int64) func(q querier, usd float64, written bool) (string, error) {
	return func(q querier, usd float64, written bool) (string, error) {
		ctx := context.Background()
		if written {
			return tasks.Overcommitted(ctx, ctxQuerier{q}, profile, sid)
		}
		why, err := tasks.AdmitHold(ctx, ctxQuerier{q}, profile, sid, usd)
		if why != "" {
			why = fmt.Sprintf("the carve of $%.2f does not fit the budget of your session or of a session above it: %s", usd, why)
		}
		return why, err
	}
}

// spawnRoom is mayHaveChildren with the reason a child gives when it has no room: it is at the working depth.
func (s *Store) spawnRoom(c Caller) (Settings, error) {
	ps, err := s.mayHaveChildren(c)
	if err == nil || !errors.Is(err, ErrNotYours) {
		return ps, err
	}
	if x, ok, e := s.GetSession(c.ProfileID, c.ConversationID); e == nil && ok && x.Role == "child" && x.State != StateStopped {
		return ps, fmt.Errorf("%w (%w): this session is at the working depth of its tree; run this work here with workers of this turn instead of a session of its own", ErrLimit, ErrAtWorkingDepth)
	}
	return ps, err
}

// retireFinishedSpawns stops the child coder sessions whose task session a lead spawned (session_spawn) has ended: done,
// stopped, failed or archived. Every child that is not stopped counts against its master's max_children, so a finished
// direction or research session would otherwise hold its slot for good. Only a session that is idle with nothing queued
// and with no child of its own still live is stopped (StopIfIdle's own write decides it), so a turn that runs, a message
// that waits or a sub-session below it keeps it; such a session is retired on a later pass.
func (h *Host) retireFinishedSpawns() {
	rows, err := h.Store.db.Query(`SELECT c.profile_id, c.conversation_id FROM coder_sessions c
		WHERE c.role = 'child' AND c.state = ? AND c.turn_id = ''
		AND EXISTS (SELECT 1 FROM task_sessions t WHERE t.profile_id = c.profile_id AND t.conversation_id = c.conversation_id AND COALESCE(t.parent_session_id, 0) <> 0)
		AND NOT EXISTS (SELECT 1 FROM task_sessions t WHERE t.profile_id = c.profile_id AND t.conversation_id = c.conversation_id
			AND t.archived_at = '' AND t.state IN (?, ?, ?))
		AND NOT EXISTS (SELECT 1 FROM coder_sessions k WHERE k.profile_id = c.profile_id AND k.parent_conversation_id = c.conversation_id AND k.state <> ?)`,
		string(StateIdle), string(tasks.SessionDraft), string(tasks.SessionRunning), string(tasks.SessionPaused), string(StateStopped))
	if err != nil {
		h.logf("coder host: finished sessions: %v", err)
		return
	}
	var ended [][2]string
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			rows.Close()
			h.logf("coder host: finished sessions: %v", err)
			return
		}
		ended = append(ended, p)
	}
	rows.Close()
	for _, p := range ended {
		h.retireIdle(p[0], p[1])
	}
}

// spawnMaxTasks is the task cap of a session a lead spawns: at most MaxSpawnedSessionTasks and the lead's own. When the lead is
// the boss of the profile's running open-ended run and its charter lets the boss approve plans by itself, it is also held to
// the charter's per-ask task limit, so a plan the boss's child writes can be approved by the boss and cannot grow past it.
func (s *Store) spawnMaxTasks(ctx context.Context, profile, conv string, sid int64, leadMax int) int {
	n := min(MaxSpawnedSessionTasks, leadMax)
	r := s.doomsdayFor(ctx, profile)
	if r == nil || r.Enforcer == nil || r.Enforcer.Charters == nil {
		return n
	}
	if boss, isBoss, err := s.bossOf(profile, conv); err != nil || !isBoss || boss != sid {
		return n
	}
	act, ok, err := r.Enforcer.Charters.Active(ctx, profile)
	if err != nil || !ok || act.Constraints.PlanApprove == nil || act.Constraints.PlanApprove.Tasks <= 0 {
		return n
	}
	return min(n, act.Constraints.PlanApprove.Tasks)
}
