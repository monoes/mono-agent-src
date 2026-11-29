package task

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// writeContinued is writeSession for the operator's approve and resume: a running mission led from a host session
// gets its lead's next turn queued, as the app starts it. A lead that is not a host session is not started here
// (the app or the person continues it), nor one the mission's pursuit wakes; an agent's approve queues nothing. The
// JSON carries a continuation only when one was queued; the text says when none was.
func (d Deps) writeContinued(cmd *cobra.Command, p tasks.Profile, se tasks.Session, verb string, actor tasks.Actor) error {
	var cont map[string]any
	note := ""
	if actor.Kind != tasks.Agent && se.State == tasks.SessionRunning && se.ConversationID != "" {
		db, err := d.OpenDB()
		if err != nil {
			return err
		}
		c, ok, err := coderhost.NewStore(db.DB).QueueMissionContinue(p.ID, se.ConversationID, se.ID, se.Rev)
		db.Close()
		switch {
		case err != nil:
			note = fmt.Sprintf("its lead's next turn could not be queued (%v): open its conversation and continue it", err)
		case ok:
			cont = map[string]any{"turnId": c.TurnID, "commandId": c.ID, "status": "queued"}
		default:
			note = "no turn was queued for its lead (it is not a coder host session, or the mission's pursuit wakes it): continue it from its conversation if it does not start"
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
	if cont != nil {
		fmt.Fprintf(cmd.OutOrStdout(), "Queued its lead's next turn (%s); the coder host starts it when the session is free.\n", cont["turnId"])
	} else if note != "" {
		fmt.Fprintln(cmd.OutOrStdout(), "Note: "+note+".")
	}
	return nil
}
