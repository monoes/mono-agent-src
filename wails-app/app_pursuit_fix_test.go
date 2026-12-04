//go:build !windows

package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// #1831 and #1836: the pursuit's resume and the readiness checklist's fixes each ask the person in a native dialog after the
// operator gate and only then run their CLI verbs; a no runs nothing.
func TestPursuitFixesAskThePersonThenRunTheirVerbs(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	a, log, said := authorityFixture(t, true, nil)
	a.PursuitResume(7)
	a.PursuitSetJudge("claude/haiku")
	a.CoderHostRestart()
	a.SetLeadSpendLimit("c1", 12.5)
	want := []string{
		"--profile default --json task session pursuit resume 7",
		"--profile default --json coder host pursuit judge set claude/haiku",
		"--profile default --json coder host restart",
		"--profile default --json coder host restart",
		"--profile default --json coder sessions settings set --budget-usd=12.50 -- c1",
	}
	if got := ran(t, log); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
	for i, title := range []string{resumeDialogTitle, judgeDialogTitle, hostRestartDialogTitle, leadCapDialogTitle} {
		if i >= len(*said) || !strings.HasPrefix((*said)[i], title) {
			t.Fatalf("dialogs %q", *said)
		}
	}
	if !strings.Contains((*said)[0], "spending restarts") || !strings.Contains((*said)[3], "$12.50") {
		t.Fatalf("dialogs %q: resume must say spending restarts and the limit its amount", *said)
	}
}

func TestPursuitFixesRunNothingWhenDeclinedOrRefused(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	a, log, _ := authorityFixture(t, false, nil)
	for _, got := range []string{a.PursuitResume(7), a.PursuitSetJudge("claude/haiku"), a.CoderHostRestart(), a.SetLeadSpendLimit("c1", 3)} {
		if !strings.Contains(got, "declined") {
			t.Errorf("declined answer %s", got)
		}
	}
	for _, got := range []string{a.PursuitSetJudge("no-slash"), a.PursuitSetJudge("--x/y"), a.SetLeadSpendLimit("c1", 0), a.SetLeadSpendLimit("c1", 5000), a.SetLeadSpendLimit("-c", 3), a.PursuitResume(0)} {
		if !strings.Contains(got, "invalid_input") {
			t.Errorf("bad input was not refused: %s", got)
		}
	}
	opgate.SetForTest(t, func(bool) string { return "an agent's turn" })
	for _, got := range []string{a.PursuitResume(7), a.PursuitSetJudge("claude/haiku"), a.CoderHostRestart(), a.SetLeadSpendLimit("c1", 3)} {
		if !strings.Contains(got, "operator_only") {
			t.Errorf("an agent was not refused: %s", got)
		}
	}
	if got := ran(t, log); len(got) != 0 {
		t.Fatalf("calls %q", got)
	}
}
