package doomsday

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/coderspend"
	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

// ModelSpend is what the open run's sessions' model turns cost: the boss's, the planners' (direction and research sessions) and
// the doers' (every session below those). It is a DISPLAY of costs that already exist in the chat turns' usage and the host's turn
// caps (internal/coderspend): reading it changes no budget and enforces nothing. It is kept apart from the chain-verified run
// view and from the charter's counters (Spend of the overview: asks and grants), and says so: Enforced is false and
// Authenticated is false (the usage events are rows no MAC covers). What the host does enforce is the run's budget, which
// counts the boss, its sessions and the strategy judge (tasks.RunBudget), turn by turn and call by call, when the charter set
// one (SessionBudgetsEnforced), and the charter's caps on asks and grants.
type ModelSpend struct {
	BossMicro    int64 `json:"boss_micro"`
	PlannerMicro int64 `json:"planner_micro"`
	DoerMicro    int64 `json:"doer_micro"`
	TotalMicro   int64 `json:"total_micro"`
	Sessions     int   `json:"sessions"`
	// Enforced is false: these figures are informational; nothing is capped by them.
	Enforced bool `json:"enforced"`
	// Authenticated is false: the numbers come from usage rows that carry no MAC.
	Authenticated bool `json:"authenticated"`
	// SessionBudgetsEnforced is true when the run has a budget: it caps the boss's next turn and the judge's next call, and
	// each session below the boss runs on what was carved for it. False for a charter with no ceiling.
	SessionBudgetsEnforced bool `json:"session_budgets_enforced"`
	// RunBudgetMicro is the run's budget (0: no ceiling); RunCommittedMicro what is counted against it (the boss's turns, the
	// judge's calls and what the sessions below it hold or spent). RunBudgetSpent: nothing new starts and the run waits.
	RunBudgetMicro    int64 `json:"run_budget_micro"`
	RunCommittedMicro int64 `json:"run_committed_micro"`
	RunBudgetSpent    bool  `json:"run_budget_spent"`
	// BossPaused: the host stopped waking the boss after coderhost.MaxBossIdleWakes wake-ups in a row found nothing new in
	// its run (a person item of kind coderhost.ItemBossPaused). Like RunBudgetSpent it says the run waits.
	BossPaused bool `json:"boss_paused,omitempty"`
}

const maxSpendSessions = 2000

// ModelSpendOf reads the model spend of the profile's open run, or nil when it has none. Read-only.
func (w Wiring) ModelSpendOf(ctx context.Context) (*ModelSpend, error) {
	if w.DB == nil {
		return nil, nil
	}
	rows, err := w.DB.QueryContext(ctx, `WITH RECURSIVE tree(id, parent, kind, conv) AS (
		SELECT s.id, COALESCE(s.parent_session_id, 0), s.kind, s.conversation_id FROM task_sessions s
		JOIN doomsday_runs r ON r.profile = s.profile_id AND r.charter_id = s.doomsday_charter_id AND r.generation = s.doomsday_generation AND r.state <> 'quiescent'
		WHERE s.profile_id = ? AND COALESCE(s.parent_session_id, 0) = 0 AND s.archived_at = '' AND `+coderhost.LeadSessionSQL+`
		UNION ALL
		SELECT c.id, c.parent_session_id, c.kind, c.conversation_id FROM task_sessions c JOIN tree t ON c.parent_session_id = t.id WHERE c.profile_id = ?)
		SELECT id, parent, kind, COALESCE(conv, '') FROM tree LIMIT ?`, w.Profile, w.Profile, maxSpendSessions)
	if err != nil {
		return nil, err
	}
	type member struct {
		id     int64
		parent int64
		kind   string
		conv   string
	}
	var members []member
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.id, &m.parent, &m.kind, &m.conv); err != nil {
			rows.Close()
			return nil, err
		}
		members = append(members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(members) == 0 {
		return nil, err
	}
	ms := &ModelSpend{}
	if err := w.runBudgetOfBoss(ctx, ms); err != nil {
		return nil, err
	}
	for _, m := range members {
		micro, err := sessionMicro(w.DB, w.Profile, m.conv)
		if err != nil {
			return nil, err
		}
		switch {
		case m.parent == 0:
			ms.BossMicro += micro
		case m.kind == tasks.SessionKindDirection || m.kind == tasks.SessionKindResearch:
			ms.PlannerMicro += micro
		default:
			ms.DoerMicro += micro
		}
		ms.Sessions++
	}
	ms.TotalMicro = ms.BossMicro + ms.PlannerMicro + ms.DoerMicro
	return ms, nil
}

// runBudgetOfBoss fills the run's budget from the boss of the open run (BossSource.BossOf), the session the run's budget
// is kept on: another top-level lead of the profile is not it. A run with no recorded boss shows no budget.
func (w Wiring) runBudgetOfBoss(ctx context.Context, ms *ModelSpend) error {
	var act ops.Active
	err := w.DB.QueryRowContext(ctx, `SELECT charter_id, generation FROM doomsday_runs WHERE profile = ? AND state <> 'quiescent' ORDER BY generation DESC LIMIT 1`,
		w.Profile).Scan(&act.ID, &act.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	act.Profile = w.Profile
	boss, ok, err := (BossSource{Wiring: w}).BossOf(ctx, act)
	if err != nil || !ok {
		return err
	}
	rb, ok, err := tasks.NewStore(w.DB).RunBudgetOf(ctx, w.Profile, boss)
	if err != nil {
		return err
	}
	if ok && rb.Bounded() {
		ms.SessionBudgetsEnforced = true
		ms.RunBudgetMicro, ms.RunCommittedMicro = int64(math.Round(rb.BudgetUSD*1e6)), int64(math.Round(rb.CommittedUSD()*1e6))
		ms.RunBudgetSpent = rb.Spent() || rb.Over()
	}
	ms.BossPaused, err = coderhost.NewStore(w.DB).BossWakePaused(w.Profile, boss)
	return err
}

func sessionMicro(db *sql.DB, profile, conv string) (int64, error) {
	if conv == "" {
		return 0, nil
	}
	usd, err := coderspend.Spent(db, profile, conv)
	if err != nil {
		return 0, err
	}
	return int64(math.Round(usd * 1e6)), nil
}

// writeModelSpend prints the model spend with its labels: it is the line `status` and `overview` add to their text.
func writeModelSpend(w io.Writer, ms *ModelSpend) {
	if ms == nil {
		return
	}
	if ms.BossPaused {
		fmt.Fprintf(w, "the boss is paused: %d wake-ups in a row found nothing new in its run, so the host stopped waking it; it is woken again when a session below it moves or when you steer it (press Stop to end the run)\n",
			coderhost.MaxBossIdleWakes)
	}
	fmt.Fprintf(w, "model turns (informational, not enforced, not authenticated): %d micro in %d sessions: boss %d, planners %d, doers %d\n",
		ms.TotalMicro, ms.Sessions, ms.BossMicro, ms.PlannerMicro, ms.DoerMicro)
	if !ms.SessionBudgetsEnforced {
		fmt.Fprintln(w, "  the run has no budget of its own (the charter chose no ceiling); the charter's caps count asks and grants only")
		return
	}
	fmt.Fprintf(w, "  enforced separately: the run's budget of %d micro counts the boss, its sessions and the judge (%d micro counted); the charter's caps count asks and grants only\n",
		ms.RunBudgetMicro, ms.RunCommittedMicro)
	if ms.RunBudgetSpent {
		fmt.Fprintln(w, "  the run's budget is used up: nothing new starts and the run waits; it is not stopped by this (press Stop to end it)")
	}
}
