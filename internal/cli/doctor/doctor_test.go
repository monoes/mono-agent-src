package doctor

import (
	"bytes"
	"context"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/workflow"
	"os"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/health"
)

func TestValidateSelectionRejectsUnknownNames(t *testing.T) {
	reg := health.Default()
	if err := validateSelection(reg, health.Options{Groups: []string{"nope"}}); err == nil {
		t.Error("unknown --group accepted")
	}
	if err := validateSelection(reg, health.Options{SkipGroups: []string{"nope"}}); err == nil {
		t.Error("unknown --skip-group accepted")
	}
	if err := validateSelection(reg, health.Options{IDs: []string{"nope.nothing"}}); err == nil {
		t.Error("unknown --check accepted")
	}
	c := reg.Checks()[0]
	if err := validateSelection(reg, health.Options{Groups: []string{c.Group}, IDs: []string{c.ID}}); err != nil {
		t.Errorf("known names refused: %v", err)
	}
}

func TestApplyReportFixesSkipsOptional(t *testing.T) {
	applied := map[string]bool{}
	reg := health.NewRegistry(nil, []health.Fix{
		{FixInfo: health.FixInfo{ID: "a", Safety: health.SafetyAuto},
			Apply: func(context.Context, *health.Env, func(string)) error { applied["a"] = true; return nil }},
		{FixInfo: health.FixInfo{ID: "rt", Safety: health.SafetyConfirm, Optional: true},
			ApplyArg: func(_ context.Context, _ *health.Env, arg string, _ func(string)) error {
				applied[arg] = true
				return nil
			}},
	})
	rep := &health.Report{Results: []health.Result{
		{ID: "x", Status: health.StatusFail, Fix: &health.FixInfo{ID: "a"}},
		{ID: "y", Status: health.StatusInfo, Fix: &health.FixInfo{ID: "rt:claude", Optional: true}},
	}}
	testhome.SetHome(t, t.TempDir())
	outcomes := applyReportFixes(context.Background(), testDeps(false), reg, rep,
		map[string]bool{}, func(health.FixInfo) bool { return true }, func(string) {}, false)
	if !applied["a"] || applied["claude"] {
		t.Fatalf("applied %v; optional runtime install must not run under --fix", applied)
	}
	if len(outcomes) != 1 || outcomes[0].ID != "a" {
		t.Fatalf("outcomes %v", outcomes)
	}
}

// The footer counts only what --fix applies, each fix once however many
// rows offer it; optional fixes are named
// separately, since --fix skips them (a runtime that is not installed is
// folded into one line with its own hint, and not counted).
func TestDoctorFooterSeparatesOptionalFixes(t *testing.T) {
	var out bytes.Buffer
	rep := &health.Report{Summary: map[health.Status]int{}, Results: []health.Result{
		{ID: "a", Group: "core", Title: "A", Status: health.StatusFail, Fix: &health.FixInfo{ID: "a.fix", Safety: health.SafetyAuto}},
		{ID: "b", Group: "runtimes", Title: "B", Status: health.StatusInfo, Fix: &health.FixInfo{ID: "rt:b", Safety: health.SafetyConfirm, Optional: true}},
		{ID: "c", Group: "runtimes", Title: "C", Status: health.StatusWarn, Fix: &health.FixInfo{ID: "rt:c", Safety: health.SafetyConfirm, Optional: true}},
		{ID: "d", Group: "browser", Title: "D", Status: health.StatusWarn, Fix: &health.FixInfo{ID: "m", Safety: health.SafetyManual, Command: "do it"}},
		{ID: "e", Group: "browser", Title: "E", Status: health.StatusWarn, Fix: &health.FixInfo{ID: "a.fix", Safety: health.SafetyAuto}},
	}}
	printDoctorReport(&out, rep, false, nil)
	s := out.String()
	if !strings.Contains(s, "apply 1 fix(es)") || !strings.Contains(s, "1 optional fix(es) are not applied by --fix") {
		t.Fatalf("footer:\n%s", s)
	}
	if got := doctorFooter(0, 1, false); len(got) != 1 || strings.Contains(got[0], "--fix` to") {
		t.Fatalf("only optional fixes must not say run --fix: %q", got)
	}
	if got := doctorFooter(3, 0, true); len(got) != 0 {
		t.Fatalf("after --fix: %q", got)
	}
}

