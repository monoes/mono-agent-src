// Package missionrecord builds the record of one run, a mission or an open-ended run, from the app's own rows: the
// run's task sessions (the session given and every session below it), their tasks and events, and the chat turns and
// tool events of their conversations. Nothing is counted while the run works: every figure is read back from what the
// app stored, so the record of a run is the same whoever asks and whenever.
package missionrecord

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/ai/chatevents"
)

// The roles of CostUSD.
const (
	RoleLead     = "lead"
	RoleWorker   = "worker"
	RoleVerifier = "verifier"
	RoleBoss     = "boss"
	RoleJudge    = "judge"
)

// Spend notes that name their role (the rest is a worker's). The lead's and the judge's are written by
// dynorg.ChargeLeadTurn and the strategy engine; a verifier's run is charged under VerifierSpendPrefix.
const (
	leadSpendNote       = "the lead's turn"
	judgeSpendNote      = "the strategy judge's call"
	VerifierSpendPrefix = "verifier "
)

// Queryer is what Build reads through: a *sql.DB or a transaction.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// treeCTE is the session and every session below it (parameters: profile, session, profile).
const treeCTE = `WITH RECURSIVE tree(id) AS (SELECT id FROM task_sessions WHERE profile_id = ? AND id = ?
	UNION ALL SELECT c.id FROM task_sessions c JOIN tree t ON c.parent_session_id = t.id WHERE c.profile_id = ?) `

// Build reads the record of the run whose top session is session. now ends a run that is still open.
func Build(ctx context.Context, q Queryer, profileID string, session int64, now time.Time) (chatevents.RunRecord, error) {
	rec := chatevents.RunRecord{SessionID: session, ToolErrors: map[string]int{},
		CostUSD: map[string]float64{RoleLead: 0, RoleWorker: 0, RoleVerifier: 0, RoleBoss: 0, RoleJudge: 0}}
	tree := []any{profileID, session, profileID}
	var state, created, charter string
	var generation int64
	var parent sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT state, created_at, COALESCE(doomsday_charter_id, ''), COALESCE(doomsday_generation, 0), parent_session_id
		FROM task_sessions WHERE profile_id = ? AND id = ?`, profileID, session).Scan(&state, &created, &charter, &generation, &parent)
	if err != nil {
		return rec, fmt.Errorf("missionrecord: session #%d: %w", session, err)
	}
	start, err := parseStamp(created)
	if err != nil {
		return rec, err
	}
	boss := charter != "" && !parent.Valid
	if err := readSpend(ctx, q, tree, boss, session, &rec); err != nil {
		return rec, err
	}
	if rec.GoalReached, rec.Retries, err = readTasks(ctx, q, tree, session, state); err != nil {
		return rec, err
	}
	changes, err := readChanges(ctx, q, tree)
	if err != nil {
		return rec, err
	}
	open := state == "draft" || state == "running" || state == "paused"
	if boss {
		run, err := readRun(ctx, q, profileID, charter, generation)
		if err != nil {
			return rec, err
		}
		rec.GoalReached = rec.GoalReached || run.finished
		// The boss's request for the host's finish check is a change of the run: the stop comes with the check, after
		// the turn that asked for it.
		asked, err := readFinishRequests(ctx, q, profileID, generation)
		if err != nil {
			return rec, err
		}
		if len(asked) > 0 {
			changes = append(changes, asked...)
			sort.Slice(changes, func(i, j int) bool { return changes[i].Before(changes[j]) })
		}
		if run.ended {
			// The boss's session stays open after its run stopped or began its finish; the run is over all the same, and
			// the stop is a change of the run (the boss's finish.begin, or the operator's stop).
			open = false
			if !run.endedAt.IsZero() {
				changes = append(changes, run.endedAt)
				sort.Slice(changes, func(i, j int) bool { return changes[i].Before(changes[j]) })
			}
		}
	}
	end := now.UTC()
	if !open && len(changes) > 0 {
		end = changes[len(changes)-1]
	}
	rec.LongestStallSeconds = longestStall(start, changes, end)
	err = readTurns(ctx, q, profileID, tree, start, now.UTC(), changes, &rec)
	return rec, err
}

// openRun is what the record reads of an open-ended run: whether it is no longer running and since when, and whether its
// finish committed (the operator verified every criterion: the run's goal is reached).
type openRun struct {
	ended    bool
	endedAt  time.Time
	finished bool
}

// readRun reads the open-ended run the boss's session is stamped with. A run with no row is one that never entered.
func readRun(ctx context.Context, q Queryer, profileID, charter string, generation int64) (openRun, error) {
	var out openRun
	var state string
	var intentAt int64
	err := q.QueryRowContext(ctx, `SELECT state, intent_at FROM doomsday_runs WHERE profile = ? AND generation = ? AND charter_id = ?`,
		profileID, generation, charter).Scan(&state, &intentAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("missionrecord: the run: %w", err)
	}
	out.ended = state != "running"
	if intentAt > 0 {
		out.endedAt = time.Unix(intentAt, 0).UTC()
	}
	var commits int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind = 'finish.commit'`,
		profileID, generation).Scan(&commits); err != nil {
		return out, fmt.Errorf("missionrecord: the run's finish: %w", err)
	}
	out.finished = commits > 0
	return out, nil
}

