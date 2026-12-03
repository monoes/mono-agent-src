package missionpursuit

// The person's next step as an action id, for the app: NextLine says the same in words but names terminal commands, so a page
// words each id itself (and offers the matching control where it has one). Built from the same host-written facts as NextLine.
const (
	ActionResume         = "resume_pursuit"     // the person paused it: resume it
	ActionActOnMission   = "act_on_mission"     // answer a question, approve a plan, or tell the lead what you want
	ActionSetBudget      = "set_mission_budget" // the mission has no known budget, or is over it
	ActionSetLeadCap     = "set_lead_cap"       // the lead's chat has no spend limit
	ActionChooseJudge    = "choose_judge"       // the judge's model must differ from the lead's
	ActionAnswerGoal     = "answer_goal_check"  // the goal check waits for the criteria only the person judges
	ActionUnblockTask    = "unblock_task"       // a blocked task holds every other one
	ActionCloseMission   = "close_mission"      // the mission has no chat to wake
	ActionFixHost        = "fix_host"           // no coder host runs the loop (the readiness items say what to fix)
	ActionOperatorChange = "operator_change"    // a host setting outside the app (the goal checker's model, the strategy engine, the limits)
	ActionWait           = "wait"               // nothing to do: it clears by itself
	ActionNone           = "none"               // the pursuit is working
)

// NextAction is NextLine as an action id (one of the Action* values).
func NextAction(paused bool, waiting string, seen, hostRuns bool) string {
	switch {
	case paused:
		return ActionResume
	case waiting == "budget-unknown", waiting == "over-committed":
		return ActionSetBudget
	case waiting == "lead-uncapped":
		return ActionSetLeadCap
	case waiting == "judge-pin":
		return ActionChooseJudge
	case waiting == "goal-answer":
		return ActionAnswerGoal
	case waiting == "blocked":
		return ActionUnblockTask
	case waiting == "no-chat":
		return ActionCloseMission
	case waiting == "verifier-pin", waiting == "cannot-check", waiting == "engine-parked", waiting == "limits":
		return ActionOperatorChange
	case waiting == "goal-check", waiting == "meter-unreadable":
		return ActionWait
	case waiting != "":
		return ActionActOnMission
	case !hostRuns:
		return ActionFixHost
	case !seen:
		return ActionWait
	}
	return ActionNone
}