func TestRunHealthPassesTheAgentAccount(t *testing.T) {
	var seen string
	cfg := testDeps(false)
	build := cfg.NewEnv
	cfg.NewEnv = func(p []string) (*health.Env, func()) {
		env, closeEnv := build(p)
		return env, func() { seen = env.AgentAccount; closeEnv() }
	}
	t.Setenv(health.AgentAccountEnv, "fromenv")
	runHealth(context.Background(), cfg, health.NewRegistry(nil, nil), health.Options{})
	if seen != "fromenv" {
		t.Errorf("env var: %q", seen)
	}
	cfg.agentAccount = "fromflag"
	runHealth(context.Background(), cfg, health.NewRegistry(nil, nil), health.Options{})
	if seen != "fromflag" {
		t.Errorf("flag must win: %q", seen)
	}
}

// A workflow file that appeared by itself is adopted only when an operator names it: no "fix
// everything" path (doctor --fix --yes, setup --yes, the app's Fix issues) runs the adopt fix.
func TestApplyReportFixesNeverAdoptsAWorkflowFile(t *testing.T) {
	reg := health.Default()
	adopt, ok := reg.Fix("workflows.publications.adopt:wf-new:default:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if !ok {
		t.Fatal("the adopt fix is not registered")
	}
	rep := &health.Report{Results: []health.Result{
		{ID: "workflows.publications.adopt.wf-new", Status: health.StatusInfo, Fix: &adopt.FixInfo},
	}}
	testhome.SetHome(t, t.TempDir())
	outcomes := applyReportFixes(context.Background(), testDeps(false), reg, rep,
		map[string]bool{}, func(health.FixInfo) bool { return true }, func(string) {}, false)
	if len(outcomes) != 0 {
		t.Fatalf("a fix-everything pass touched the adopt fix: %v", outcomes)
	}
}

// Text taken from a file is shown on a person's terminal only; a pipe or a log never gets it.
func TestDoctorReportShowsFilePreviewsOnlyOnATerminal(t *testing.T) {
	rep := &health.Report{Summary: map[health.Status]int{}, Results: []health.Result{
		{ID: "a", Group: "core", Title: "A", Status: health.StatusInfo, Summary: "s", Preview: "  \"core.set {url}\""},
	}}
	var piped, tty bytes.Buffer
	printDoctorReportWith(&piped, rep, false, false)
	printDoctorReportWith(&tty, rep, false, true)
	var plain bytes.Buffer
	printDoctorReport(&plain, rep, false, opgate.Refusal) // a writer that is not a terminal file
	if strings.Contains(plain.String(), "core.set") {
		t.Fatalf("a preview reached a writer that is not a terminal:\n%s", plain.String())
	}
	if strings.Contains(piped.String(), "core.set") {
		t.Fatalf("a preview reached a pipe:\n%s", piped.String())
	}
	if !strings.Contains(tty.String(), "core.set") {
		t.Fatalf("a terminal does not get the preview:\n%s", tty.String())
	}
}

// The real gate: a terminal alone is not enough, the process must not be marked as an agent's (a pty
// an agent drives is a terminal).
func TestPreviewsNeedAnOperatorOnATerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := stdoutIsTerminal
	stdoutIsTerminal = func(*os.File) bool { return true }
	t.Cleanup(func() { stdoutIsTerminal = old })
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	if !previewsAllowed(f, opgate.Refusal) {
		t.Fatal("the operator's own terminal gets no previews")
	}
	if previewsAllowed(&bytes.Buffer{}, opgate.Refusal) {
		t.Fatal("a writer that is not a file gets previews")
	}
	t.Setenv(workflow.EnvWorkflowRun, "exec-1") // as a process a workflow started
	if operator.Marker() == "" {
		t.Fatal("test setup: the process is not marked")
	}
	if previewsAllowed(f, opgate.Refusal) {
		t.Fatal("a marked process on a terminal gets previews")
	}
}

