package main

// ─── The person's confirmations beside the start dialogs ────────────────────
//
// The mission and open-ended panels let the person do a few things in the app that the terminal did before: resume a paused
// pursuit (spending restarts), answer a rubric of a finish, choose the pursuit's judge model, restart the coder host, set the
// lead's spend limit and answer a mission's goal check. Each binding asks in a native dialog (personConfirm: a script in the page can raise it, it cannot click
// it) after the operator gate and before the CLI runs; the CLI keeps its own checks. These are their titles and, for macOS,
// their affirmative buttons.

const (
	resumeDialogTitle      = "Resume a mission pursuit"
	rubricDialogTitle      = "Answer a rubric of the finish"
	judgeDialogTitle       = "Choose the pursuit's judge model"
	hostRestartDialogTitle = "Restart the coder host"
	leadCapDialogTitle     = "Set the lead's spend limit"
	goalAnswerDialogTitle  = "Answer a mission's goal check"
)

var personConfirmLabels = map[string]string{
	resumeDialogTitle:      "Resume",
	rubricDialogTitle:      "Record answer",
	judgeDialogTitle:       "Save judge",
	hostRestartDialogTitle: "Restart",
	leadCapDialogTitle:     "Set limit",
	goalAnswerDialogTitle:  "Record answer",
}
