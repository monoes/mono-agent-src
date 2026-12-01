//go:build !windows

package workflowrun

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/evaluation"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/workflow"
)

// seedReviews stores a waiting run holding a send (the user's to decide), a waiting parent of it, and a
// waiting run whose one review sends nothing.
func seedReviews(t *testing.T) (*testConfig, *storage.Database) {
	t.Helper()
	cfg, db := seedExecutionDB(t)
	linkSubflowRuns(t, db.DB,
		map[string]string{"ex-send": "WAITING", "ex-parent": "WAITING", "ex-plain": "WAITING"},
		[][2]string{{"ex-parent", "ex-send"}})
	for _, row := range [][3]string{
		{"send-1", "ex-send", `{"kind":"send"}`},
		{"node-s", "ex-send", `{"outbound":false}`},
		{"node-p", "ex-plain", `{"outbound":false}`},
	} {
		if _, err := db.DB.Exec(`INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, node_config, profile_id)
			VALUES (?, ?, 'w1', ?, 'Review', 'pending', ?, 'default')`, row[0], row[1], row[0], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	return cfg, db
}

func reviewStatus(t *testing.T, db *storage.Database, id string) (st string) {
	t.Helper()
	if err := db.DB.QueryRow(`SELECT status FROM hil_pending WHERE id = ?`, id).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// `workflow cancel` from an agent, the chat, a workflow's process or a coder turn rejects no review only
// the user decides: it is refused as a whole, as MCP's workflow_cancel is. A run whose reviews the caller
// could reject is still cancelled.
func TestWorkflowCancelRefusesAnAgentTheUsersReviews(t *testing.T) {
	callers := map[string]func(t *testing.T){
		"chat":             func(t *testing.T) { t.Setenv(browserctl.EnvAICaller, "chat") },
		"workflow process": func(t *testing.T) { t.Setenv(workflow.EnvWorkflowRun, "e-x") },
		"coder turn": func(t *testing.T) {
			opgate.SetForTest(t, func(bool) string { return "this process runs inside a coder turn" })
		},
		"unplaced": func(t *testing.T) {
			opgate.SetForTest(t, func(bool) string { return opgate.UnplacedPrefix + "database is locked)" })
		},
	}
	for name, mark := range callers {
		t.Run(name, func(t *testing.T) {
			cfg, db := seedReviews(t)
			for _, k := range operator.MarkerEnv() {
				t.Setenv(k, "")
			}
			mark(t)
			for _, exec := range []string{"ex-send", "ex-parent"} {
				_, err := cancelJSON(t, cfg, exec)
				if err == nil || !strings.Contains(err.Error(), "send-1") || exitCode(err) != 3 {
					t.Errorf("cancel %s: %v (exit %d), want the send's operator-only refusal", exec, err, exitCode(err))
				}
				for _, id := range []string{"ex-send", "ex-parent"} {
					if st, _ := executionStatus(t, db, id); st != "WAITING" {
						t.Errorf("cancel %s: %s = %s, want WAITING", exec, id, st)
					}
				}
				if reviewStatus(t, db, "send-1") != "pending" || reviewStatus(t, db, "node-s") != "pending" {
					t.Errorf("cancel %s rejected a review", exec)
				}
			}
			res, err := cancelJSON(t, cfg, "ex-plain")
			if err != nil || res.Status != "CANCELLED" || reviewStatus(t, db, "node-p") != "rejected" || reviewStatus(t, db, "send-1") != "pending" {
				t.Errorf("cancel of a run with the caller's own reviews: %+v, %v", res, err)
			}
		})
	}
}

// The user's own terminal cancels any run and rejects its reviews, a send included.
func TestWorkflowCancelByTheUserRejectsEveryReview(t *testing.T) {
	cfg, db := seedReviews(t)
	opgate.SetForTest(t, func(bool) string { return "" })
	if res, err := cancelJSON(t, cfg, "ex-parent"); err != nil || res.Status != "CANCELLED" {
		t.Fatalf("cancel: %+v, %v", res, err)
	}
	if reviewStatus(t, db, "send-1") != "rejected" || reviewStatus(t, db, "node-s") != "rejected" {
		t.Error("the user's cancel left a review pending")
	}
}

// recordingEngine is an evaluation engine that only records its cancels.
type recordingEngine struct {
	evaluation.Engine
	record func(id string)
}

func (r recordingEngine) CancelExecution(id string) { r.record(id) }

// An evaluation an agent runs cancels a case that paused for a person; a review only the user decides
// is left pending, and its run waiting.
func TestEvaluationUnderAnAgentLeavesTheUsersReviewsPending(t *testing.T) {
	cfg, db := seedReviews(t)
	d := testDeps(cfg)
	var cancelled []string
	eng := recordingEngine{record: func(id string) { cancelled = append(cancelled, id) }}

	opgate.SetForTest(t, func(bool) string { return "this process runs inside a coder turn" })
	guarded := d.evaluationEngine(context.Background(), db.DB, eng)
	for _, id := range []string{"ex-send", "ex-parent", "ex-plain"} {
		guarded.CancelExecution(id)
	}
	if strings.Join(cancelled, ",") != "ex-plain" {
		t.Errorf("an agent's evaluation cancelled %v, want ex-plain alone", cancelled)
	}

	opgate.SetForTest(t, func(bool) string { return "" })
	cancelled = nil
	d.evaluationEngine(context.Background(), db.DB, eng).CancelExecution("ex-send")
	if strings.Join(cancelled, ",") != "ex-send" {
		t.Errorf("the user's evaluation cancelled %v, want ex-send", cancelled)
	}
}
