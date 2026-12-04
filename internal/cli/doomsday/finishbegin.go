package doomsday

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/stop"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// KindFinishDenied is the audit kind of a finish.begin that failed a precondition (note 13.6 section 13: a `denied-attempt`
// row). The finish.* kinds are reserved to the ledger's own writers, so the denial is not one of them.
const KindFinishDenied = "denied-attempt"

// FinishBegin is `finish.begin` (note 13.6 sections 7.1 and 7.2, requirement A3): a boss operation without an approval
// record; its precondition check is its enforcement function. The preconditions are that the generation is running, that
// the charter can finish (it has criteria and a pinned verifier that is distinct from the boss and, where the charter
// names them, from the work roster) and that no person item of the run's own sessions (the boss and every session below
// it) is open: an item of another chat of the profile does not hold the run. A refused call writes a `denied-attempt` row and
// changes nothing.
//
// Accepted, it IS the Stop path with cause=finish: the same marker, intent, revocation and unit end, the same outcomes. The
// run reaches quiescent only when a Stop would; until then the finish waits for cleanup.
//
// It is the operator's `doomsday finish --begin`, the direct path. The boss's finish.begin (the ops allowlist calls it through
// finishBeginner) is BossFinishRequest instead: the same preconditions, then a check of the criteria before the Stop (#1816).
func (e *FinishEngine) FinishBegin(ctx context.Context) (BeginReport, error) {
	run, rep, why, err := e.beginPreconditions(ctx)
	if err != nil || run == nil {
		return rep, err
	}
	if why != "" {
		return e.denyBegin(ctx, *run, rep, why)
	}
	w := e.W
	if w.Tokens == nil {
		return BeginReport{}, errors.New("token revocation is not wired; nothing was begun")
	}
	st := w.Stopper("finish", e.ender())
	report := st.Stop(ctx, uint64(run.Generation), run.CharterID, store.FinishCause)
	rep.Accepted, rep.State = true, string(report.Final)
	if !report.Stopped() { // a best-effort stop prints its lines too: they carry the limit
		rep.Lines = report.Lines() // the run is not quiescent yet: the finish waits for cleanup
	}
	if runEnded(report) {
		rep.Lines = append(rep.Lines, e.endFinishSessions(ctx, *run)...)
	}
	return rep, nil
}

// endFinishSessions is afterStop for a run its finish stopped, once the stop is proven: the boss and the lead sessions of its
// chat are stopped (not closed: the finish's verdict is the ledger's, not the sessions') and the chat gets one message. It is
// idempotent, as afterStop is: only open sessions are ended, and a chat is written to only when one of its sessions was.
func (e *FinishEngine) endFinishSessions(ctx context.Context, run store.Run) []string {
	at := e.W.clock().Now()
	o := StopOutcome{Runs: []RunRef{{CharterID: run.CharterID, Generation: run.Generation}}, MarkerRecorded: true, IntentRecorded: true}
	msg := "Open-ended run stopped for its finish at " + at.UTC().Format("2006-01-02 15:04:05") +
		" UTC: its sessions are stopped while the finish is verified (`doomsday status` shows the finish)."
	return e.W.endRunSessions(ctx, o, "stopped for its finish", msg, at).Lines
}

// beginPreconditions checks what finish.begin needs before anything is begun: a running run (nil run with the refusal in rep
// when there is none), a charter that can finish and no open person item of the run's own tree. why is the first unmet
// precondition ("" when all hold); the caller records it with denyBegin.
func (e *FinishEngine) beginPreconditions(ctx context.Context) (*store.Run, BeginReport, string, error) {
	w := e.W
	runs, err := w.Store.OpenRuns(ctx, w.Profile)
	if err != nil {
		return nil, BeginReport{}, "", fmt.Errorf("the open runs cannot be read, nothing was begun: %w", err)
	}
	var run *store.Run
	for i := range runs {
		if runs[i].State == store.StateRunning {
			run = &runs[i]
		}
	}
	if run == nil {
		return nil, BeginReport{Refused: "there is no running run to finish"}, "", nil
	}
	rep := BeginReport{Generation: run.Generation}
	facts, err := w.Chained().FinishFacts(ctx, w.Profile, run.Generation)
	if err != nil {
		return nil, BeginReport{}, "", fmt.Errorf("the charter of generation %d cannot be read: %w", run.Generation, err)
	}
	if why := facts.Charter.CannotFinish(); why != "" {
		return run, rep, why, nil
	}
	if w.DB == nil {
		return run, rep, "the open person items cannot be read, so a finish cannot be shown to be free of them", nil
	}
	items, err := coderhost.NewStore(w.DB).OpenPersonItems(w.Profile)
	if err == nil {
		items, err = w.runTreeItems(ctx, *run, items)
	}
	if err != nil {
		return run, rep, "the open person items cannot be read: " + err.Error(), nil
	}
	// The item that asks the person to decide the finish does not hold that finish back.
	items = slices.DeleteFunc(items, func(it coderhost.PersonItem) bool { return it.Kind == coderhost.ItemFinishDecide })
	if len(items) > 0 {
		return run, rep, fmt.Sprintf("%d person item(s) are open: answer them first (a finish cannot be begun while one blocks completion)", len(items)), nil
	}
	return run, rep, "", nil
}

