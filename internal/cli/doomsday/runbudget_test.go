package doomsday

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The run's budget counts the boss, its sessions and the strategy judge.

// bossBudgets is the boss's task-session budget and its coder session's cap.
func bossBudgets(t *testing.T, r *realChat, session int64, conv string) (float64, float64) {
	t.Helper()
	se, err := tasks.NewStore(r.db).GetSession(context.Background(), "p1", session, bossActor)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := coderhost.NewStore(r.db).Budget("p1", conv)
	if err != nil {
		t.Fatal(err)
	}
	return se.BudgetUSD, cb
}

// Both starts give the boss the charter's budget, as the run's budget and as its coder session's cap.
func TestBothStartsGiveTheBossTheChartersBudget(t *testing.T) {
	r := newRealChat(t)
	if out, err := r.start(t); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var session int64
	var conv string
	if err := r.db.QueryRow(`SELECT id, conversation_id FROM task_sessions WHERE profile_id = 'p1' AND doomsday_charter_id <> ''`).Scan(&session, &conv); err != nil {
		t.Fatal(err)
	}
	if tb, cb := bossBudgets(t, r, session, conv); tb != 5 || cb != 5 {
		t.Fatalf("the start from a chat: task budget %v, coder cap %v", tb, cb)
	}

	r = newRealChat(t)
	ref, err := DBChatStart{Open: r.deps.ChatStart().(DBChatStart).Open, Profile: func() string { return "p1" }}.MakeBoss(context.Background(), r.chat, "g")
	if err != nil {
		t.Fatal(err)
	}
	h := fullHashJSON(t, r.rig, r.charter)
	if out, err := run(t, r.deps, "", "start", "--charter", r.charter, "--yes-i-lift", "--hash", h, "--boss-session", itoa(ref.SessionID)); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if tb, cb := bossBudgets(t, r, ref.SessionID, ref.ConversationID); tb != 5 || cb != 5 {
		t.Fatalf("the terminal start: task budget %v, coder cap %v", tb, cb)
	}
	if c, capped, err := coderhost.NewStore(r.db).TurnCap("p1", ref.ConversationID); err != nil || !capped || c != 5 {
		t.Fatalf("the boss's first turn runs under the run's budget: %v %v %v", c, capped, err)
	}
}

// A charter with no ceiling (the start form's "unlimited") gives the boss no budget: its turns stay uncapped.
func TestAnUnlimitedRunStaysUnlimited(t *testing.T) {
	r := newRealChat(t)
	r.charter = writeCharter(t, strings.Replace(finishCharterJSON, `"budget_micro":5000000`, `"no_ceiling":true`, 1))
	ref, err := DBChatStart{Open: r.deps.ChatStart().(DBChatStart).Open, Profile: func() string { return "p1" }}.MakeBoss(context.Background(), r.chat, "g")
	if err != nil {
		t.Fatal(err)
	}
	h := fullHashJSON(t, r.rig, r.charter)
	if out, err := run(t, r.deps, "", "start", "--charter", r.charter, "--yes-i-lift", "--hash", h, "--boss-session", itoa(ref.SessionID)); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if tb, cb := bossBudgets(t, r, ref.SessionID, ref.ConversationID); tb != 0 || cb != 0 {
		t.Fatalf("an unlimited run: task budget %v, coder cap %v", tb, cb)
	}
	if _, err := tasks.NewStore(r.db).AddSessionSpend(context.Background(), "p1", ref.SessionID, 100, "a lot", bossActor); err != nil {
		t.Fatal(err)
	}
	if _, capped, err := coderhost.NewStore(r.db).TurnCap("p1", ref.ConversationID); err != nil || capped {
		t.Fatalf("an unlimited run capped the boss: %v %v", capped, err)
	}
	ms, err := r.w.ModelSpendOf(context.Background())
	if err != nil || ms == nil || ms.SessionBudgetsEnforced || ms.RunBudgetSpent {
		t.Fatalf("the model spend of an unlimited run: %+v %v", ms, err)
	}
}

// capturedExec records the caps the judge's calls ran under.
type capturedExec struct {
	mu   sync.Mutex
	caps []float64
}

