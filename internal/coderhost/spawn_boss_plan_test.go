package coderhost

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/tasks"
)

// A direction the boss of an open-ended run spawns can be approved by the boss within its charter: its task session carries
// the budget carved for it (not "no budget", which counts as unbounded) and is held to the charter's per-ask task limit (not
// the spawn's own cap of 25). Before, every such plan was parked for the person.
func TestTheBossApprovesThePlanOfADirectionItSpawned(t *testing.T) {
	ctx := context.Background()
	r := newBossRig(t, 0, 10)
	n, l := &rNop{}, &rLedger{used: map[string]int64{}, ids: map[string]bool{}}
	lim := ops.AskLimits{SpendMicro: 5_000_000, Tasks: 5, Access: "workspace", Depth: 8}
	e := &ops.Enforcer{Charters: planCharters{lim}, Facts: r.st.NewDoomsdayFacts(), Ledger: l, Auditor: n, Parker: n, Bounds: SpendBounds(), Bosses: treeBosses{r.st.db}}
	r.st.SetDoomsdayRoute(&DoomsdayRoute{Enforcer: e})
	if _, err := r.st.db.Exec(`UPDATE task_sessions SET max_tasks = 100 WHERE id = ?`, r.boss.ID); err != nil { // above the spawn's own cap
		t.Fatal(err)
	}
	boss := NewLeadScope(Caller{ProfileID: "p", ConversationID: "m"}, BindingNone)
	sreq := SessionSpawnRequest{Title: "Docs", Goal: "write the docs", Kind: tasks.SessionKindDirection, Reason: ReasonParallel, BudgetUSD: 1}
	out, err := r.st.SpawnSession(ctx, boss, "p", sreq)
	if errors.Is(err, ErrSpawnAdvice) {
		out, err = r.st.SpawnSession(ctx, boss, "p", sreq)
	}
	if err != nil {
		t.Fatal(err)
	}
	se, err := tasks.NewStore(r.st.db).GetSession(ctx, "p", out.TaskSessionID, runOperator)
	if err != nil {
		t.Fatal(err)
	}
	if se.BudgetUSD != 1 || se.MaxTasks != 5 {
		t.Fatalf("the spawned direction's task session: budget %v, max tasks %d (want the carve 1 and the per-ask limit 5)", se.BudgetUSD, se.MaxTasks)
	}
	if _, err := tasks.NewStore(r.st.db).AddSessionTask(ctx, "p", se.ID, tasks.SessionTaskInput{Title: "one", Acceptance: "a"}, runOperator); err != nil {
		t.Fatal(err)
	}
	pend, err := r.st.BossPendingFor(ctx, boss, "p")
	if err != nil || len(pend.Plans) != 1 || pend.Plans[0].ForPerson {
		t.Fatalf("pending = %+v %v", pend, err)
	}
	got, err := r.st.BossApprovePlan(ctx, boss, "p", se.ID, pend.Plans[0].Rev, pend.Plans[0].Digest)
	if err != nil || got.State != tasks.SessionRunning {
		t.Fatalf("the boss approving its direction's plan: %+v %v (parks %d)", got, err, n.parks)
	}
}
