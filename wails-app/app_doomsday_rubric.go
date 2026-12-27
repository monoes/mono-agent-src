package main

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// ─── The rubrics of an open-ended finish (#1835) ────────────────────────────
//
// A finish whose rubric criteria wait for the person shows them in the control room, and the person answers each one there:
// `doomsday rubric` lists them (statement, dossier, dossier hash) and `doomsday rubric ID approve|reject --dossier HASH`
// records one answer. The answer is asked again in a native dialog after the operator gate; the CLI checks the gate again and
// refuses an answer whose dossier changed since it was shown. The argv is fixed here (doomsdayRubricArgv): nothing the page
// sends becomes a flag. Once every rubric is answered the host carries a finish the boss asked for on by itself (#1861); a
// finish begun in the terminal is driven there (`doomsday finish`).

const doomsdayRubricNoteMax = 200 // the finish's own cap on a note

var (
	rubricIDRe   = regexp.MustCompile(`^c[0-9]{1,4}$`)
	rubricHashRe = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

// doomsdayRubricArgv is the argv of `doomsday rubric` for profile: the list with no id, else one answer. id is a criterion id
// (c0, c1, ...), hash the dossier hash the person was shown, note at most doomsdayRubricNoteMax characters of one line.
func doomsdayRubricArgv(profile, id string, approve bool, hash, note string) ([]string, error) {
	if id == "" {
		return scopedCLIArgs(profile, "doomsday", "rubric")
	}
	if !rubricIDRe.MatchString(id) {
		return nil, errors.New("not a rubric id: " + id)
	}
	if !rubricHashRe.MatchString(hash) {
		return nil, errors.New("the dossier hash is 8 to 64 lowercase hex digits")
	}
	if utf8.RuneCountInString(note) > doomsdayRubricNoteMax || strings.IndexFunc(note, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return nil, fmt.Errorf("the note is one line of at most %d characters", doomsdayRubricNoteMax)
	}
	verdict := "reject"
	if approve {
		verdict = "approve"
	}
	args := []string{"doomsday", "rubric", id, verdict, "--dossier=" + hash}
	if note != "" {
		args = append(args, "--note="+note)
	}
	return scopedCLIArgs(profile, args...)
}

// DoomsdayRubrics is `doomsday rubric`: the rubrics of the finish that wait for the person, each {id, statement, dossier, hash}.
func (a *App) DoomsdayRubrics() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	pid, err := a.profileID()
	if err != nil {
		return aiError(err)
	}
	argv, _ := doomsdayRubricArgv(pid, "", false, "", "")
	return a.doomsdayRubricRun(argv)
}

// DoomsdayRubricDecide records the person's answer on one rubric after the native dialog. approve false is a reject, which
// parks the finish; an approve never finishes by itself.
func (a *App) DoomsdayRubricDecide(id string, approve bool, dossierHash, note string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	pid, err := a.profileID()
	if err != nil {
		return aiError(err)
	}
	argv, err := doomsdayRubricArgv(pid, id, approve, dossierHash, note)
	if err != nil {
		return taskRefusal(err.Error())
	}
	if why := opgate.RefusalFor("doomsday"); why != "" {
		return taskRefusal("only the user can answer a rubric of the finish: " + why + " (operator_only)")
	}
	body := fmt.Sprintf("Approve rubric %s of the open-ended run's finish? You confirm the dossier you read (hash %s) meets it. An approve does not finish the run by itself.", id, dossierHash[:8])
	if !approve {
		body = fmt.Sprintf("Reject rubric %s of the open-ended run's finish (dossier %s)? A reject parks the finish: the run is not finished until another round passes.", id, dossierHash[:8])
	}
	if bad := personConfirm(a, rubricDialogTitle, body); bad != "" {
		return bad
	}
	return a.doomsdayRubricRun(argv)
}

// doomsdayRubricRun runs a rubric argv and returns the CLI's document (the list, or {"ok":true,"output"} for an answer, whose
// output is the CLI's line), or the {"error"} shape.
func (a *App) doomsdayRubricRun(argv []string) string {
	out, errText, truncated, err := a.execDoomsday(doomsdayReadTimeout, argv, nil)
	if truncated {
		return aiError(errors.New("the rubric document was too large to read"))
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return cliResultJSON("monoagentcli", []byte(out), &exec.ExitError{ProcessState: ee.ProcessState, Stderr: []byte(errText)})
		}
		return aiError(err)
	}
	if len(argv) > 5 { // an answer prints a line, not a document
		return stopDoc(true, out, "", "")
	}
	return cliResultJSON("monoagentcli", []byte(out), nil)
}
