//go:build !windows

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// #1830: the nav's "run active" badge and the chats' Stop follow whether the run needs the person, not whether a run row exists:
// an ended run (stopped, or finished) is not active; a finish that is not done still is.
func TestDoomsdayProbeOfAnEndedRunSaysNoRun(t *testing.T) {
	for _, tc := range []struct{ doc, want string }{
		{`{"schema_version":1,"available":true,"run":{"run_id":"p/1","state":"quiescent","active":false},"needs_attention":false}`, `{"mode_available":true,"run_exists":false}`},
		{`{"schema_version":1,"available":true,"run":{"run_id":"p/1","state":"quiescent","active":false},"finish":{"state":"verifying","rubrics_waiting":["c1"],"next":"answer_rubrics"},"needs_attention":true}`, `{"mode_available":true,"run_exists":true}`},
		{`{"schema_version":1,"available":true,"run":{"run_id":"p/1","state":"running","active":true},"needs_attention":true}`, `{"mode_available":true,"run_exists":true}`},
	} {
		resetProbe()
		taskCLIFake(t, tc.doc, 0)
		if got := newTaskTestApp(t).DoomsdayProbe(); got != tc.want {
			t.Errorf("probe of %.90q = %s, want %s", tc.doc, got, tc.want)
		}
	}
}

// #1835: the rubric answer has one fixed argv; the id, the hash and the note are checked before anything runs.
func TestDoomsdayRubricArgvIsFixed(t *testing.T) {
	got, err := doomsdayRubricArgv("p", "c2", true, "abcdef0123", "looks right")
	want := "--profile|p|--json|doomsday|rubric|c2|approve|--dossier=abcdef0123|--note=looks right"
	if err != nil || strings.Join(got, "|") != want {
		t.Fatalf("argv = %q, %v", got, err)
	}
	if got, _ := doomsdayRubricArgv("p", "", false, "", ""); strings.Join(got, "|") != "--profile|p|--json|doomsday|rubric" {
		t.Fatalf("list argv = %q", got)
	}
	for _, bad := range []struct{ id, hash, note string }{
		{"--dossier=x", "abcdef0123", ""}, {"c1 approve", "abcdef0123", ""}, {"c1", "abc", ""}, {"c1", "ABCDEF0123", ""},
		{"c1", "abcdef0123", "two\nlines"}, {"c1", "abcdef0123", strings.Repeat("x", 201)}, {"c1", "abcdef0123", "rtl‮"},
	} {
		if _, err := doomsdayRubricArgv("p", bad.id, true, bad.hash, bad.note); err == nil {
			t.Errorf("rubric %q %q %q was allowed", bad.id, bad.hash, bad.note)
		}
	}
}

// The answer is asked in the native dialog after the operator gate and before the CLI runs; a no runs nothing.
func TestDoomsdayRubricDecideAsksThePersonFirst(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	var said []string
	yes := false
	old := confirmNative
	t.Cleanup(func() { confirmNative = old })
	confirmNative = func(_ *App, title, body string) (bool, error) { said = append(said, title+": "+body); return yes, nil }
	log, _ := taskCLIFake(t, "c2: reject recorded. This does not finish by itself; run `doomsday finish`.\n", 0)
	a := newTaskTestApp(t)
	if got := a.DoomsdayRubricDecide("c2", false, "abcdef0123", ""); !strings.Contains(got, "declined") || callCount(t, log) != 0 {
		t.Fatalf("a declined answer ran the CLI: %s (%d)", got, callCount(t, log))
	}
	yes = true
	var d struct {
		OK     bool
		Output string
	}
	if json.Unmarshal([]byte(a.DoomsdayRubricDecide("c2", false, "abcdef0123", "")), &d) != nil || !d.OK || !strings.Contains(d.Output, "reject recorded") {
		t.Fatalf("answer doc %+v", d)
	}
	if got := loggedArgs(t, log); len(got) != 1 || got[0] != "--profile|work|--json|doomsday|rubric|c2|reject|--dossier=abcdef0123|" {
		t.Fatalf("argv %q", got)
	}
	if len(said) != 2 || !strings.Contains(said[1], "parks the finish") || !strings.HasPrefix(said[1], rubricDialogTitle) {
		t.Fatalf("dialog %q", said)
	}
	opgate.SetForTest(t, func(bool) string { return "an agent's turn" })
	if got := a.DoomsdayRubricDecide("c2", true, "abcdef0123", ""); !strings.Contains(got, "operator_only") || len(said) != 2 {
		t.Fatalf("an agent's answer was not refused before the dialog: %s", got)
	}
}
