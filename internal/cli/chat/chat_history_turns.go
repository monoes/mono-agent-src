package chat

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/aitask"
	"github.com/monoes/mono-agent/internal/aitask/budget"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/dynorg"
)

func newChatHistoryTurnsCmd(cfg *Deps) *cobra.Command {
	var cursor string
	var limit int
	var cards, events bool
	var skip []string
	cmd := &cobra.Command{
		Use:   "turns <conversation-id>",
		Short: "List a conversation's turns, newest first",
		Long: "List a conversation's turns, newest first. The turns that only carry cards (a button press, approvals " +
			"shown by `chat ui sync-hil`) are not turns of the chat and are left out; --cards lists those instead. " +
			"With --cards, --events gives each one with its events in this one call, newest first up to a size limit " +
			"(older ones are then left out; the turns in --skip count toward it, so a later read returns only newer " +
			"turns), and --skip leaves out the turns the caller already has. Every card turn of a card that still " +
			"waits for the person is given however old it is, past the limit and past --limit.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := chatLimit(limit, 50, 200)
			if err != nil {
				return err
			}
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			if _, err := store.GetConversation(args[0], profileID); err != nil {
				return chatStoreErr(err)
			}
			if !cards && (events || len(skip) > 0) {
				return clicore.InvalidInput("--events and --skip go with --cards")
			}
			list := store.ListTurns
			if cards {
				list = store.ListCardTurns
			}
			turns, next, err := list(args[0], profileID, cursor, n)
			if err != nil {
				return err
			}
			if events {
				page, err := cardTurnsWithEvents(store, profileID, args[0], turns, skip)
				if err != nil {
					return err
				}
				page.NextCursor = next
				return clicore.PrintJSON(page)
			}
			page := chatTurnPage{Items: []ai.TurnRecord{}, NextCursor: next}
			for _, t := range turns {
				page.Items = append(page.Items, t.Record())
			}
			if cfg.JSONOutput() {
				return clicore.PrintJSON(page)
			}
			for _, t := range page.Items {
				fmt.Printf("%s  %-11s %s  %s\n", t.ID, t.Status, t.CreatedAt, firstLineOf(t.Prompt))
				if t.Status == string(chatevents.StatusFailed) && t.Reason != "" {
					fmt.Printf("    reason: %s\n", ai.CleanFailureText(t.Reason, ai.MaxRefusalReasonRunes))
				}
			}
			if next != "" {
				fmt.Printf("more: --cursor %q\n", next)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&cards, "cards", false, "List the card turns instead of the chat's own turns")
	cmd.Flags().BoolVar(&events, "events", false, "With --cards: give each turn with its events (JSON)")
	cmd.Flags().StringSliceVar(&skip, "skip", nil, "With --cards: turn ids to leave out")
	cmd.Flags().StringVar(&cursor, "cursor", "", "next_cursor from the previous page")
	cmd.Flags().IntVar(&limit, "limit", 0, "Page size (default 50, max 200)")
	return cmd
}

func newChatHistoryTurnCmd(cfg *Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "turn <conversation-id> <turn-id>",
		Short: "Show one turn",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			t, err := turnInConversation(store, profileID, args[0], args[1])
			if err != nil {
				return err
			}
			if cfg.JSONOutput() {
				return clicore.PrintJSON(t.Record())
			}
			fmt.Printf("id:       %s\nstatus:   %s\nreason:   %s\nlast seq: %d\ncreated:  %s\nprompt:   %s\n",
				t.ID, t.Status, ai.CleanFailureText(t.Reason, ai.MaxRefusalReasonRunes), t.LastCommittedSeq, t.CreatedAt, ai.CleanFailureText(t.Prompt, 20000))
			return nil
		},
	}
}

