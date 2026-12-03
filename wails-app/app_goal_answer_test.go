//go:build !windows

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// #1833: the goal check is read through `task session goal check`, and each yes or no is asked in the native dialog after the
// operator gate and before `task session goal answer` runs, with a fixed argv; a no in the dialog runs nothing.
// goalFixture: the task CLI fake logging its argv, and the native dialog answering yes and recording what it said.
func goalFixture(t *testing.T, yes bool) (*App, func() []string, *[]string) {
	t.Helper()
	log, _ := taskCLIFake(t, `{"ok":true}`, 0)
	a := newTaskTestApp(t)
	var said []string
	old := confirmNative
	confirmNative = func(_ *App, title, body string) (bool, error) { said = append(said, title+": "+body); return yes, nil }
	t.Cleanup(func() { confirmNative = old })
	return a, func() []string {
		if _, err := os.Stat(log); err != nil {
			return nil
		}
		return loggedArgs(t, log)
	}, &said
}

func TestGoalAnswerAsksThePersonThenRunsOneAnswer(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	a, ran, said := goalFixture(t, true)
	a.PersonGoalCheck(7)
	a.PersonGoalAnswer(7, 41, "c1", true, "reads fine", "abcdef0123456789")
	a.PersonGoalAnswer(7, 41, "c2", false, "", "abcdef0123456789")
	want := []string{
		"--profile|work|--json|task|session|goal|check|7|",
		"--profile|work|--json|task|session|goal|answer|7|--check=41|--criterion=c1|--yes|--dossier=abcdef0123456789|--note=reads fine|",
		"--profile|work|--json|task|session|goal|answer|7|--check=41|--criterion=c2|--no|--dossier=abcdef0123456789|",
	}
	if got := ran(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
	if len(*said) != 2 || !strings.HasPrefix((*said)[0], goalAnswerDialogTitle) || !strings.Contains((*said)[0], "YES to criterion c1") || !strings.Contains((*said)[1], "NO to criterion c2") {
		t.Fatalf("dialogs %q", *said)
	}
}

func TestGoalAnswerRunsNothingWhenDeclinedRefusedOrMalformed(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	a, ran, _ := goalFixture(t, false)
	if got := a.PersonGoalAnswer(7, 41, "c1", true, "", "abcdef0123456789"); !strings.Contains(got, "declined") {
		t.Errorf("declined answer %s", got)
	}
	for _, got := range []string{
		a.PersonGoalAnswer(7, 41, "--yes", true, "", "abcdef0123456789"), a.PersonGoalAnswer(7, 0, "c1", true, "", "abcdef0123456789"),
		a.PersonGoalAnswer(7, 41, "c1", true, "", "nothex!"), a.PersonGoalAnswer(0, 41, "c1", true, "", "abcdef0123456789"),
		a.PersonGoalAnswer(7, 41, "c1", true, "two\nlines", "abcdef0123456789"), a.PersonGoalAnswer(7, 41, "c1", true, strings.Repeat("x", 501), "abcdef0123456789"),
	} {
		if !strings.Contains(got, "invalid_input") {
			t.Errorf("bad input was not refused: %s", got)
		}
	}
	opgate.SetForTest(t, func(bool) string { return "an agent's turn" })
	if got := a.PersonGoalAnswer(7, 41, "c1", true, "", "abcdef0123456789"); !strings.Contains(got, "operator_only") {
		t.Errorf("an agent was not refused: %s", got)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("calls %q", got)
	}
}
