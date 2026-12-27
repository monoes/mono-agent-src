package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/coderhost"
)

// ─── The pursuit switch, its notice and the mission's authority toggles ──────
//
// The logic lives in the CLI; these bindings only run its verbs and return its documents (the app renders, it decides nothing):
// `coder host pursuit status` (the first-run notice, the pause verb, the saved switch, what a restart would change),
// `task session pursuit readiness|pause|resume ID`, `coder sessions mission-children list|enable|disable` and
// `coder sessions settings set --patch` for agent_approval (the two writes are in app_mission_authority.go, which asks the person
// in a native dialog first). The readiness checklist's fixes (#1836) are here too: the judge model, the coder host's restart and
// the lead's spend limit, each after a native confirmation (personConfirm), as is the pursuit's resume (#1831).

// PursuitHostStatus is `coder host pursuit status`: notice, pauseCommand, savedOperatorOff, savedJudge, pendingRestart and the
// running host's loop (enabled, missing, pinSource, reason).
func (a *App) PursuitHostStatus() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.jsonResult("coder", "host", "pursuit", "status")
}

// PursuitReadiness is `task session pursuit readiness ID`: what is missing for the mission's pursuit, each item with its fix.
func (a *App) PursuitReadiness(sessionId int64) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionId)
	if bad != "" {
		return bad
	}
	return a.jsonResult("task", "session", "pursuit", "readiness", sid)
}

// PursuitPause is `task session pursuit pause ID`: nothing new starts for that mission (a judge call or a lead turn already
// running finishes and is paid for).
func (a *App) PursuitPause(sessionId int64) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionId)
	if bad != "" {
		return bad
	}
	return a.jsonResult("task", "session", "pursuit", "pause", sid)
}

// PursuitResume is `task session pursuit resume ID` (#1831), after the person confirms in a native dialog: the pursuit wakes the
// lead and calls the judge again while they are away, so spending restarts.
func (a *App) PursuitResume(sessionId int64) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionId)
	if bad != "" {
		return bad
	}
	if why := opgate.RefusalFor("coder"); why != "" {
		return taskRefusal("only the user can resume a mission's pursuit: " + why + " (operator_only)")
	}
	if bad := personConfirm(a, resumeDialogTitle, "Resume the pursuit of mission #"+sid+"? While you are away it wakes the lead and calls the judge again, so spending restarts (within its away limits)."); bad != "" {
		return bad
	}
	return a.jsonResult("task", "session", "pursuit", "resume", sid)
}

// maxLeadCapUSD is the most the lead's spend limit may be set to from the app (the CLI allows more): a larger number is a
// deliberate CLI action, not a click.
const maxLeadCapUSD = 1000

// PursuitSetJudge saves the pursuit's judge model (`coder host pursuit judge set RUNTIME/MODEL`) and then restarts the coder
// host (`coder host restart`) so it reads it (#1836), after one native confirmation. The pin is checked for its shape here;
// the CLI checks it again, and the judge's difference from the lead's model is the readiness check's.
func (a *App) PursuitSetJudge(pin string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if !coderhost.ValidPursuitPin(pin) || strings.HasPrefix(pin, "-") || len(pin) > 200 {
		return taskRefusal("the judge model is runtime/model[@version], for example claude/haiku")
	}
	if why := opgate.RefusalFor("coder"); why != "" {
		return taskRefusal("only the user can choose the pursuit's judge model: " + why + " (operator_only)")
	}
	if bad := personConfirm(a, judgeDialogTitle, "Use "+pin+" as the judge of mission pursuits, and restart the coder host so it takes effect? The judge is called while you are away (each call is capped), and running turns keep going across the restart. While an open-ended run is open whose turns run in a process group (as on macOS), the restart is refused: stop the run first."); bad != "" {
		return bad
	}
	saved := a.jsonResult("coder", "host", "pursuit", "judge", "set", pin)
	var r struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(saved), &r) != nil || r.Error != "" {
		return saved
	}
	return a.jsonResult("coder", "host", "restart")
}

// CoderHostRestart is `coder host restart` (#1836), after a native confirmation: the host reads the saved settings again.
func (a *App) CoderHostRestart() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.RefusalFor("coder"); why != "" {
		return taskRefusal("only the user can restart the coder host: " + why + " (operator_only)")
	}
	if bad := personConfirm(a, hostRestartDialogTitle, "Restart the coder host so it reads the saved settings? Running turns keep going and the new host picks them up. While an open-ended run is open whose turns run in a process group (as on macOS), the restart is refused: stop the run first."); bad != "" {
		return bad
	}
	return a.jsonResult("coder", "host", "restart")
}

// SetLeadSpendLimit gives the lead's chat a spend limit (`coder sessions settings set --budget-usd`, #1836), above 0 and at most
// maxLeadCapUSD, after a native confirmation. The value is a typed number, never page text.
func (a *App) SetLeadSpendLimit(conversationID string, usd float64) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if math.IsNaN(usd) || usd <= 0 || usd > maxLeadCapUSD {
		return taskRefusal(fmt.Sprintf("the lead's spend limit is above 0 and at most %d from the app (use the CLI for more)", maxLeadCapUSD))
	}
	if conversationID == "" || strings.HasPrefix(conversationID, "-") || checkChatID(conversationID) != nil {
		return taskRefusal("no chat to set the limit of")
	}
	if why := opgate.RefusalFor("coder"); why != "" {
		return taskRefusal("only the user can set the lead's spend limit: " + why + " (operator_only)")
	}
	amount := fmt.Sprintf("%.2f", usd)
	if bad := personConfirm(a, leadCapDialogTitle, "Let the lead of chat "+conversationID+" spend at most $"+amount+"? Its child sessions are carved from this limit, and a pursuit's wake-ups count against it."); bad != "" {
		return bad
	}
	return a.jsonResult("coder", "sessions", "settings", "set", "--budget-usd="+amount, "--", conversationID)
}

// MissionChildrenState is `coder sessions mission-children list`; its missionChildrenEnabled is the switch.
func (a *App) MissionChildrenState() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.jsonResult("coder", "sessions", "mission-children", "list")
}
