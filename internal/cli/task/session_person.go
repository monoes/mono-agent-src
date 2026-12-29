package task

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// `task session person`: the person's side of the items a coder session raises for them (the
// person items of the coder host). A giant session's plan waits for the person with no timeout;
// the person lists what waits and answers it here. Every verb is the operator's: an agent can
// never answer a person item, whatever it holds.
//
//	approve ID --rev N  the operator's `session approve` of the plan as read (the inbox's rev), recorded as the person's
//	deny ID --note T  the session stays a draft; the note is kept in its history and told to its lead
//	full ID           the whole plan of one item, under the same rev and digest the inbox carries
//	ask ID --text T   the question is told to the lead; the item stays open
//	answer-ask --ask ID --text T   the answer to a critical ask of a lead (session_person_ask.go)

const personWhat = "answer a person item"

// personItemView is one open item as the person sees it. A plan_approval item carries the session
// and why it is giant; any other kind carries what the item row itself holds.
type personItemView struct {
	ID               int64            `json:"id"`
	Kind             string           `json:"kind"`
	CreatedAt        string           `json:"createdAt"`
	LeadConversation string           `json:"leadConversationId"`
	SessionID        int64            `json:"sessionId,omitempty"`
	Conversation     string           `json:"conversationId,omitempty"` // the chat of the session itself: the agent's pane
	Title            string           `json:"title,omitempty"`
	Goal             string           `json:"goal,omitempty"`
	State            string           `json:"state,omitempty"`
	Reasons          []string         `json:"reasons,omitempty"`
	TaskCount        int              `json:"taskCount,omitempty"`
	Rev              int64            `json:"rev,omitempty"`    // the plan revision the person read: approve passes it back
	Digest           string           `json:"digest,omitempty"` // a hash of the plan's content, passed back with --digest
	Tasks            []personTaskView `json:"tasks,omitempty"`  // the plan's words the digest covers (notes and acceptance cut), so the person reads what they approve
	MaxTasks         int              `json:"maxTasks,omitempty"`
	BudgetUSD        float64          `json:"budgetUsd,omitempty"`
	BudgetShare      float64          `json:"budgetShare,omitempty"`
	Access           string           `json:"access,omitempty"`
	Depth            int              `json:"depth,omitempty"`
	RefID            int64            `json:"refId,omitempty"`
	// An ancestor_question item (session_person_ask.go): the ask. Question is text an agent wrote.
	AskID         int64  `json:"askId,omitempty"`
	Question      string `json:"question,omitempty"`
	AskerTitle    string `json:"askerTitle,omitempty"`
	AncestorTitle string `json:"ancestorTitle,omitempty"`
	Importance    string `json:"importance,omitempty"`
	Level         string `json:"level,omitempty"`
	// A blocked_task item (session_person_drop.go): the task, why it was blocked, and the lead's open proposal to drop it.
	TaskID       int64               `json:"taskId,omitempty"`
	TaskTitle    string              `json:"taskTitle,omitempty"`
	BlockedWhy   string              `json:"blockedWhy,omitempty"`
	DropProposal *tasks.DropProposal `json:"dropProposal,omitempty"`
	// A pursuit_waiting item (session_person_pursuit.go): why the mission's pursuit waits for the person and what they can do,
	// host-written; CheckID is the goal check whose criteria wait for their answers (goal-answer only). NextAction is Next as an
	// id (missionpursuit.NextAction): Next names terminal commands, the app words the id itself.
	Waiting    string `json:"waiting,omitempty"`
	WaitingWhy string `json:"waitingWhy,omitempty"`
	Next       string `json:"next,omitempty"`
	NextAction string `json:"nextAction,omitempty"`
	CheckID    int64  `json:"checkId,omitempty"`
	// A boss_paused or stalled_mission item (session_person_paused.go): the agent's latest
	// message explaining what it needs and, for boss_paused, the front-desk conversation id
	// so the HIL drawer can reply and resume inline.
	LastMessage string `json:"lastMessage,omitempty"`
	FrontDesk   string `json:"frontDeskConversationId,omitempty"`
}