func (c *capturedExec) wrap(inner judgeExec) judgeExec {
	return func(ctx context.Context, opts monomind.ExecOptions, on func(monomind.Event)) (*monomind.TurnResult, error) {
		c.mu.Lock()
		c.caps = append(c.caps, opts.BudgetUSD)
		c.mu.Unlock()
		return inner(ctx, opts, on)
	}
}

// Boss turns, a child's carve and a judge call that reported no cost add up to the budget: the judge ran under what was left
// and was charged all of it, the next judge call is not made, the boss's next turn is refused, and the run waits (it is still
// running; the status text says so).
func TestTheRunsBudgetCountsTheBossItsSessionsAndTheJudge(t *testing.T) {
	ce := &capturedExec{}
	r := newStratRigWith(t, finishCharterJSON, ce.wrap, nil)
	ctx := context.Background()
	ts := tasks.NewStore(r.w.DB)
	one := 1.0
	if _, err := ts.UpdateSession(ctx, "p1", r.top, tasks.SessionUpdate{BudgetUSD: &one}, bossActor); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.CreateSession(ctx, "p1", tasks.SessionInput{Title: "planner", Goal: "g", ConversationID: "conv-kid", ParentSessionID: r.top,
		Kind: tasks.SessionKindDirection, BudgetUSD: 0.25, MaxTasks: 1}, bossActor); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.AddSessionSpend(ctx, "p1", r.top, 0.5, "the boss's turns", bossActor); err != nil {
		t.Fatal(err)
	}
	if res, err := r.propose(t, "first direction"); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	r.tickAfter(t, 31*time.Minute)
	if r.judge.n() != 1 || len(ce.caps) != 1 || ce.caps[0] != 0.25 {
		t.Fatalf("the judge's call: %d calls, caps %v (want one under the $0.25 left)", r.judge.n(), ce.caps)
	}
	se, _ := ts.GetSession(ctx, "p1", r.top, bossActor)
	if se.SpentUSD != 0.75 {
		t.Fatalf("the judge's call that reported no cost is charged its cap to the boss: spent %v", se.SpentUSD)
	}
	r.tickAfter(t, 31*time.Minute)
	if r.judge.n() != 1 {
		t.Fatalf("a judge call was made with the run's budget used up: %d calls", r.judge.n())
	}
	if _, _, err := coderhost.NewStore(r.w.DB).TurnCap("p1", "conv-boss"); !errors.Is(err, tasks.ErrRunBudgetSpent) {
		t.Fatalf("the boss's next turn with the run's budget used up: %v", err)
	}
	if run, _ := r.w.Store.GetRun(bg, "p1", 1); run.State != store.StateRunning {
		t.Fatalf("the run was ended by its budget: %s", run.State)
	}
	ms, err := r.w.ModelSpendOf(ctx)
	if err != nil || ms == nil || !ms.SessionBudgetsEnforced || !ms.RunBudgetSpent || ms.RunBudgetMicro != 1_000_000 || ms.RunCommittedMicro != 1_000_000 {
		t.Fatalf("the model spend: %+v %v", ms, err)
	}
	var b bytes.Buffer
	writeModelSpend(&b, ms)
	for _, want := range []string{"counts the boss, its sessions and the judge", "used up", "the run waits", "not stopped"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the status text lacks %q: %s", want, b.String())
		}
	}
}