func newChatHistoryEventsCmd(cfg *Deps) *cobra.Command {
	var afterSeq int64
	var limit int
	var agent string
	var follow bool
	var wait time.Duration
	cmd := &cobra.Command{
		Use:   "events <conversation-id> <turn-id>",
		Short: "Show a turn's events after --after-seq, oldest first, with the turn's status",
		Long: "Show a turn's events after --after-seq, oldest first, with the turn's status. --follow instead " +
			"writes each event as one line (with --json: one event object per line, and `{}` every few seconds " +
			"of silence) as it is committed, until the turn ends; the sign-in is checked again before every read. " +
			"--wait also waits that long for a turn that does not exist yet (exit 2 when it never does). " +
			"--limit is then the size of one read.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := chatLimit(limit, 500, 1000)
			if err != nil {
				return err
			}
			if afterSeq < 0 {
				return clicore.InvalidInput("--after-seq must not be negative")
			}
			if wait < 0 || (wait > 0 && !follow) {
				return clicore.InvalidInput("--wait takes a positive duration and goes with --follow")
			}
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			if follow {
				return followEvents(cmd.Context(), cmd.OutOrStdout(), store, followOptions{
					profileID: profileID, conversationID: args[0], turnID: args[1], agent: agent,
					afterSeq: afterSeq, pageSize: n, wait: wait, json: cfg.JSONOutput(),
				})
			}
			t, err := turnInConversation(store, profileID, args[0], args[1])
			if err != nil {
				return err
			}
			evs, err := store.GetEvents(args[0], args[1], profileID, afterSeq, n)
			if err != nil {
				return err
			}
			page := chatEventPage{Items: []chatevents.Record{}, Turn: t.Record(), LastCommittedSeq: t.LastCommittedSeq, HasMore: len(evs) == n}
			for _, ev := range evs {
				// --agent keeps one dynamic-org agent's events; has_more
				// and paging still follow the unfiltered page.
				if r := ev.Record(); agent == "" || eventAgentID(r) == agent {
					page.Items = append(page.Items, r)
				}
			}
			if cfg.JSONOutput() {
				return clicore.PrintJSON(page)
			}
			for _, ev := range page.Items {
				fmt.Printf("%4d  %s  %-15s %s\n", ev.Seq, ev.At, ev.Type, ev.Payload)
			}
			fmt.Printf("turn %s: %s (last seq %d)\n", t.ID, t.Status, t.LastCommittedSeq)
			return nil
		},
	}
	cmd.Flags().Int64Var(&afterSeq, "after-seq", 0, "Only events with a higher seq")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum events (default 500, max 1000); has_more is true when a full page came back")
	cmd.Flags().StringVar(&agent, "agent", "", "Dynamic org: only this agent's events (a worker id such as w1, or lead)")
	cmd.Flags().BoolVar(&follow, "follow", false, "Keep writing events as they are committed, until the turn ends")
	cmd.Flags().DurationVar(&wait, "wait", 0, "With --follow: how long to wait for a turn that does not exist yet (e.g. 1s)")
	return cmd
}

// parseTurnStatus accepts only the terminal statuses.
func parseTurnStatus(s string) (chatevents.TurnStatus, error) {
	switch st := chatevents.TurnStatus(s); st {
	case chatevents.StatusCompleted, chatevents.StatusFailed, chatevents.StatusCancelled, chatevents.StatusInterrupted:
		return st, nil
	}
	return "", clicore.InvalidInput("--status must be completed, failed, cancelled or interrupted (got %q)", s)
}

func newChatHistoryFinishCmd(cfg *Deps) *cobra.Command {
	var status, reason, exitCode string
	cmd := &cobra.Command{
		Use:   "finish <conversation-id> <turn-id>",
		Short: "Finalize an active turn whose runner died, recording its turn.finished event",
		Long: "Moves an active turn to a terminal status and journals its turn.finished event, once: " +
			"a turn that is already finished is left alone (finalized: false). The desktop app calls " +
			"this when a `chat --turn` process it stopped or lost exits without finishing its own turn.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := parseTurnStatus(status)
			if err != nil {
				return err
			}
			var code *int
			if exitCode != "" {
				v, err := strconv.Atoi(exitCode)
				if err != nil {
					return clicore.InvalidInput("--exit-code must be an integer")
				}
				code = &v
			}
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			if _, err := turnInConversation(store, profileID, args[0], args[1]); err != nil {
				return err
			}
			ev, already, err := store.FinalizeTurn(profileID, args[0], args[1], st, reason, code, true)
			if err != nil {
				return err
			}
			t, err := store.GetTurn(args[1], profileID)
			if err != nil {
				return chatStoreErr(err)
			}
			res := chatFinishResult{Finalized: !already, Turn: t.Record()}
			if !already {
				rec := ev.Record()
				res.Event = &rec
			}
			if cfg.JSONOutput() {
				return clicore.PrintJSON(res)
			}
			if already {
				fmt.Printf("turn %s was already %s\n", t.ID, t.Status)
			} else {
				fmt.Printf("turn %s: %s\n", t.ID, t.Status)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "Terminal status: completed, failed, cancelled or interrupted")
	cmd.Flags().StringVar(&reason, "reason", "", "Human-readable reason")
	cmd.Flags().StringVar(&exitCode, "exit-code", "", "Process exit code to record")
	return cmd
}

func newChatHistoryRefusedCmd(cfg *Deps) *cobra.Command {
	var code, reason string
	cmd := &cobra.Command{
		Use:   "refused <conversation-id>",
		Short: "Record why a turn never began, so the conversation shows it when reopened",
		Long: "Writes a finished system turn into the conversation: failed, with --reason (cleaned of control characters and " +
			"cut to 500 characters) and --code, which must be one of agent_not_setup, auth, quota, rate-limited, missing-binary, " +
			"budget or timeout. The desktop app calls this when the coder host refuses a turn before it exists; " +
			"`chat history turns` then lists the reason. A conversation keeps the newest 20. " + clicore.OperatorOnlyHelp,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireUser(cfg, "record a refused turn"); err != nil {
				return err
			}
			if !ai.ValidRefusalCode(code) {
				return clicore.InvalidInput("--code must be empty or one of agent_not_setup, auth, quota, rate-limited, missing-binary, budget, timeout")
			}
			if ai.CleanFailureText(reason, 1) == "" {
				return clicore.InvalidInput("--reason is required")
			}
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			if err := store.RecordFailedTurnNotice(profileID, args[0], code, reason); err != nil {
				return chatStoreErr(err)
			}
			if cfg.JSONOutput() {
				return clicore.PrintJSON(map[string]any{"recorded": true})
			}
			fmt.Println("recorded")
			return nil
		},
	}
	cmd.Flags().StringVar(&code, "code", "", "Failure code, when it has a known one")
	cmd.Flags().StringVar(&reason, "reason", "", "Why the turn did not begin")
	return cmd
}