// personTaskView is one task of the plan; long notes and acceptance are cut for the card.
type personTaskView struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	Notes      string  `json:"notes,omitempty"`
	Acceptance string  `json:"acceptance,omitempty"`
	DependsOn  []int64 `json:"dependsOn,omitempty"`
	Truncated  bool    `json:"truncated,omitempty"` // a field was cut: the digest covers more than this shows; `person full` has it whole
}

const personTaskCut = 400

// personTasks lists the plan's tasks; unless full, a long field is cut for the inbox and the task
// says so (Truncated), so the card never offers approval for words it did not show.
func personTasks(ts []tasks.PlanTask, full bool) []personTaskView {
	out := make([]personTaskView, 0, len(ts))
	for _, t := range ts {
		v := personTaskView{ID: t.ID, Title: t.Title, Notes: t.Notes, Acceptance: t.Acceptance, DependsOn: t.DependsOn}
		if !full {
			cut := func(s string) string {
				c := taskCut(s, personTaskCut)
				v.Truncated = v.Truncated || c != s
				return c
			}
			v.Title, v.Notes, v.Acceptance = cut(t.Title), cut(t.Notes), cut(t.Acceptance)
		}
		out = append(out, v)
	}
	return out
}

func (d Deps) newSessionPersonCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "person",
		Short: "The items that wait for you, the person: list them, approve a giant plan, deny it with a note, or ask its lead more (you only)",
		Long: "A session that is giant work (more than 25 tasks, a large share of its parent's budget, more access than its parent, " +
			"a level beyond the working depth) is never approved by an agent: it raises a person item that waits with no timeout. " +
			"`inbox` lists what waits and why; `approve` approves the plan (recorded as the person's approval); `deny --note` leaves the " +
			"session a draft and sends the note to its lead; `ask --text` sends a question to the lead and leaves the item open. " +
			"A blocked task of a running mission waits here too: `drop TASK --proposal N` approves the lead's proposal to drop it, `keep TASK --note` turns it down.",
	}
	cmd.AddCommand(d.newPersonInboxCmd(), d.newPersonFullCmd(), d.newPersonApproveCmd(), d.newPersonDenyCmd(), d.newPersonAskCmd(), d.newPersonAnswerAskCmd(),
		d.newPersonDropCmd(), d.newPersonKeepCmd())
	for _, sub := range cmd.Commands() {
		d.WithJSONErrors(sub)
	}
	return cmd
}

func (d Deps) newPersonInboxCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inbox",
		Short: "List the items that wait for you, oldest first, with why a plan is giant work",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			actor, err := d.personGate(cmd, "list the person items")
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
				items, err := cs.OpenPersonItems(p.ID)
				if err != nil {
					return err
				}
				views := make([]personItemView, 0, len(items))
				for _, it := range items {
					if suppressForPersonInbox(ctx, db.DB, p.ID, it) {
						continue
					}
					v := d.personView(ctx, store, p, it, actor, false)
					switch it.Kind {
					case coderhost.ItemAncestorQuestion:
						fillAskView(&v, cs, p.ID, it)
					case coderhost.ItemBlockedTask:
						fillBlockedView(ctx, &v, store, db.DB, p.ID, it, actor)
					case coderhost.ItemPursuitWaiting:
						fillPursuitWaitView(ctx, &v, db.DB, p.ID, it)
					case coderhost.ItemBossPaused, coderhost.ItemStalledMission, coderhost.ItemChildStuck:
						fillPausedAgentView(ctx, &v, db.DB, p.ID, it)
					}
					views = append(views, v)
				}
				if d.JSONOutput() {
					return d.WriteJSON(cmd.OutOrStdout(), map[string]any{"profile": p, "items": views})
				}
				w := cmd.OutOrStdout()
				if len(views) == 0 {
					fmt.Fprintln(w, "Nothing waits for you.")
				}
				for _, v := range views {
					if v.Kind == coderhost.ItemAncestorQuestion {
						fmt.Fprintf(w, "%s  ask %d  %q asks %q  (%s): %s\n", v.Kind, v.AskID, taskCut(v.AskerTitle, 40), taskCut(v.AncestorTitle, 40), v.Importance, taskCut(v.Question, 160))
						continue
					}
					if v.Kind == coderhost.ItemBlockedTask {
						writeBlockedLine(w, v)
						continue
					}
					if v.Kind == coderhost.ItemPursuitWaiting {
						writePursuitWaitLine(w, v)
						continue
					}
					if v.Kind == coderhost.ItemFinishDecide {
						fmt.Fprintf(w, "%s  item %d  the host's check did not settle the boss's finish: `doomsday finish --begin` finishes the run, or it goes on\n", v.Kind, v.ID)
						continue
					}
					if v.SessionID == 0 {
						fmt.Fprintf(w, "%s  item %d  (answer it where it was raised)\n", v.Kind, v.ID)
						continue
					}
					fmt.Fprintf(w, "%s  session #%d  %s  %d tasks, %s\n", v.Kind, v.SessionID, taskCut(v.Title, 60), v.TaskCount, money(v.BudgetUSD))
					for _, r := range v.Reasons {
						fmt.Fprintf(w, "    giant: %s\n", taskCut(r, 160))
					}
				}
				return nil
			})
		},
	}
}