// Stop ends a judge call in flight: the call's context is the run's, not only the host process's.
func TestStopCancelsAJudgeCallInFlight(t *testing.T) {
	started := make(chan struct{}, 1)
	var sawCancel error
	block := func(judgeExec) judgeExec {
		return func(ctx context.Context, _ monomind.ExecOptions, _ func(monomind.Event)) (*monomind.TurnResult, error) {
			started <- struct{}{}
			select {
			case <-ctx.Done():
				sawCancel = ctx.Err()
				return nil, ctx.Err()
			case <-time.After(20 * time.Second):
				return nil, errors.New("the judge call was not cancelled")
			}
		}
	}
	r := newStratRigWith(t, finishCharterJSON, block, nil)
	if res, err := r.propose(t, "first direction"); err != nil || !res.Accepted {
		t.Fatalf("%+v %v", res, err)
	}
	before, _ := tasks.NewStore(r.w.DB).GetSession(bg, "p1", r.top, bossActor)
	r.clock.Advance(31 * time.Minute)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = r.host.Tick(bg) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the judge was not called")
	}
	at := time.Now()
	if out, err := r.do(t, "stop"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the judge call outlived the Stop")
	}
	if sawCancel == nil || time.Since(at) > 15*time.Second {
		t.Fatalf("the judge call was not cancelled by the Stop: %v", sawCancel)
	}
	after, _ := tasks.NewStore(r.w.DB).GetSession(bg, "p1", r.top, bossActor)
	if after.SpentUSD-before.SpentUSD != 0.5 {
		t.Fatalf("a cancelled call that reported no cost is charged its cap: %v -> %v", before.SpentUSD, after.SpentUSD)
	}
}

// A judge call's charge that fails is logged and retried, and one that keeps failing is logged as not charged.
func TestTheJudgesChargeIsRetriedAndLogged(t *testing.T) {
	back := judgeChargeBackoff
	judgeChargeBackoff = time.Millisecond
	t.Cleanup(func() { judgeChargeBackoff = back })
	var lines []string
	logf := func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a Stop ended the call: its charge still runs
	err := chargeJudge(ctx, func(c context.Context) error {
		calls++
		if c.Err() != nil {
			return c.Err()
		}
		if calls < 3 {
			return errors.New("database is locked")
		}
		return nil
	}, logf, "$0.50 to the boss session #1")
	if err != nil || calls != 3 || len(lines) != 2 || !strings.Contains(lines[0], "retrying") {
		t.Fatalf("err=%v calls=%d lines=%q", err, calls, lines)
	}
	lines, calls = nil, 0
	err = chargeJudge(context.Background(), func(context.Context) error { calls++; return errors.New("database is locked") }, logf, "$0.50 to the boss session #1")
	if err == nil || calls != judgeChargeTries || !strings.Contains(lines[len(lines)-1], "could not be charged") || !strings.Contains(lines[len(lines)-1], "$0.50") {
		t.Fatalf("err=%v calls=%d lines=%q", err, calls, lines)
	}
}

// A boss session that was used before the run (it spent, and so did its coder session) starts the run with the charter's
// whole budget: what it had committed is the run's base, and its coder cap sits on top of what its conversation spent.
func TestAReusedBossStartsTheRunWithTheWholeBudget(t *testing.T) {
	r := newRealChat(t)
	ctx := context.Background()
	ref, err := DBChatStart{Open: r.deps.ChatStart().(DBChatStart).Open, Profile: func() string { return "p1" }}.MakeBoss(ctx, r.chat, "g")
	if err != nil {
		t.Fatal(err)
	}
	ten := 10.0
	ts := tasks.NewStore(r.db)
	if _, err := ts.UpdateSession(ctx, "p1", ref.SessionID, tasks.SessionUpdate{BudgetUSD: &ten}, bossActor); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.AddSessionSpend(ctx, "p1", ref.SessionID, 2, "an earlier use", bossActor); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO coder_session_turn_caps (profile_id, conversation_id, turn_id, cap_usd, started, created_at) VALUES ('p1', ?, 'earlier', 1.5, 1, 'x')`, ref.ConversationID); err != nil {
		t.Fatal(err)
	}
	h := fullHashJSON(t, r.rig, r.charter)
	if out, err := run(t, r.deps, "", "start", "--charter", r.charter, "--yes-i-lift", "--hash", h, "--boss-session", itoa(ref.SessionID)); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	rb, ok, err := ts.RunBudgetOf(ctx, "p1", ref.SessionID)
	if err != nil || !ok || rb.BudgetUSD != 5 || rb.CommittedUSD() != 0 || rb.LeftUSD() != 5 {
		t.Fatalf("the run's budget at its start: %+v %v %v", rb, ok, err)
	}
	if c, capped, err := coderhost.NewStore(r.db).TurnCap("p1", ref.ConversationID); err != nil || !capped || c != 5 {
		t.Fatalf("the boss's first turn: cap %v %v %v, want the whole $5", c, capped, err)
	}
}
