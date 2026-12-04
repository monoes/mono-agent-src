package dynorg

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
)

// waitResult is org_wait's result as the lead reads it.
type waitResult struct {
	Workers      []WorkerInfo `json:"workers"`
	StillRunning []string     `json:"still_running"`
}

func orgWait(t *testing.T, c *Conductor, args string) (waitResult, time.Duration) {
	t.Helper()
	start := time.Now()
	out, err := c.Handle(context.Background(), ToolWait, json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	var r waitResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("org_wait result %q: %v", out, err)
	}
	return r, time.Since(start)
}

func reportOf(r waitResult, id string) (string, bool) {
	for _, w := range r.Workers {
		if w.ID == id {
			return w.Report, w.ReportRead
		}
	}
	return "", false
}

// #1828: org_wait returns as soon as one worker finishes (not when all have, or after the timeout), and gives each
// report once: a later wait leaves a read report out unless the lead asks for it again.
func TestOrgWaitReturnsWhenOneFinishesAndGivesEachReportOnce(t *testing.T) {
	slow := make(chan struct{})
	exec := func(ctx context.Context, o monomind.ExecOptions, on func(monomind.Event)) (*monomind.TurnResult, error) {
		on(monomind.Event{Type: monomind.EventStart})
		if strings.Contains(o.Prompt, "slow job") {
			select {
			case <-slow:
			case <-ctx.Done():
				return &monomind.TurnResult{SawDone: true, StopReason: monomind.StopCancelled}, nil
			}
		}
		if strings.Contains(o.Prompt, "slow job") {
			return okTurn("report of the slow job"), nil
		}
		return okTurn("report of the quick job"), nil
	}
	c := New(context.Background(), Config{Cwd: "/w", Staffer: &Staffer{Roster: []Model{opus, haiku}, Lead: opus}, Exec: exec, Emit: &recEmitter{}, ReadAccess: true,
		Limits: Limits{MaxAgents: 4, MaxConcurrent: 4}})
	t.Cleanup(c.Close)
	quick, err := c.Spawn(context.Background(), SpawnRequest{Brief: "the quick job", Access: ProfileResearch})
	if err != nil {
		t.Fatal(err)
	}
	slowW, err := c.Spawn(context.Background(), SpawnRequest{Brief: "the slow job", Access: ProfileResearch})
	if err != nil {
		t.Fatal(err)
	}

	// The quick worker's end ends the wait, long before its 60 s timeout; the slow one is still running.
	r, took := orgWait(t, c, `{"timeout_s":60}`)
	if took > 20*time.Second {
		t.Fatalf("the wait took %v: it did not return when the quick worker finished", took)
	}
	if rep, _ := reportOf(r, quick.ID); !strings.Contains(rep, "quick job") {
		t.Fatalf("first wait: no report of the quick worker: %+v", r)
	}
	if len(r.StillRunning) != 1 || r.StillRunning[0] != slowW.ID {
		t.Fatalf("still_running = %v, want [%s]", r.StillRunning, slowW.ID)
	}

	// The next wait does not return early for the report already read: it holds until the slow worker finishes.
	go func() { time.Sleep(300 * time.Millisecond); close(slow) }()
	r, took = orgWait(t, c, `{"timeout_s":60}`)
	if took < 250*time.Millisecond {
		t.Fatalf("the second wait returned after %v, before the slow worker finished", took)
	}
	if rep, read := reportOf(r, quick.ID); rep != "" || !read {
		t.Fatalf("the quick worker's report was given again (%q, read=%v)", rep, read)
	}
	if rep, _ := reportOf(r, slowW.ID); !strings.Contains(rep, "slow job") {
		t.Fatalf("second wait: no report of the slow worker: %+v", r)
	}
	if len(r.StillRunning) != 0 {
		t.Fatalf("still_running = %v after both finished", r.StillRunning)
	}

	// Nothing runs and every report was read: the wait returns at once, with no report; again gives them back.
	r, took = orgWait(t, c, `{"timeout_s":60}`)
	if took > 5*time.Second {
		t.Fatalf("a wait with nothing running took %v", took)
	}
	for _, w := range r.Workers {
		if w.Report != "" || !w.ReportRead {
			t.Fatalf("a read report came back: %+v", w)
		}
	}
	r, _ = orgWait(t, c, `{"again":true}`)
	if rep, _ := reportOf(r, quick.ID); !strings.Contains(rep, "quick job") {
		t.Fatalf("again did not give the read report: %+v", r)
	}
}

// A wait can last well past the old 100 s cap, and the lead's tool timeout stays above it, also for Claude Code's own.
func TestOrgWaitCapIsLongAndTheLeadsToolTimeoutCoversIt(t *testing.T) {
	if MaxWait < 10*time.Minute {
		t.Fatalf("MaxWait = %v: a slow worker would make the lead call again every few minutes", MaxWait)
	}
	if ToolTimeout <= MaxWait {
		t.Fatalf("ToolTimeout %v does not cover MaxWait %v", ToolTimeout, MaxWait)
	}
	env := map[string]string{"A": "1"}
	got := LeadToolEnv(env)
	if got["MCP_TOOL_TIMEOUT"] != "930000" || got["A"] != "1" || env["MCP_TOOL_TIMEOUT"] != "" {
		t.Fatalf("lead env = %v (from %v)", got, env)
	}
	for _, s := range ToolSpecs(true) {
		if s.Name == ToolWait && (strings.Contains(s.Description, "at most 100)") || !strings.Contains(s.Description, "once")) {
			t.Fatalf("org_wait's description: %s", s.Description)
		}
	}
}