// personView fills what the item row does not hold. A session that cannot be read is listed
// as the bare item: the person is still told something waits.
func (d Deps) personView(ctx context.Context, store *tasks.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, full bool) personItemView {
	v := personItemView{ID: it.ID, Kind: it.Kind, CreatedAt: it.CreatedAt, LeadConversation: it.ConversationID}
	if it.Kind != coderhost.ItemPlanApproval {
		v.RefID = it.RefID
		return v
	}
	v.SessionID = it.RefID
	se, pv, err := store.SessionWithPlan(ctx, p.ID, it.RefID, actor)
	if err != nil {
		return v
	}
	v.Conversation, v.Title, v.Goal, v.State = se.ConversationID, se.Title, se.Goal, string(se.State)
	v.MaxTasks, v.Access, v.Depth = se.MaxTasks, se.AccessLevel, se.Depth
	v.Rev, v.Digest, v.Tasks = pv.Rev, pv.Digest, personTasks(pv.Tasks, full)
	if f, err := store.GiantFactsOf(ctx, p.ID, it.RefID, actor); err == nil {
		v.Reasons, v.TaskCount, v.BudgetUSD, v.BudgetShare = f.Reasons, f.TaskCount, f.BudgetUSD, f.BudgetShare
	}
	return v
}

// personAnswer runs one answering verb: the operator check comes first, then the session id, then
// the open item of that session. A session with no open item is refused, so these verbs cannot be
// used to approve or answer for a plan nobody raised.
func (d Deps) personAnswer(use, short string, wordsFlag, wordsHelp string, run func(cmd *cobra.Command, store *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, text string) error) *cobra.Command {
	var words string
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			actor, err := d.personGate(cmd, personWhat)
			if err != nil {
				return err
			}
			if len(args) != 1 {
				return d.InvalidInput("task session person %s takes one session id, written 3 or #3 (got %d arguments)", strings.Fields(use)[0], len(args))
			}
			id, err := d.parseSessionID(args[0])
			if err != nil {
				return err
			}
			if wordsFlag != "" && strings.TrimSpace(words) == "" {
				return d.InvalidInput("task session person %s needs the words to send (--%s)", strings.Fields(use)[0], wordsFlag)
			}
			return d.withTasks(cmd, func(ctx context.Context, store *tasks.Store, p tasks.Profile) error {
				db, err := d.OpenDB()
				if err != nil {
					return err
				}
				defer db.Close()
				cs := coderhost.NewStore(db.DB)
				it, ok, err := cs.PlanApprovalItem(p.ID, id)
				if err != nil {
					return err
				}
				if !ok {
					return d.NotFound("no open person item asks for the approval of session #%d", id)
				}
				return run(cmd, store, cs, p, it, actor, strings.TrimSpace(words))
			})
		},
	}
	if wordsFlag != "" {
		cmd.Flags().StringVar(&words, wordsFlag, "", wordsHelp)
	}
	return cmd
}

