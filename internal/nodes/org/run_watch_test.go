package org

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// watchRig drives one org.run node the way the engine does: the node's state
// is carried from one Execute to the next, and nothing else is (so every
// Execute is also a resume after a monoagent restart).
type watchRig struct {
	t      *testing.T
	ctx    context.Context
	dir    string // the fake monomind's files
	config map[string]interface{}
	state  json.RawMessage
}

func newWatchRig(t *testing.T) *watchRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if _, err := db.DB.Exec(`INSERT INTO profiles (id, name, root_dir) VALUES ('default', 'default', ?)
		ON CONFLICT(id) DO UPDATE SET root_dir = excluded.root_dir`, root); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "monomind")
	script := `#!/bin/sh
d='` + dir + `'
if [ "$1" = "--version" ]; then echo '{"v":1,"version":"2.20.0","min_caller":"1.0.0","capabilities":["agent-exec","agent-scan","org-json-v1"]}'; exit 0; fi
case "$2" in
status) cat "$d/status.json" ;;
report) cat "$d/report-$5.json" ;;
run) echo started >> "$d/starts"; if [ -f "$d/after-start.json" ]; then cp "$d/after-start.json" "$d/status.json"; fi ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(monomind.EnvOverride, bin)
	monomind.ResetCapabilityCache()
	t.Cleanup(monomind.ResetCapabilityCache)
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db.DB), "default")
	return &watchRig{t: t, ctx: ctx, dir: dir, config: map[string]interface{}{"org_name": "sec"}}
}

func (r *watchRig) file(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// statusJSON is `org status sec --format json`; an empty run or closedBy is
// left out, as monomind leaves them out.
func statusJSON(run, status, closedBy string) string {
	m := map[string]interface{}{"v": 1, "name": "sec", "status": status}
	if run != "" {
		m["run"] = run
	}
	if closedBy != "" {
		m["closed_by"] = closedBy
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (r *watchRig) status(run, status, closedBy string) {
	r.file("status.json", statusJSON(run, status, closedBy))
}

// startShows is what `org status` says once `org run` has been called.
func (r *watchRig) startShows(run, status, closedBy string) {
	r.file("after-start.json", statusJSON(run, status, closedBy))
}

func (r *watchRig) report(run, closedBy string) {
	r.file("report-"+run+".json", `{"v":1,"org":"sec","run":"`+run+`","closed_by":"`+closedBy+`"}`)
}

func (r *watchRig) starts() int {
	b, _ := os.ReadFile(filepath.Join(r.dir, "starts"))
	return strings.Count(string(b), "started")
}

func (r *watchRig) exec() ([]workflow.NodeOutput, error) {
	ctx := workflow.WithNodeState(r.ctx, r.state)
	out, err := (&OrgRunNode{}).Execute(ctx, workflow.NodeInput{
		ExecutionID: "exec-1", NodeID: "n1",
		Items: []workflow.Item{{JSON: map[string]interface{}{"x": 1}}},
	}, r.config)
	r.state = workflow.NodeStateFromContext(ctx)
	return out, err
}

func (r *watchRig) wantPause(starts int) {
	r.t.Helper()
	out, err := r.exec()
	if !errors.Is(err, workflow.ErrNodePaused) {
		r.t.Fatalf("want a pause, got output=%+v err=%v", out, err)
	}
	if got := r.starts(); got != starts {
		r.t.Fatalf("starts = %d, want %d", got, starts)
	}
}

// wantReport: the node completes with run's report.
func (r *watchRig) wantReport(run string) {
	r.t.Helper()
	out, err := r.exec()
	if err != nil {
		r.t.Fatalf("want the report of %s, got err=%v", run, err)
	}
	rep, _ := out[0].Items[0].JSON["org_result"].(map[string]interface{})
	if rep["run"] != run {
		r.t.Fatalf("report = %+v, want run %s", rep, run)
	}
	if len(r.state) != 0 {
		r.t.Fatalf("a finished node must clear its state, got %s", r.state)
	}
}

func (r *watchRig) wantError(starts int, parts ...string) {
	r.t.Helper()
	out, err := r.exec()
	if err == nil || errors.Is(err, workflow.ErrNodePaused) {
		r.t.Fatalf("want an error, got output=%+v err=%v", out, err)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			r.t.Fatalf("err = %v, want it to mention %q", err, p)
		}
	}
	if got := r.starts(); got != starts {
		r.t.Fatalf("starts = %d, want %d", got, starts)
	}
}

func TestOrgRunStartsAfterAnEarlierRunEnded(t *testing.T) {
	cases := []struct{ name, status, closedBy string }{
		{"completed", "stopped", "org-complete"},
		{"stopped by the watchdog", "stopped", "idle-watchdog"},
		{"crashed", "crashed", "crash-handler"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newWatchRig(t)
			r.status("run-old", c.status, c.closedBy)
			r.report("run-old", c.closedBy)
			r.startShows("run-new", "running", "")
			r.wantPause(1)
			r.wantPause(1)
			r.status("run-new", "stopped", "org-complete")
			r.report("run-new", "org-complete")
			r.wantReport("run-new")
		})
	}
}

// With a live `org serve` the new run's record appears after `org run`
// returns: until then `org status` still shows the earlier run's end.
func TestOrgRunIgnoresTheEarlierRunUntilItsOwnShowsUp(t *testing.T) {
	r := newWatchRig(t)
	r.status("run-old", "stopped", "org-complete")
	r.report("run-old", "org-complete")
	r.wantPause(1)
	r.wantPause(1)
	r.status("run-new", "stopped", "org-complete")
	r.report("run-new", "org-complete")
	r.wantReport("run-new")
}

func TestOrgRunGivesUpOnAStartThatNeverShowsUp(t *testing.T) {
	r := newWatchRig(t)
	r.status("run-old", "stopped", "org-complete")
	r.report("run-old", "org-complete")
	r.wantPause(1)
	r.state = json.RawMessage(`{"sec":{"org":"sec","prev":"run-old","since":"2020-01-01T00:00:00Z"}}`)
	r.wantError(1, "never showed up")
}

func TestOrgRunJoinedRun(t *testing.T) {
	join := func(t *testing.T) *watchRig {
		r := newWatchRig(t)
		r.status("run-live", "running", "")
		r.wantPause(0)
		return r
	}
	t.Run("completes", func(t *testing.T) {
		r := join(t)
		r.status("run-live", "stopped", "org-complete")
		r.report("run-live", "org-complete")
		r.wantReport("run-live")
	})
	t.Run("completed, then another run replaced it", func(t *testing.T) {
		r := join(t)
		r.status("run-next", "running", "")
		r.report("run-live", "org-complete")
		r.wantReport("run-live")
	})
	t.Run("failed, then another run completed", func(t *testing.T) {
		r := join(t)
		r.status("run-next", "stopped", "org-complete")
		r.report("run-live", "idle-stop")
		r.report("run-next", "org-complete")
		r.wantError(0, "run-live", "idle-stop")
	})
	// `org stop` records no closed_by: the node must not start the org again.
	t.Run("stopped by hand", func(t *testing.T) {
		r := join(t)
		r.status("run-live", "stopped", "")
		r.wantError(0, "run-live", "without completing")
	})
}

// monomind without a run id in `org status`: the node cannot tell its run's
// end from an earlier one, so it says so.
func TestOrgRunWithoutARunID(t *testing.T) {
	t.Run("started", func(t *testing.T) {
		r := newWatchRig(t)
		r.status("", "never run", "")
		r.startShows("", "stopped", "org-complete")
		r.wantPause(1)
		r.wantError(1, "no run id", "update monomind")
	})
	t.Run("joined", func(t *testing.T) {
		r := newWatchRig(t)
		r.status("", "running", "")
		r.wantError(0, "no run id", "update monomind")
	})
}

// An execution an older monoagent paused has no saved run: it joins a run
// still going, and otherwise fails rather than report or start one.
func TestOrgRunResumeOfAPauseWithoutASavedRun(t *testing.T) {
	paused := func(t *testing.T) *watchRig {
		r := newWatchRig(t)
		db := vault.DBFromContext(r.ctx)
		for _, q := range []string{
			`INSERT INTO workflows (id, name) VALUES ('wf', 'wf')`,
			`INSERT INTO workflow_executions (id, workflow_id, status) VALUES ('exec-1', 'wf', 'RUNNING')`,
			`INSERT INTO workflow_execution_nodes (id, execution_id, node_id, node_name, status) VALUES ('a', 'exec-1', 'n1', 'org', 'PAUSED')`,
			`INSERT INTO workflow_execution_nodes (id, execution_id, node_id, node_name, status) VALUES ('b', 'exec-1', 'n1', 'org', 'RUNNING')`,
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	t.Run("run over", func(t *testing.T) {
		r := paused(t)
		r.status("run-old", "stopped", "org-complete")
		r.report("run-old", "org-complete")
		r.wantError(0, "older monoagent")
	})
	t.Run("run still going", func(t *testing.T) {
		r := paused(t)
		r.status("run-live", "running", "")
		r.wantPause(0)
		r.status("run-live", "stopped", "org-complete")
		r.report("run-live", "org-complete")
		r.wantReport("run-live")
	})
}

// With execute_once_per_item the items share the node's state and are all run
// again on each resume: one run per org, never another start.
func TestOrgRunPerItemStartsOnce(t *testing.T) {
	r := newWatchRig(t)
	r.status("run-old", "stopped", "org-complete")
	r.startShows("run-new", "running", "")
	perItem := func() (done int, err error) {
		ctx := workflow.WithNodeState(r.ctx, r.state)
		defer func() { r.state = workflow.NodeStateFromContext(ctx) }()
		for i, key := range []string{"0", "1"} {
			if _, err := (&OrgRunNode{}).Execute(ctx, workflow.NodeInput{
				ExecutionID: "exec-1", NodeID: "n1", ItemKeys: []string{key},
				Items: []workflow.Item{{JSON: map[string]interface{}{"i": i}}},
			}, r.config); err != nil {
				return i, err
			}
		}
		return 2, nil
	}
	if _, err := perItem(); !errors.Is(err, workflow.ErrNodePaused) {
		t.Fatalf("want a pause, got %v", err)
	}
	r.status("run-new", "stopped", "org-complete")
	r.report("run-new", "org-complete")
	if done, err := perItem(); err != nil || done != 2 || r.starts() != 1 {
		t.Fatalf("done=%d starts=%d err=%v, want both items done and one start", done, r.starts(), err)
	}
}
