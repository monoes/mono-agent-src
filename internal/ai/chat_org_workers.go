package ai

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// Dynamic-org workers kept per conversation (#230, migration 060): the
// turn process saves each worker after its runs, and a later turn loads
// the latest ones as idle veterans its lead can message.

// OrgWorker is one worker kept for a conversation's later turns.
type OrgWorker struct {
	AgentID    string   `json:"agent_id"`
	ParentID   string   `json:"parent_id,omitempty"`
	TurnID     string   `json:"turn_id"`
	Role       string   `json:"role"`
	AgentType  string   `json:"agent_type,omitempty"`
	Category   string   `json:"category,omitempty"`
	Access     string   `json:"access"`
	Skills     []string `json:"skills,omitempty"`
	Runtime    string   `json:"runtime"`
	Model      string   `json:"model,omitempty"`
	Effort     string   `json:"effort,omitempty"`
	SessionID  string   `json:"session_id,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	Report     string   `json:"report,omitempty"`
	Outcome    string   `json:"outcome,omitempty"`
	AllowSpawn bool     `json:"allow_spawn,omitempty"`
	// Builtin and Purposes are what the purpose sets saw at staffing (migration
	// 145): whether the role was built-in, and the purposes that limited it
	// (comma-separated). A row from an older build has neither.
	Builtin   bool   `json:"builtin,omitempty"`
	Purposes  string `json:"purposes,omitempty"`
	UpdatedAt string `json:"updated_at"`
	// MissionSession and MissionTask are the mission task the worker worked (0: none), so the
	// operator can retire it (tasks.RetireWorker, migration 147).
	MissionSession int64 `json:"mission_session,omitempty"`
	MissionTask    int64 `json:"mission_task,omitempty"`
	// MissionClaims is the claim number of the task the worker started under (migration 147).
	MissionClaims int64 `json:"mission_claims,omitempty"`
	// CostSession is the claude session of the worker's last reported cost, CostUSD the total it had reached and
	// CostModels its token counters (migration 174). All are empty for a worker that reported no claude cost.
	CostSession string                                `json:"cost_session,omitempty"`
	CostUSD     float64                               `json:"cost_usd,omitempty"`
	CostModels  map[string]chatevents.CoderModelUsage `json:"cost_models,omitempty"`
	// SinceTurn is the turn the worker first ran in (migration 178): re-engaged in a later turn, it is still the
	// author of the cards it made then. "" for a worker stored before it.
	SinceTurn string `json:"since_turn,omitempty"`
}

// OrgWorkerRetired is the outcome of a worker the operator retired: its session is dropped and it
// is never given one again, so the lead cannot resume it. Its report stays.
const OrgWorkerRetired = "retired"

// orgWorkerTime sorts as text: fixed width, to the nanosecond, so the
// workers of one turn keep their order.
const orgWorkerTime = "2006-01-02T15:04:05.000000000Z"

// SaveOrgWorker stores (or replaces) a conversation's worker. An empty
// report or session keeps the stored one: a run that failed before it
// reported still leaves the worker something to continue from.
func (s *AIStore) SaveOrgWorker(profileID, conversationID string, w OrgWorker) error {
	if profileID == "" {
		return ErrProfileRequired
	}
	skills, _ := json.Marshal(orEmptyList(w.Skills))
	allow := 0
	if w.AllowSpawn {
		allow = 1
	}
	builtin := 0
	if w.Builtin {
		builtin = 1
	}
	costModels := ""
	if len(w.CostModels) > 0 {
		b, err := json.Marshal(w.CostModels)
		if err != nil {
			return fmt.Errorf("save org worker %s: %w", w.AgentID, err)
		}
		costModels = string(b)
	}
	_, err := s.db.Exec(`INSERT INTO ai_chat_org_workers
		(profile_id, conversation_id, agent_id, parent_id, turn_id, role, agent_type, category, access, skills,
		 runtime, model, effort, session_id, cwd, report, outcome, allow_spawn, builtin, purposes, updated_at, mission_session, mission_task, mission_claims,
		 cost_session, cost_usd, cost_models, since_turn)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(conversation_id, agent_id) DO UPDATE SET
		parent_id = excluded.parent_id, turn_id = excluded.turn_id, role = excluded.role, agent_type = excluded.agent_type,
		category = excluded.category, access = excluded.access, skills = excluded.skills, runtime = excluded.runtime,
		model = excluded.model, effort = excluded.effort,
		session_id = CASE WHEN (ai_chat_org_workers.outcome = 'retired' AND excluded.mission_session = ai_chat_org_workers.mission_session AND excluded.mission_task = ai_chat_org_workers.mission_task AND excluded.mission_claims <= ai_chat_org_workers.mission_claims) THEN '' WHEN excluded.session_id = '' THEN ai_chat_org_workers.session_id ELSE excluded.session_id END,
		cwd = excluded.cwd,
		report = CASE WHEN excluded.report = '' THEN ai_chat_org_workers.report ELSE excluded.report END,
		outcome = CASE WHEN (ai_chat_org_workers.outcome = 'retired' AND excluded.mission_session = ai_chat_org_workers.mission_session AND excluded.mission_task = ai_chat_org_workers.mission_task AND excluded.mission_claims <= ai_chat_org_workers.mission_claims) THEN 'retired' ELSE excluded.outcome END,
		allow_spawn = excluded.allow_spawn, builtin = excluded.builtin, purposes = excluded.purposes, updated_at = excluded.updated_at,
		mission_session = excluded.mission_session, mission_task = excluded.mission_task, mission_claims = excluded.mission_claims,
		cost_session = excluded.cost_session, cost_usd = excluded.cost_usd, cost_models = excluded.cost_models, since_turn = excluded.since_turn
		WHERE profile_id = excluded.profile_id`,
		profileID, conversationID, w.AgentID, w.ParentID, w.TurnID, w.Role, w.AgentType, w.Category, w.Access, string(skills),
		w.Runtime, w.Model, w.Effort, w.SessionID, w.Cwd, w.Report, w.Outcome, allow, builtin, w.Purposes,
		time.Now().UTC().Format(orgWorkerTime), w.MissionSession, w.MissionTask, w.MissionClaims, w.CostSession, w.CostUSD, costModels, w.SinceTurn)
	if err != nil {
		return fmt.Errorf("save org worker %s: %w", w.AgentID, err)
	}
	if w.MissionTask != 0 {
		return s.endIfRetired(profileID, conversationID, w.AgentID)
	}
	return nil
}

// endIfRetired ends the stored worker if the operator retired its mission task at a claim number
// that covers the worker (its own or a later one) (tasks.RetireWorker, tasks.Store.WorkerRetired). It runs after the row is
// written: a retirement committed before the write is seen here, and one committed after it ends
// the row itself, so a worker whose hand-off was stored late cannot slip through between the two.
func (s *AIStore) endIfRetired(profileID, conversationID, agentID string) error {
	_, err := s.db.Exec(`UPDATE ai_chat_org_workers SET session_id = '', outcome = ?
		WHERE profile_id = ? AND conversation_id = ? AND agent_id = ? AND mission_task > 0
		AND EXISTS (SELECT 1 FROM task_session_events e
			WHERE e.session_id = ai_chat_org_workers.mission_session AND e.kind = 'worker_retired'
			AND e.note LIKE 'task #' || ai_chat_org_workers.mission_task || ' (claims: %'
			AND CAST(substr(e.note, instr(e.note, 'claims: ') + 8) AS INTEGER) >= ai_chat_org_workers.mission_claims)`,
		OrgWorkerRetired, profileID, conversationID, agentID)
	if err != nil {
		return fmt.Errorf("end a retired org worker %s: %w", agentID, err)
	}
	return nil
}

// ListOrgWorkers returns a conversation's latest limit workers (0 = all),
// oldest first.
func (s *AIStore) ListOrgWorkers(profileID, conversationID string, limit int) ([]OrgWorker, error) {
	if profileID == "" {
		return nil, ErrProfileRequired
	}
	if limit <= 0 {
		limit = -1
	}
	rows, err := s.db.Query(`SELECT agent_id, parent_id, turn_id, role, agent_type, category, access, skills,
		runtime, model, effort, session_id, cwd, report, outcome, allow_spawn, builtin, purposes, updated_at, mission_session, mission_task, mission_claims,
		cost_session, cost_usd, cost_models, since_turn
		FROM ai_chat_org_workers WHERE profile_id = ? AND conversation_id = ?
		ORDER BY updated_at DESC, agent_id DESC LIMIT ?`, profileID, conversationID, limit)
	if err != nil {
		return nil, fmt.Errorf("list org workers: %w", err)
	}
	defer rows.Close()
	var out []OrgWorker
	for rows.Next() {
		var w OrgWorker
		var skills, models string
		var allow, builtin int
		if err := rows.Scan(&w.AgentID, &w.ParentID, &w.TurnID, &w.Role, &w.AgentType, &w.Category, &w.Access, &skills,
			&w.Runtime, &w.Model, &w.Effort, &w.SessionID, &w.Cwd, &w.Report, &w.Outcome, &allow, &builtin, &w.Purposes, &w.UpdatedAt, &w.MissionSession, &w.MissionTask, &w.MissionClaims,
			&w.CostSession, &w.CostUSD, &models, &w.SinceTurn); err != nil {
			return nil, fmt.Errorf("read org worker: %w", err)
		}
		_ = json.Unmarshal([]byte(skills), &w.Skills)
		if json.Unmarshal([]byte(models), &w.CostModels) != nil {
			w.CostModels = nil // none stored, or unreadable: nothing to compare with
		}
		w.AllowSpawn, w.Builtin = allow != 0, builtin != 0
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list org workers: %w", err)
	}
	slices.Reverse(out)
	return out, nil
}

func orEmptyList(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// OrgWorkerIDs are the ids of every worker stored for the conversation, however many a turn loads: the ids a new worker
// of the next turn must not take.
func (s *AIStore) OrgWorkerIDs(profileID, conversationID string) ([]string, error) {
	if profileID == "" {
		return nil, ErrProfileRequired
	}
	rows, err := s.db.Query(`SELECT agent_id FROM ai_chat_org_workers WHERE profile_id = ? AND conversation_id = ?`, profileID, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list org worker ids: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read org worker id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
