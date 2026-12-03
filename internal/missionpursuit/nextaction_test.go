package missionpursuit

import "testing"

// Every waiting reason WaitingWhy knows has an action id, and the ids follow the same order of facts as NextLine.
func TestNextActionNamesTheStepWithoutACommand(t *testing.T) {
	for _, c := range []struct {
		paused         bool
		waiting        string
		seen, hostRuns bool
		want           string
	}{
		{true, "parked", true, true, ActionResume},
		{false, "parked", true, true, ActionActOnMission},
		{false, "wakes", true, true, ActionActOnMission},
		{false, "spend", true, false, ActionActOnMission},
		{false, "budget-unknown", true, true, ActionSetBudget},
		{false, "over-committed", true, true, ActionSetBudget},
		{false, "lead-uncapped", true, true, ActionSetLeadCap},
		{false, "judge-pin", true, true, ActionChooseJudge},
		{false, "goal-answer", true, true, ActionAnswerGoal},
		{false, "blocked", true, true, ActionUnblockTask},
		{false, "no-chat", true, true, ActionCloseMission},
		{false, "verifier-pin", true, true, ActionOperatorChange},
		{false, "goal-check", true, true, ActionWait},
		{false, "meter-unreadable", true, true, ActionWait},
		{false, "something-new", true, true, ActionActOnMission},
		{false, "", true, false, ActionFixHost},
		{false, "", false, true, ActionWait},
		{false, "", true, true, ActionNone},
	} {
		if got := NextAction(c.paused, c.waiting, c.seen, c.hostRuns); got != c.want {
			t.Errorf("NextAction(%v, %q, %v, %v) = %q, want %q", c.paused, c.waiting, c.seen, c.hostRuns, got, c.want)
		}
	}
}