// denyBegin records a refused finish.begin as a `denied-attempt` row and returns the refusal. A boss that keeps asking for a
// finish that cannot begin gets the same answer without a new row each time (the count is the stream's own, so it holds
// across the processes that serve boss calls).
func (e *FinishEngine) denyBegin(ctx context.Context, run store.Run, rep BeginReport, why string) (BeginReport, error) {
	w := e.W
	rep.Refused = why
	n, cerr := (AuditCounter{DB: w.DB}).count(ctx, w.Profile, run.Generation, "kind = '"+KindFinishDenied+"'")
	if w.DB != nil && (cerr != nil || n >= ops.MaxParkRows) {
		return rep, nil
	}
	if _, aerr := w.Chained().AppendAudit(ctx, w.Profile, run.Generation, KindFinishDenied, why); aerr != nil {
		rep.Refused += " (and the refusal could not be recorded: " + aerr.Error() + ")"
	}
	return rep, nil
}

// runTreeItems keeps the items of the run's own session tree: the boss's conversation, those of the task sessions below
// it at any depth and those of the coder sessions below any of them. A run with no recorded boss keeps every item of the
// profile, so nothing that might be its own is left out.
func (w Wiring) runTreeItems(ctx context.Context, run store.Run, items []coderhost.PersonItem) ([]coderhost.PersonItem, error) {
	if len(items) == 0 {
		return nil, nil
	}
	boss, ok, err := (BossSource{Wiring: w}).BossOf(ctx, ops.Active{ID: run.CharterID, Generation: run.Generation, Profile: w.Profile})
	if err != nil || !ok {
		return items, err
	}
	rows, err := w.DB.QueryContext(ctx, `WITH RECURSIVE edges(child, parent) AS (
			SELECT c.conversation_id, p.conversation_id FROM task_sessions c JOIN task_sessions p ON p.id = c.parent_session_id
			WHERE c.profile_id = ? AND p.profile_id = ? AND COALESCE(c.conversation_id, '') <> ''
			UNION ALL
			SELECT conversation_id, parent_conversation_id FROM coder_sessions WHERE profile_id = ? AND COALESCE(parent_conversation_id, '') <> ''),
		tree(conv) AS (
			SELECT conversation_id FROM task_sessions WHERE profile_id = ? AND id = ? AND COALESCE(conversation_id, '') <> ''
			UNION
			SELECT e.child FROM edges e JOIN tree t ON e.parent = t.conv)
		SELECT conv FROM tree`, w.Profile, w.Profile, w.Profile, w.Profile, boss)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	in := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		in[c] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []coderhost.PersonItem
	for _, it := range items {
		if in[it.ConversationID] {
			out = append(out, it)
		}
	}
	return out, nil
}

// ender is Wiring.ender with the end configuration's clock set: EndUnit reads cfg.Clock for its escalation windows, and the
// Wiring's own ender leaves it nil, which would panic at the first unit that has a ticket sub-cgroup to end. (Reported;
// wire.go is not this package's file.)
func (e *FinishEngine) ender() stop.Ender {
	w := e.W
	if w.Kernel == nil {
		return notProvenEnder{}
	}
	u := stop.UnitEnder{K: w.Kernel, Dir: w.RunDir, Cfg: stop.EndConfig{Clock: w.clock()}}
	if w.Host != nil {
		u.StopUnit = w.Host.StopUnit
	}
	seq, err := w.Sequencer(context.Background())
	if err != nil {
		return u
	}
	u.Witness = seq.BoundUnits
	return stop.NewWitnessEnder(u, seq)
}
