package main

import (
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/workflowrun"
)

// opRow is one operator-only verb that asks the shared gate (opgate). path is its place in the command
// tree (the key client_mode_test.go uses); build and args reach it from a test. recovery marks a verb that
// repairs an install: it must not lock the operator out when the database cannot be read. The guards in
// gate_operator_only_guard_test.go compare this table with the command tree and with the sources.
type opRow struct {
	path     string
	build    func(*globalConfig) *cobra.Command
	args     []string
	recovery bool
}

// operatorOnlyRows is the table of the verbs converted to the turn-aware gate so far (issue 1333). A
// later change that converts more verbs adds rows here and removes them from the pending lists of the
// guards.
func operatorOnlyRows() []opRow {
	return append(append(append(append(append(append(operatorOnlyRowsPR2(), operatorOnlyRowsPR3()...), operatorOnlyRowsPR4()...), operatorOnlyRowsPR5()...), operatorOnlyRowsPR6()...), operatorOnlyRowsOrgProposal()...), []opRow{
		{path: "hil expire", build: newHILCmd, args: []string{"expire", "no-such-send"}},
		// Lifting a do-not-contact mark or granting consent lets sends reach a person again (#1929).
		{path: "people unsuppress", build: newPeopleCmd, args: []string{"unsuppress", "no-such-person"}},
		{path: "people consent", build: newPeopleCmd, args: []string{"consent", "no-such-person", "--set", "granted"}},
		{path: "nodejs remove", build: newNodejsCmd, args: []string{"remove", "--yes"}},
		{path: "api key create", build: newAPICmd, args: []string{"key", "create", "--name", "x"}},
		{path: "api key update", build: newAPICmd, args: []string{"key", "update", "k1", "--name", "y"}},
		{path: "api key revoke", build: newAPICmd, args: []string{"key", "revoke", "k1", "--yes"}},
		{path: "api config set", build: newAPICmd, args: []string{"config", "set", "--max-concurrent", "2", "--yes"}},
		{path: "api config unset", build: newAPICmd, args: []string{"config", "unset", "--all", "--yes"}},
		{path: "secret agent-access", build: newSecretCmd, args: []string{"agent-access", "strict"}},
		{path: "secret agent-access audit", build: newSecretCmd, args: []string{"agent-access", "audit", "--clear"}},
		{path: "secret rebind", build: newSecretCmd, args: []string{"rebind"}, recovery: true},
		{path: "secret export", build: newSecretCmd, args: []string{"export", "--output", "{tmp}"}},
		{path: "connect get-oauth-client", build: newConnectCmd, args: []string{"get-oauth-client", "github", "--reveal"}},
		{path: "profile info get", build: newProfileCmd, args: []string{"info", "get", "--reveal"}},
		{path: "workflow run", build: newWorkflowRunWithFullOutputs, args: []string{"no-such-workflow", "--full-outputs"}},
		{path: "doomsday start", build: newDoomsdayCmd, args: []string{"start", "--charter", "{tmp}", "--yes-i-lift", "--hash", "x"}},
		{path: "doomsday run", build: newDoomsdayCmd, args: []string{"run", "a goal", "--budget", "1", "--boss", "a/b", "--verifier", "c/d"}},
		{path: "doomsday stop", build: newDoomsdayCmd, args: []string{"stop"}},
		{path: "doomsday probe", build: newDoomsdayCmd, args: []string{"probe"}},
		{path: "doomsday finish", build: newDoomsdayCmd, args: []string{"finish"}},
		// The boss session of a run started from a chat: it creates a conversation and a session, so only the user.
		// Steering of an open-ended run's boss: a message to a full-access turn, so only the user (a session's turn never is).
		// A refused turn written into a transcript: forged text there reads as the host's own message.
		{path: "chat history refused", build: newChatCmd, args: []string{"history", "refused", "c1", "--reason", "x"}},
		// A button press on a surface: it can approve what an agent asked for, so only the user.
		{path: "chat ui action", build: newChatCmd, args: []string{"ui", "action", "c1", "--action", "{}"}},
		{path: "coder sessions steer", build: newCoderCmd, args: []string{"sessions", "steer", "c1", "x"}},
		{path: "doomsday boss new", build: newDoomsdayCmd, args: []string{"boss", "new", "--conversation", "c1"}},
		{path: "doomsday rubric", build: newDoomsdayCmd, args: []string{"rubric", "c1", "approve", "--dossier", "abcdef12"}},
		// B5 control room: read-only, but the feed shows run internals, so the same gate.
		{path: "doomsday overview", build: newDoomsdayCmd, args: []string{"overview"}},
		{path: "doomsday feed", build: newDoomsdayCmd, args: []string{"feed"}},
	}...)
}

// newWorkflowRunWithFullOutputs is `workflow run` with the flag the real tree binds to workflowrun.FullOutputs
// (root.go): the run command alone does not carry it.
func newWorkflowRunWithFullOutputs(cfg *globalConfig) *cobra.Command {
	c := newWorkflowRunCmd(cfg)
	c.Flags().BoolVar(&workflowrun.FullOutputs, "full-outputs", false, "")
	return c
}
