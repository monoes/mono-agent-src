package org

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/workflow"
)

// runWatch is the org run a paused org.run node waits on, kept in the node's
// state by org name and, when the node runs once per item, item. `org status`
// keeps the last run's closed_by until the next start, so an end only counts
// for this run.
type runWatch struct {
	Org   string    `json:"org"`
	Item  string    `json:"item,omitempty"`  // the item's key when run once per item
	Index int       `json:"index,omitempty"` // the loop iteration ($runIndex) it belongs to
	Run   string    `json:"run,omitempty"`   // "" until the run this node started shows up
	Prev  string    `json:"prev,omitempty"`  // the org's last run before this node started one
	Since time.Time `json:"since"`           // when this node started it
	At    int64     `json:"at,omitempty"`    // the node record (one run of the node) it was last saved in
	Fails int       `json:"fails,omitempty"` // runs that ended without completing
	Err   string    `json:"err,omitempty"`   // set once Run ended without completing
}

// startGrace bounds the wait for a started run to show up in `org status`
// (monomind gives no run id at start; `org serve` records it a little later).
const startGrace = 5 * time.Minute

func runWatches(ctx context.Context) map[string]*runWatch {
	m := map[string]*runWatch{}
	_ = json.Unmarshal(workflow.NodeStateFromContext(ctx), &m) // none or unreadable: empty
	return m
}

func watchKey(orgName, item string) string {
	if item == "" {
		return orgName
	}
	return orgName + "\n" + item
}

// loadRunWatch is the node's saved watch, or nil when it has none for this
// org, item and loop iteration.
func loadRunWatch(ctx context.Context, orgName, item string, index int) *runWatch {
	if w := runWatches(ctx)[watchKey(orgName, item)]; w != nil && w.Index == index {
		return w
	}
	return nil
}

// saveRunWatch keeps w for the node's next run. Outside an execution there is
// no next run, so there is nothing to keep.
func saveRunWatch(ctx context.Context, w *runWatch) {
	m := runWatches(ctx)
	m[watchKey(w.Org, w.Item)] = w
	_ = workflow.SetNodeState(ctx, m)
}

// dropEarlierPasses forgets the watches of the node's earlier passes. A record
// before this one that ended, rather than paused, closed a pass: the next
// iteration of a loop, inner or outer, must not find the last one's runs.
// ($runIndex counts the innermost loop only.)
func dropEarlierPasses(ctx context.Context, at int64, before string) {
	if before != "SUCCESS" && before != "FAILED" && before != "SKIPPED" {
		return
	}
	m := runWatches(ctx)
	n := len(m)
	for key, w := range m {
		if w.At != at {
			delete(m, key)
		}
	}
	switch {
	case len(m) == n:
	case len(m) == 0:
		_ = workflow.SetNodeState(ctx, nil)
	default:
		_ = workflow.SetNodeState(ctx, m)
	}
}

// nodeRecords is the id of the node's record for this run of it, and the
// status of the record before: PAUSED when this run resumes that pause. Zero
// values when there is none. The engine's retries share one record.
func nodeRecords(ctx context.Context, db *sql.DB, executionID, nodeID string) (at int64, before string) {
	if db == nil {
		return 0, ""
	}
	_ = db.QueryRowContext(ctx, `SELECT rowid FROM workflow_execution_nodes
		WHERE execution_id = ? AND node_id = ? ORDER BY rowid DESC LIMIT 1`, executionID, nodeID).Scan(&at)
	_ = db.QueryRowContext(ctx, `SELECT status FROM workflow_execution_nodes
		WHERE execution_id = ? AND node_id = ? ORDER BY rowid DESC LIMIT 1 OFFSET 1`, executionID, nodeID).Scan(&before)
	return at, before
}

// end records that the watched run ended without completing, with err: the
// node's retry starts a new run, a later resume gets err again. The error is
// permanent when retry is false or the node has had its max_retries new runs
// (the engine counts retries afresh after each pause).
func (w *runWatch) end(ctx context.Context, maxRetries int, retry bool, err error) error {
	w.Err = err.Error()
	w.Fails++
	saveRunWatch(ctx, w)
	if !retry || w.Fails > maxRetries {
		return workflow.Permanent(err)
	}
	return err
}