func (d Deps) newPersonFullCmd() *cobra.Command {
	return d.personAnswer("full ID", "Show the whole plan of one waiting item, no field cut, under the rev and digest `person inbox` carries (nothing is changed)", "", "",
		func(cmd *cobra.Command, store *tasks.Store, _ *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, _ string) error {
			v := d.personView(cmd.Context(), store, p, it, actor, true)
			if d.JSONOutput() {
				return d.WriteJSON(cmd.OutOrStdout(), map[string]any{"profile": p, "item": v})
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "session #%d  %s  rev %d\n", v.SessionID, v.Title, v.Rev)
			for _, tk := range v.Tasks {
				fmt.Fprintf(w, "#%d  %s\n", tk.ID, tk.Title)
				if tk.Notes != "" {
					fmt.Fprintf(w, "    %s\n", tk.Notes)
				}
				if tk.Acceptance != "" {
					fmt.Fprintf(w, "    done when: %s\n", tk.Acceptance)
				}
			}
			return nil
		})
}

func (d Deps) newPersonApproveCmd() *cobra.Command {
	var rev int64
	var digest string
	cmd := d.personAnswer("approve ID --rev N", "Approve the plan of a giant session as you read it (--rev from `person inbox`): its tasks become Ready and it runs (recorded as the person's approval)", "", "",
		func(cmd *cobra.Command, store *tasks.Store, _ *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, _ string) error {
			if !cmd.Flags().Changed("rev") {
				return d.InvalidInput("task session person approve needs --rev N, the plan revision `task session person inbox` showed you: " +
					"without it a lead could change the plan after you read it and your approval would cover the new text")
			}
			se, err := store.ApproveSessionAsPerson(cmd.Context(), p.ID, it.RefID, actor, tasks.PlanGuard{Rev: rev, Digest: digest})
			if err != nil {
				return d.taskErr(err)
			}
			return d.writeContinued(cmd, p, se, "Approved", actor)
		})
	cmd.Flags().Int64Var(&rev, "rev", 0, "The plan revision you read in person inbox (required); the approval is refused if the plan moved")
	cmd.Flags().StringVar(&digest, "digest", "", "The plan digest person inbox showed (optional): also refuses a plan whose content differs")
	return cmd
}

func (d Deps) newPersonDenyCmd() *cobra.Command {
	return d.personAnswer("deny ID --note TEXT", "Turn the plan down: the session stays a draft, the note is kept in its history and sent to its lead",
		"note", "Why (required): kept in the session's history and sent to its lead",
		func(cmd *cobra.Command, store *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, note string) error {
			// One transaction closes the item and writes the history; the lead is told after it commits.
			proof, err := coderhost.ProvePerson(actor)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			if _, err := cs.DenyPlan(cmd.Context(), proof, it, actor.Label(), note); err != nil {
				return d.InvalidInput("%v", err)
			}
			d.startHostForQueued()
			se, err := store.GetSession(cmd.Context(), p.ID, it.RefID, actor)
			if err != nil {
				return d.taskErr(err)
			}
			return d.writeSession(cmd, p, se, "Denied")
		})
}

func (d Deps) newPersonAskCmd() *cobra.Command {
	return d.personAnswer("ask ID --text TEXT", "Send a question about the plan to its lead; the item stays open",
		"text", "Your question (required), sent to the lead as quoted data",
		func(cmd *cobra.Command, _ *tasks.Store, cs *coderhost.Store, p tasks.Profile, it coderhost.PersonItem, actor tasks.Actor, text string) error {
			proof, err := coderhost.ProvePerson(actor)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			c, err := cs.TellLeadAboutPlan(cmd.Context(), proof, p.ID, it.ConversationID, it.RefID, coderhost.PlanAsked, text)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			d.startHostForQueued()
			if d.JSONOutput() {
				return d.WriteJSON(cmd.OutOrStdout(), map[string]any{"profile": p, "sessionId": it.RefID, "commandId": c.ID, "item": "open"})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Asked the lead of session #%d; the item stays open.\n", it.RefID)
			return nil
		})
}
