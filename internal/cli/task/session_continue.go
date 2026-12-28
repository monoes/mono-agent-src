package task

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// writeContinued is writeSession for the operator's approve and resume: a running mission led from a host session
// gets its lead's next turn queued, and the coder host started for it, as `coder sessions send` does. A lead that is not
// a host session is not started here (the app or the person continues it); one the mission's pursuit wakes is not either,
// and the JSON says so (continuation status "pursuit"), so the app does not start a turn of its own. An agent's approve
// queues nothing. The JSON carries a continuation only when one was queued or the pursuit drives the lead; the text says
// when none was.
func (d Deps) writeContinued(cmd *cobra.Command, p tasks.Profile, se tasks.Session, verb string, actor tasks.Actor) error {
	var cont map[string]any
	note := ""
	if actor.Kind != tasks.Agent && se.State == tasks.SessionRunning && se.ConversationID != "" {
		var c coderhost.Command
		declined := ""
		queue := func() (bool, error) {
			db, err := d.OpenDB()
			if err != nil {
				return false, err
			}
			defer db.Close()
			c, declined, err = coderhost.NewStore(db.DB).QueueMissionContinue(p.ID, se.ConversationID, se.ID, se.Rev)
			return err == nil && declined == "", err
		}
		_, err := d.sendStartingHost(queue)
		switch {
		case c.ID != 0:
			cont = map[string]any{"turnId": c.TurnID, "commandId": c.ID, "status": "queued"}
			if err != nil {
				cont["hostError"] = err.Error()
				note = fmt.Sprintf("its lead's next turn is queued, but the coder host could not be started (%v): start it with `coder host run`", err)
			}
		case err != nil:
			note = fmt.Sprintf("its lead's next turn could not be queued (%v): open its conversation and continue it", err)
		case declined == coderhost.ContinuePursuit:
			cont = map[string]any{"status": "pursuit"}
			note = "no turn was queued for its lead: the mission's pursuit wakes it"
		default:
			note = "no turn was queued for its lead (it is not a coder host session): continue it from its conversation if it does not start"
		}
	}
	if d.JSONOutput() {
		out := map[string]any{"profile": p, "session": se}
		if cont != nil {
			out["continuation"] = cont
		}
		return d.WriteJSON(cmd.OutOrStdout(), out)
	}
	if err := d.writeSession(cmd, p, se, verb); err != nil {
		return err
	}
	if cont != nil && cont["status"] == "queued" {
		fmt.Fprintf(cmd.OutOrStdout(), "Queued its lead's next turn (%s); the coder host starts it when the session is free.\n", cont["turnId"])
	}
	if note != "" {
		fmt.Fprintln(cmd.OutOrStdout(), "Note: "+note+".")
	}
	return nil
}

// sendStartingHost is Deps.SendStartingHost, or queue alone when no host can be started (tests, builds without one).
func (d Deps) sendStartingHost(queue func() (bool, error)) (bool, error) {
	if d.SendStartingHost == nil {
		_, err := queue()
		return false, err
	}
	return d.SendStartingHost(queue)
}

// startHostForQueued wakes the coder host (best-effort) after a person verb has already queued a
// command to coder_session_commands so the answer is delivered immediately even if the host exited
// while waiting for the person.
func (d Deps) startHostForQueued() {
	if d.SendStartingHost == nil {
		return
	}
	_, _ = d.SendStartingHost(func() (bool, error) { return true, nil })
}