func newChatHistoryReconcileCmd(cfg *Deps) *cobra.Command {
	var exceptOwner string
	cmd := &cobra.Command{
		Use:   "reconcile",
		Short: "Mark every turn left active, in every profile, as interrupted (acts on every profile)",
		Long: "Acts on every profile, not one: marks every turn still active as interrupted, and removes the " +
			"`chat turn stop` mailbox folders of turn processes that are gone. The desktop app runs " +
			"this at startup with --except-owner set to its own instance id, so turns it has already " +
			"started are skipped. There is no liveness check: a second running app's turns are " +
			"interrupted too.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, _, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			skip, closeSkip := hostHeldTurns(cfg)
			turns, errs := store.ReconcileActiveTurnsSkipping(exceptOwner, skip)
			closeSkip()
			// Mailbox folders of turns whose process died (#255).
			sweepAgentControl(agentControlRoot(cfg), time.Now())
			// Files a deleted conversation's turns left, when the delete that listed them died before
			// removing them.
			if db, err := cfg.OpenDB(); err == nil {
				if reaped, rerr := aitask.ReapAllDeadRunning(cmd.Context(), db.DB, time.Now()); rerr == nil && len(reaped) > 0 {
					for _, rt := range reaped {
						_ = (&budget.Ledger{DB: db.DB}).Settle(cmd.Context(), rt.ID, rt.ConversationID)
					}
				}
				if err := runCleanups(cmd.Context(), db.DB, filepath.Join(hostDir(cfg), "turns"), cleanupPrefix, true, warnOnStderr); err != nil {
					warnOnStderr("could not clean up the files of deleted conversations: %v", err)
				}
				db.Close()
			}
			res := chatReconcileResult{Reconciled: []ai.TurnRecord{}, Errors: []string{}, Worktrees: reconcileWorktrees(cmd.Context(), store)}
			for _, t := range turns {
				res.Reconciled = append(res.Reconciled, t.Record())
			}
			for _, e := range errs {
				res.Errors = append(res.Errors, e.Error())
			}
			if cfg.JSONOutput() {
				if err := clicore.PrintJSON(res); err != nil {
					return err
				}
			} else {
				fmt.Printf("interrupted %d turn(s)\n", len(res.Reconciled))
				for _, w := range res.Worktrees {
					switch {
					case w.Error != "":
						fmt.Printf("kept worktree %s: %s\n", w.Path, w.Error)
					case w.BranchKept:
						fmt.Printf("removed worktree %s; kept unmerged branch %s\n", w.Path, w.Branch)
					}
				}
			}
			if len(errs) > 0 {
				return fmt.Errorf("reconcile: %d turn(s) failed: %s", len(errs), errs[0])
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&exceptOwner, "except-owner", "", "Skip turns owned by this app instance id")
	return cmd
}

// reconcileWorktrees cleans up, in every coder folder, the worktrees of
// isolated org writers whose turn is no longer active (#230).
func reconcileWorktrees(ctx context.Context, store *ai.AIStore) []dynorg.TreeCleanup {
	out := []dynorg.TreeCleanup{}
	active, err := activeTurnIDs(store)
	if err != nil {
		return out
	}
	folders, err := store.CoderFolders()
	if err != nil {
		return out
	}
	for _, cwd := range folders {
		out = append(out, dynorg.ReconcileWorktrees(ctx, cwd, func(id string) bool { return active[id] })...)
	}
	return out
}