func errNoRunID(orgName string) error {
	return fmt.Errorf("org.run (%s): monomind reports no run id in org status, so this run cannot be told from an earlier one; update monomind", orgName)
}

// follow checks the watched run and pauses until it has ended.
func (w *runWatch) follow(ctx context.Context, root string, input workflow.NodeInput, outputKey string, st orgStatus, maxRetries int) ([]workflow.NodeOutput, error) {
	// A run stopped by hand is not started again.
	ended := func(retry bool, format string, args ...interface{}) ([]workflow.NodeOutput, error) {
		return nil, w.end(ctx, maxRetries, retry, fmt.Errorf(format, args...))
	}
	pause := func() error {
		saveRunWatch(ctx, w)
		return workflow.PauseFor(orgRunPollWindow, "waiting for org "+w.Org)
	}
	if w.Run == "" {
		switch {
		case st.Run != "" && st.Run != w.Prev:
			w.Run = st.Run
		case st.Run == "" && st.Status != "never run":
			return nil, errNoRunID(w.Org)
		case time.Since(w.Since) > startGrace:
			return ended(true, "org.run (%s): the run this node started never showed up in org status; see `monomind org logs %s`", w.Org, w.Org)
		default:
			return nil, pause()
		}
	}
	if st.Run != w.Run {
		// The org has moved on: the watched run's own report says how it ended.
		report, err := monomind.OrgReport(ctx, root, w.Org, false, w.Run)
		if err != nil {
			return nil, fmt.Errorf("org.run (%s): run %s is no longer the org's current run and its report could not be read: %w", w.Org, w.Run, err)
		}
		var end struct {
			ClosedBy string `json:"closed_by"`
		}
		_ = json.Unmarshal(report, &end)
		if end.ClosedBy != "org-complete" {
			return ended(end.ClosedBy != "", "org.run (%s): run %s ended without completing (closed_by=%s)", w.Org, w.Run, end.ClosedBy)
		}
		return completedOutput(ctx, input, outputKey, report), nil
	}

	switch {
	case st.ClosedBy == "org-complete":
		report, err := monomind.OrgReport(ctx, root, w.Org, false, w.Run)
		if err != nil {
			return nil, fmt.Errorf("org.run (%s): completed but report fetch failed: %w", w.Org, err)
		}
		return completedOutput(ctx, input, outputKey, report), nil

	// crashed first: since monomind 2.21 a killed run is closed with
	// closed_by=liveness-check AND the reason in error ("pid N gone").
	case st.Status == "crashed":
		msg := st.Error
		if msg == "" {
			msg = "org crashed"
		}
		return ended(true, "org.run (%s): %s", w.Org, msg)

	case st.ClosedBy != "":
		return ended(true, "org.run (%s): run ended without completing (closed_by=%s)", w.Org, st.ClosedBy)

	case st.Status == "running":
		return nil, pause()

	// `org stop` ends a run without recording a closed_by; so does a killed
	// process, which `org status` then shows as stopped.
	default:
		return ended(monomind.OrgRunDead(root, w.Org), "org.run (%s): run %s ended without completing (status=%s)", w.Org, w.Run, st.Status)
	}
}

// completedOutput is org.run's result for a completed run. The node is done,
// so its watch is cleared, except in a per-item run (ItemKeys set): a resume
// runs every item again, and a finished item must still find its run, until
// the node's next pass (dropEarlierPasses).
func completedOutput(ctx context.Context, input workflow.NodeInput, outputKey string, report json.RawMessage) []workflow.NodeOutput {
	if len(input.ItemKeys) == 0 {
		_ = workflow.SetNodeState(ctx, nil)
	}
	var reportVal interface{}
	if err := json.Unmarshal(report, &reportVal); err != nil {
		reportVal = string(report)
	}
	outJSON := copyItemJSON(firstItem(input.Items))
	outJSON[outputKey] = reportVal
	outJSON["_org_closed_by"] = "org-complete"
	return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{{JSON: outJSON}}}}
}
