package task

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The person's side of a blocked_task item: a blocked task of a running mission, which everything that waits on it waits
// for. The person unblocks it on the board, or answers the lead's proposal to drop it:
//
//	drop TASK --proposal N   approve the proposal as read (the inbox's dropProposal.eventId): the task is archived
//	keep TASK --note T       turn the proposal down: the task stays blocked; the note goes to the lead

// fillBlockedView adds the task, why it was blocked and the open proposal. What cannot be read is left out: the person is
// still told the item waits.
func fillBlockedView(ctx context.Context, v *personItemView, store *tasks.Store, db *sql.DB, profileID string, it coderhost.PersonItem, actor tasks.Actor) {
	v.TaskID = it.RefID
	if err := db.QueryRowContext(ctx, `SELECT session_id FROM tasks WHERE id = ? AND profile_id = ?`, it.RefID, profileID).Scan(&v.SessionID); err != nil {
		return
	}
	d, err := store.SessionTask(ctx, profileID, v.SessionID, it.RefID, actor)
	if err != nil {
		return
	}
	v.TaskTitle = d.Task.Title
	for _, e := range d.Events {
		if e.Kind == "blocked" {
			v.BlockedWhy = e.Note
		}
	}
	if p, ok, err := store.PendingDrop(ctx, profileID, v.SessionID, it.RefID, actor); err == nil && ok {
		v.DropProposal = &p
	}
}

func writeBlockedLine(w io.Writer, v personItemView) {
	fmt.Fprintf(w, "%s  task #%d  %s  (session #%d)\n", v.Kind, v.TaskID, taskCut(v.TaskTitle, 60), v.SessionID)
	if v.BlockedWhy != "" {
		fmt.Fprintf(w, "    blocked: %s\n", taskCut(v.BlockedWhy, 160))
	}
	if p := v.DropProposal; p != nil {
		fmt.Fprintf(w, "    the lead proposes to drop it (proposal %d): %s\n", p.EventID, taskCut(p.Reason, 160))
		if p.Replacement != nil {
			fmt.Fprintf(w, "    replaced by: %s\n", taskCut(p.Replacement.Title, 120))
		}
	}
}

// personBlockedAnswer runs one answer to a blocked task's item: the operator check first, then the task id, then the open
// item of that task. A task with no open item is refused.
func (d Deps) personBlockedAnswer(use, short string, run func(cmd *cobra.Command, store *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, session int64, actor tasks.Actor) error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			actor, err := d.personGate(cmd, personWhat)
			if err != nil {
				return err
			}
			if len(args) != 1 {
				return d.InvalidInput("task session person %s takes one task id, written 3 or #3 (got %d arguments)", strings.Fields(use)[0], len(args))
			}
			id, err := d.parseTaskID(args[0])
			if err != nil {
				return err
			}
			return d.withTasks(cmd, func(ctx context.Context, store *tasks.Store, p tasks.Profile) error {
				db, err := d.OpenDB()
				if err != nil {
					return err
				}
				defer db.Close()
				cs := coderhost.NewStore(db.DB)
				it, session, ok, err := cs.BlockedTaskItem(p.ID, id)
				if err != nil {
					return err
				}
				if !ok {
					return d.NotFound("no open person item is about blocked task #%d", id)
				}
				return run(cmd, store, cs, p, it, session, actor)
			})
		},
	}
}

func (d Deps) newPersonDropCmd() *cobra.Command {
	var proposal int64
	cmd := d.personBlockedAnswer("drop TASK --proposal N", "Approve the lead's proposal to drop a blocked task as you read it (--proposal from `person inbox`): it is archived, and what waited for it waits for the replacement, or for nothing",
		func(cmd *cobra.Command, store *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, session int64, actor tasks.Actor) error {
			if !cmd.Flags().Changed("proposal") {
				return d.InvalidInput("task session person drop needs --proposal N, the proposal `task session person inbox` showed you: without it a newer proposal could be approved in its place")
			}
			proof, err := coderhost.ProvePerson(actor)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			// The lead is told in the drop's own transaction: a drop it cannot be told about is not made.
			dropped, repl, err := store.DropTaskAsPersonWith(cmd.Context(), p.ID, session, it.RefID, proposal, actor,
				func(ctx context.Context, x tasks.Queryer, _ tasks.Task, repl *tasks.Task) error {
					words := "dropped"
					if repl != nil {
						words = fmt.Sprintf("dropped; the replacement is task #%d", repl.ID)
					}
					if _, err := cs.TellLeadAboutDropTx(ctx, x, proof, it, coderhost.DropApproved, words); err != nil {
						return fmt.Errorf("the lead could not be told, so nothing was dropped: %w", err)
					}
					return nil
				})
			if err != nil {
				return d.taskErr(err)
			}
			d.startHostForQueued()
			if d.JSONOutput() {
				out := map[string]any{"profile": p, "dropped": dropped, "replacement": repl, "leadTold": true}
				return d.WriteJSON(cmd.OutOrStdout(), out)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Dropped task #%d.", dropped.ID)
			if repl != nil {
				fmt.Fprintf(cmd.OutOrStdout(), " Its replacement is task #%d.", repl.ID)
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return nil
		})
	cmd.Flags().Int64Var(&proposal, "proposal", 0, "The proposal you read in person inbox (required); the drop is refused if another proposal is open")
	return cmd
}

func (d Deps) newPersonKeepCmd() *cobra.Command {
	var note string
	cmd := d.personBlockedAnswer("keep TASK --note TEXT", "Turn down the lead's proposal to drop a blocked task: it stays blocked, the note is kept in its history and sent to the lead",
		func(cmd *cobra.Command, store *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, session int64, actor tasks.Actor) error {
			if strings.TrimSpace(note) == "" {
				return d.InvalidInput("task session person keep needs the words to send (--note)")
			}
			proof, err := coderhost.ProvePerson(actor)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			if err := store.DenyTaskDrop(cmd.Context(), p.ID, session, it.RefID, note, actor); err != nil {
				return d.taskErr(err)
			}
			_, terr := cs.TellLeadAboutDrop(cmd.Context(), proof, it, coderhost.DropDenied, strings.TrimSpace(note))
			if terr == nil {
				d.startHostForQueued()
			}
			if d.JSONOutput() {
				return d.WriteJSON(cmd.OutOrStdout(), map[string]any{"profile": p, "taskId": it.RefID, "kept": true, "leadTold": terr == nil})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Kept task #%d; the proposal to drop it is turned down.\n", it.RefID)
			if terr != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "The lead could not be told: %v\n", terr)
			}
			return nil
		})
	cmd.Flags().StringVar(&note, "note", "", "Why (required): kept in the task's history and sent to the lead")
	return cmd
}