// FinishRequestKind is the audit row of a boss's request for the host's finish check (doomsday.KindFinishRequest): payload
// "round=N at=UNIX subject=PATH".
const FinishRequestKind = "finish-check-request"

// readFinishRequests reads when the boss of the run asked for the host's finish check, from the requests' own times.
func readFinishRequests(ctx context.Context, q Queryer, profileID string, generation int64) ([]time.Time, error) {
	rows, err := q.QueryContext(ctx, `SELECT payload FROM doomsday_audit WHERE profile = ? AND generation = ? AND kind = ?`,
		profileID, generation, FinishRequestKind)
	if err != nil {
		return nil, fmt.Errorf("missionrecord: the run's finish requests: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		for _, f := range strings.Fields(payload) {
			if v, ok := strings.CutPrefix(f, "at="); ok {
				if at, err := strconv.ParseInt(v, 10, 64); err == nil && at > 0 {
					out = append(out, time.Unix(at, 0).UTC())
				}
				break
			}
		}
	}
	return out, rows.Err()
}

// readSpend sums the spend events of the tree by role.
func readSpend(ctx context.Context, q Queryer, tree []any, boss bool, top int64, rec *chatevents.RunRecord) error {
	rows, err := q.QueryContext(ctx, treeCTE+`SELECT session_id, note FROM task_session_events WHERE kind = 'spend' AND session_id IN (SELECT id FROM tree)`, tree...)
	if err != nil {
		return fmt.Errorf("missionrecord: spend: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sid int64
		var note string
		if err := rows.Scan(&sid, &note); err != nil {
			return err
		}
		amount, rest, ok := strings.Cut(note, " ")
		usd, perr := strconv.ParseFloat(strings.TrimPrefix(amount, "$"), 64)
		if !ok || perr != nil {
			continue // not a figure this record can read
		}
		rec.CostUSD[spendRole(rest, boss && sid == top)] += usd
	}
	return rows.Err()
}

// spendRole names the role a spend note is for; the lead of the run's top session is its boss when the run is
// open-ended.
func spendRole(note string, bossSession bool) string {
	switch {
	case note == leadSpendNote && bossSession:
		return RoleBoss
	case note == leadSpendNote:
		return RoleLead
	case note == judgeSpendNote:
		return RoleJudge
	case strings.HasPrefix(note, VerifierSpendPrefix):
		return RoleVerifier
	}
	// a reservation's charge names the worker it was for: a verifier's is v<session>-t<task>
	if _, ref, ok := strings.Cut(note, " of "); ok && strings.HasPrefix(note, "(reservation #") && strings.HasPrefix(ref, "v") {
		return RoleVerifier
	}
	return RoleWorker
}

// readTasks sums the retries of the tree's tasks and says whether the goal is reached: the top session closed as
// done, or still running with every task of it settled (done, or verified in review and not blocked), the point
// where the mission proposes its close.
func readTasks(ctx context.Context, q Queryer, tree []any, top int64, state string) (bool, int, error) {
	rows, err := q.QueryContext(ctx, treeCTE+`SELECT session_id, status, verified, blocked, kind, retries FROM tasks WHERE session_id IN (SELECT id FROM tree)`, tree...)
	if err != nil {
		return false, 0, fmt.Errorf("missionrecord: tasks: %w", err)
	}
	defer rows.Close()
	retries, own, settled := 0, 0, 0
	for rows.Next() {
		var sid int64
		var status, kind string
		var verified, blocked bool
		var n int
		if err := rows.Scan(&sid, &status, &verified, &blocked, &kind, &n); err != nil {
			return false, 0, err
		}
		retries += n
		if sid != top || kind == "epic" {
			continue
		}
		own++
		if status == "done" || status == "review" && verified && !blocked {
			settled++
		}
	}
	if err := rows.Err(); err != nil {
		return false, 0, err
	}
	return state == "done" || state == "running" && own > 0 && settled == own, retries, nil
}

// readChanges is every time something of the tree changed, spend aside, in order.
func readChanges(ctx context.Context, q Queryer, tree []any) ([]time.Time, error) {
	rows, err := q.QueryContext(ctx, treeCTE+`SELECT at FROM task_session_events WHERE kind <> 'spend' AND session_id IN (SELECT id FROM tree)
		UNION ALL SELECT e.at FROM task_events e JOIN tasks t ON t.id = e.task_id WHERE t.session_id IN (SELECT id FROM tree)`, tree...)
	if err != nil {
		return nil, fmt.Errorf("missionrecord: events: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var at string
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		if t, err := parseStamp(at); err == nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out, rows.Err()
}

// longestStall is the longest gap between start, the changes and end.
func longestStall(start time.Time, changes []time.Time, end time.Time) int64 {
	var longest time.Duration
	prev := start
	for _, t := range append(append([]time.Time{}, changes...), end) {
		if d := t.Sub(prev); d > longest {
			longest = d
		}
		if t.After(prev) {
			prev = t
		}
	}
	return int64(longest / time.Second)
}

type turnRow struct {
	id         string
	start, end time.Time
}

// readTurns counts the turns of the tree's conversations that ended after the run began, the turns in which nothing
// changed, and the failed tool calls of those turns by tool name.
func readTurns(ctx context.Context, q Queryer, profileID string, tree []any, start, now time.Time, changes []time.Time, rec *chatevents.RunRecord) error {
	rows, err := q.QueryContext(ctx, treeCTE+`SELECT t.id, t.status, t.created_at, t.updated_at FROM ai_chat_turns t
		WHERE t.profile_id = ? AND t.prompt <> '' AND t.conversation_id IN (SELECT conversation_id FROM task_sessions
		WHERE id IN (SELECT id FROM tree) AND COALESCE(conversation_id, '') <> '') ORDER BY t.created_at, t.id`, append(append([]any{}, tree...), profileID)...)
	if err != nil {
		return fmt.Errorf("missionrecord: turns: %w", err)
	}
	var turns []turnRow
	for rows.Next() {
		var id, status, c, u string
		if err := rows.Scan(&id, &status, &c, &u); err != nil {
			rows.Close()
			return err
		}
		tr := turnRow{id: id}
		tr.start, _ = parseStamp(c)
		if tr.end, _ = parseStamp(u); status == "active" {
			tr.end = now
		}
		if tr.end.Before(start) {
			continue // a turn of the conversation before the run
		}
		turns = append(turns, tr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rec.Turns = len(turns)
	for _, tr := range turns {
		if !changedWithin(changes, tr.start, tr.end) {
			rec.IdleWakes++
		}
		if err := readToolErrors(ctx, q, profileID, tr.id, rec.ToolErrors); err != nil {
			return err
		}
	}
	return nil
}

// changedWithin says whether a change falls in [from, to], at the second the rows keep.
func changedWithin(changes []time.Time, from, to time.Time) bool {
	from = from.Truncate(time.Second)
	for _, t := range changes {
		if !t.Before(from) && !t.After(to) {
			return true
		}
	}
	return false
}

// readToolErrors adds the failed tool calls of a turn (the lead's and its workers') by tool name.
func readToolErrors(ctx context.Context, q Queryer, profileID, turn string, out map[string]int) error {
	rows, err := q.QueryContext(ctx, `SELECT type, payload FROM ai_chat_events WHERE profile_id = ? AND turn_id = ?
		AND type IN (?, ?) ORDER BY seq`, profileID, turn, string(chatevents.EventToolStarted), string(chatevents.EventToolCompleted))
	if err != nil {
		return fmt.Errorf("missionrecord: tool events: %w", err)
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var typ, payload string
		if err := rows.Scan(&typ, &payload); err != nil {
			return err
		}
		var p struct {
			AgentID string `json:"agentId"`
			CallID  string `json:"callId"`
			Name    string `json:"name"`
			OK      *bool  `json:"ok"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil {
			continue
		}
		key := p.AgentID + "/" + p.CallID
		if typ == string(chatevents.EventToolStarted) {
			names[key] = p.Name
			continue
		}
		if p.OK != nil && !*p.OK {
			name := names[key]
			if name == "" {
				name = "unknown"
			}
			out[name]++
		}
	}
	return rows.Err()
}

func parseStamp(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("missionrecord: a time %q: %w", s, err)
	}
	return t.UTC(), nil
}
