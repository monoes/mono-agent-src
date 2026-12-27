// wails-app/app_person_items.go
//
// The person items a coder session raises for the person (a giant session's plan waits with no
// timeout): the list, and the three ways to answer. The GUI only renders; each binding runs
// `monoagentcli --profile <active> --json task session person …` and returns the CLI's document
// verbatim, or its {"error","code"}. Who may answer, which session has an item and what each
// answer does are the CLI's rules. User text goes in the --flag=value form, so text that starts
// with a dash is never a flag.
package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// PersonItemsList is `task session person inbox`: {"items":[…]} with each item's kind, session,
// agent chat, why it is giant work and its numbers.
func (a *App) PersonItemsList() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.taskCLI("", "session", "person", "inbox")
}

// PersonItemApprove is `task session person approve ID --rev=N [--digest=HASH]`: the revision and
// digest are the ones the inbox showed, so a plan that changed since is refused (code plan_changed).
func (a *App) PersonItemApprove(sessionID, rev int64, digest string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionID)
	if bad != "" {
		return bad
	}
	if rev <= 0 {
		return taskRefusal("the plan revision you read is missing: reload and read the plan again")
	}
	args := []string{"session", "person", "approve", sid, "--rev=" + strconv.FormatInt(rev, 10)}
	if d := strings.TrimSpace(digest); d != "" {
		args = append(args, "--digest="+d)
	}
	return a.taskCLI("", args...)
}

// PersonItemDeny is `task session person deny ID --note=TEXT`.
func (a *App) PersonItemDeny(sessionID int64, note string) string {
	return a.personAnswer(sessionID, note, "deny", "--note=")
}

// PersonItemAsk is `task session person ask ID --text=TEXT`.
func (a *App) PersonItemAsk(sessionID int64, text string) string {
	return a.personAnswer(sessionID, text, "ask", "--text=")
}

func (a *App) personAnswer(sessionID int64, words, verb string, flag ...string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionID)
	if bad != "" {
		return bad
	}
	args := []string{"session", "person", verb, sid}
	if len(flag) > 0 {
		if strings.TrimSpace(words) == "" {
			return taskRefusal("write your words first")
		}
		args = append(args, flag[0]+words)
	}
	return a.taskCLI("", args...)
}

// PersonItemShow is `task session person full ID`: the whole plan of one waiting item, no field
// cut, with the rev and digest the inbox carries.
func (a *App) PersonItemShow(sessionID int64) string {
	return a.personAnswer(sessionID, "", "full")
}

// ─── A pursuit that waits for the person (#1833) ────────────────────────────
//
// A pursuit_waiting item of the inbox names the mission, why it waits and what the person can do; when the goal check's rubric
// criteria wait for their answers it names the check. PersonGoalCheck reads it (`task session goal check ID`) and
// PersonGoalAnswer answers one criterion (`task session goal answer ID --check --criterion --yes|--no --dossier [--note]`) after
// the person confirms in a native dialog; the CLI checks again that they are the user and that the check is the one they read.

var (
	goalCriterionRe = regexp.MustCompile(`^c[0-9]{1,4}$`)
	goalDossierRe   = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

// goalAnswerNoteMax mirrors the CLI's cap on a note (missionpursuit.MaxNoteBytes).
const goalAnswerNoteMax = 500

// PersonGoalCheck is `task session goal check ID`: the latest check of the mission's goal (rubric, machine results, the
// checker's verdict, the dossier hash, and notice when it ran unconfined).
func (a *App) PersonGoalCheck(sessionID int64) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	sid, bad := sessionIDArg(sessionID)
	if bad != "" {
		return bad
	}
	return a.taskCLI("", "session", "goal", "check", sid)
}

// goalAnswerArgs builds the argv of one answer from typed values; anything that is not an id, a hash or a one-line note is refused.
func goalAnswerArgs(sessionID, checkID int64, criterion string, yes bool, note, dossier string) ([]string, string) {
	sid, bad := sessionIDArg(sessionID)
	if bad != "" {
		return nil, bad
	}
	if checkID <= 0 || !goalCriterionRe.MatchString(criterion) || !goalDossierRe.MatchString(dossier) {
		return nil, taskRefusal("the check, the criterion and the dossier are the ones the goal check showed")
	}
	if len(note) > goalAnswerNoteMax || strings.IndexFunc(note, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return nil, taskRefusal("the note is one line of at most 500 bytes")
	}
	verdict := "--no"
	if yes {
		verdict = "--yes"
	}
	args := []string{"session", "goal", "answer", sid, "--check=" + strconv.FormatInt(checkID, 10), "--criterion=" + criterion, verdict, "--dossier=" + dossier}
	if strings.TrimSpace(note) != "" {
		args = append(args, "--note="+note)
	}
	return args, ""
}

// PersonGoalAnswer answers one rubric criterion of a goal check after the native dialog (owner decision, #1833): a yes on every
// criterion accepts the goal; a no ends the check as rejected and the note goes to the lead.
func (a *App) PersonGoalAnswer(sessionID, checkID int64, criterion string, yes bool, note, dossier string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	args, bad := goalAnswerArgs(sessionID, checkID, criterion, yes, note, dossier)
	if bad != "" {
		return bad
	}
	if why := opgate.RefusalFor("people"); why != "" {
		return taskRefusal("only the user can answer a mission's goal check: " + why + " (operator_only)")
	}
	body := fmt.Sprintf("Answer YES to criterion %s of goal check #%d of mission #%d? A yes on every criterion accepts the goal (closing the mission stays yours).", criterion, checkID, sessionID)
	if !yes {
		body = fmt.Sprintf("Answer NO to criterion %s of goal check #%d of mission #%d? The check ends as rejected and the mission keeps working; your note goes to the lead.", criterion, checkID, sessionID)
	}
	if bad := personConfirm(a, goalAnswerDialogTitle, body); bad != "" {
		return bad
	}
	return a.taskCLI("", args...)
}