// A terminal that belongs to a process inside a coder session's turn is not the operator's, although the
// process carries no marker (issue 1333): the previews follow the turn-aware verdict, not the marker.
func TestPreviewsAreWithheldFromAnUnmarkedProcessInACoderTurn(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := stdoutIsTerminal
	stdoutIsTerminal = func(*os.File) bool { return true }
	t.Cleanup(func() { stdoutIsTerminal = old })
	for _, k := range operator.MarkerEnv() {
		t.Setenv(k, "")
	}
	opgate.SetForTest(t, func(bool) string { return "this process runs inside a coder turn" })
	if previewsAllowed(f, opgate.Refusal) {
		t.Fatal("a cleared-marker turn on a terminal gets previews")
	}
	opgate.SetForTest(t, func(bool) string { return "" })
	if !previewsAllowed(f, opgate.Refusal) {
		t.Fatal("a real terminal outside a turn lost its previews")
	}
}

func TestDoctorReportHidesSkippedStaleSendingAndIncludesProfileInCommands(t *testing.T) {
	rep := &health.Report{
		ProfileID: "work",
		Summary:   map[health.Status]int{},
		Results: []health.Result{
			{ID: health.CheckStaleSending, Group: health.GroupCore, Title: "Messages stuck sending", Status: health.StatusSkip},
			{ID: health.CheckProfile, Group: health.GroupCore, Title: "Profile", Status: health.StatusWarn, Summary: "folder missing",
				Fix:     &health.FixInfo{ID: health.FixProfileLayout, Label: "Create profile folder", Safety: health.SafetyAuto},
				Actions: []health.FixInfo{{ID: health.ActionNodeUpdate, Label: "Update managed Node.js", Safety: health.SafetyConfirm}}},
			{ID: health.CheckAutostart, Group: health.GroupServices, Title: "Start at login", Status: health.StatusInfo, Summary: "off",
				Fix: &health.FixInfo{ID: health.FixAutostart, Label: "Start the daemon at login", Safety: health.SafetyConfirm, Optional: true}},
		},
	}
	var out bytes.Buffer
	printDoctorReportWith(&out, rep, false, false)
	s := out.String()
	if strings.Contains(s, "Messages stuck sending") {
		t.Errorf("skipped comms.stale_sending row should stay out of text report:\n%s", s)
	}
	for _, want := range []string{
		"monoagentcli --profile work doctor fix core.profile.layout",
		"monoagentcli --profile work doctor fix monomind.node.update",
		"Run `monoagentcli --profile work doctor --fix` to apply 1 fix(es).",
		"run one with `monoagentcli --profile work doctor fix <id>`.",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("report missing %q:\n%s", want, s)
		}
	}
}

func TestApplyReportFixesToRoutesJSONEventsToErrOutAndNotesDeclined(t *testing.T) {
	reg := health.NewRegistry(nil, []health.Fix{
		{FixInfo: health.FixInfo{ID: "a.auto", Label: "Auto fix", Safety: health.SafetyAuto},
			Apply: func(_ context.Context, _ *health.Env, progress func(string)) error {
				progress("working")
				return nil
			}},
		{FixInfo: health.FixInfo{ID: "b.confirm", Label: "Confirm fix", Safety: health.SafetyConfirm},
			Apply: func(context.Context, *health.Env, func(string)) error { return nil }},
	})
	rep := &health.Report{Results: []health.Result{
		{ID: "x", Status: health.StatusFail, Fix: &health.FixInfo{ID: "a.auto"}},
		{ID: "y", Status: health.StatusWarn, Fix: &health.FixInfo{ID: "b.confirm"}},
	}}
	testhome.SetHome(t, t.TempDir())
	var errBuf bytes.Buffer
	outcomes := applyReportFixesTo(context.Background(), testDeps(true), reg, rep,
		map[string]bool{}, func(health.FixInfo) bool { return false }, func(string) {}, true, &errBuf)
	if len(outcomes) != 2 || outcomes[0].Outcome != "applied" || outcomes[1].Outcome != "declined" {
		t.Fatalf("outcomes = %+v", outcomes)
	}
	for _, want := range []string{`"kind":"fix_start"`, `"fix_id":"a.auto"`, `"message":"working"`, `"kind":"fix_end"`} {
		if !strings.Contains(errBuf.String(), want) {
			t.Errorf("errBuf missing %q:\n%s", want, errBuf.String())
		}
	}
	if note := declinedFixNote(outcomes); !strings.Contains(note, "--yes") {
		t.Errorf("declinedFixNote = %q, want --yes hint", note)
	}
	if note := declinedFixNote(outcomes[:1]); note != "" {
		t.Errorf("declinedFixNote with no declined fixes = %q", note)
	}
}
