package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/browserctl"
)

// browser submit --hil <id>: perform a form submit a person approved.

func newBrowserSubmitCmd(cfg *globalConfig) *cobra.Command {
	var hilID string
	cmd := &cobra.Command{
		Use:   "submit --hil <id>",
		Short: "Perform a form submit that waited for approval, once it is approved",
		Long: "A form submit an agent tried on an allowed page that is not local waits for approval\n" +
			"as a Human-in-Loop item. Once a person approved it (`hil approve <id>` or the Human in\n" +
			"Loop page), this lets exactly that one submit through on the same tab, made as the page\n" +
			"made it: the recorded control clicked, or form.submit() or requestSubmit(). One approval\n" +
			"allows one submit and reaches the page at most once: it is kept only when refused before\n" +
			"anything touched the page (scroll, pointer, focus), else an unclear outcome fails with\n" +
			"submit_may_have_been_sent. The tab must still be on the approved page (origin and path),\n" +
			"which an agent may then drive for this submit even if it is not on the allowlist, and the\n" +
			"form must hold what was approved: a change seen before the click or submit is refused\n" +
			"(submit_changed) and the approval kept.\n" +
			"--tab and --browser are ignored. An approval made any other way (the MCP server's or\n" +
			"the HTTP API's hil tools) is refused.",
		Example: "  monoagentcli --profile <id> --json browser submit --hil 1a2b3c4d",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if hilID == "" {
				return errInvalidInput("--hil <id> is required: the id the held submit printed")
			}
			ctx := cmd.Context()
			db, err := initDB(cfg)
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()
			it, err := browserctl.ClaimSubmitItem(ctx, db.DB, cfg.ProfileID, hilID)
			if err != nil {
				return browserErr(cmd, cfg, err)
			}
			// Until something reached the page the approval is handed back.
			giveBack := func(err error) error {
				_ = browserctl.ReleaseSubmitItem(ctx, db.DB, cfg.ProfileID, it.ID)
				return browserErr(cmd, cfg, err)
			}
			sender, err := browserBridge()
			if err != nil {
				return giveBack(err)
			}
			perms, err := browserctl.LoadPermissions(db.DB)
			if err != nil {
				return giveBack(err)
			}
			// The user's approval covers the page it was given for, even
			// one an agent may not otherwise drive (a block rule or a level
			// of off still wins).
			var allow []string
			if o, err := browserctl.NormalizeAllowEntry(it.Origin); err == nil {
				allow = append(allow, o)
			}
			s, err := browserctl.Open(browserctl.Options{
				Browser: it.Instance, Profile: cfg.ProfileID, Tab: it.TabID, Permissions: &perms, Allowlist: allow, Sender: sender,
			})
			if err != nil {
				return giveBack(err)
			}
			if now := browserctl.Origin(s.URL()); now != it.Origin {
				return giveBack(errInvalidInput("tab %d is now on %s, but the approval was for a submit on %s", it.TabID, now, it.Origin))
			}
			err = s.Resubmit(it)
			if errors.Is(err, browserctl.ErrNotSent) {
				return giveBack(err)
			}
			// A submit that reached the page but changed nothing used the
			// approval up; it is reported, not failed.
			var idle *browserctl.NoReactionError
			noReaction := errors.As(err, &idle)
			if noReaction {
				err = nil
			}
			browserctl.Settle()
			_ = browserctl.FinishSubmitItem(ctx, db.DB, cfg.ProfileID, it.ID, err)
			var maybe *browserctl.MaybeSentError
			if errors.As(err, &maybe) {
				return maybeSent(it.ID, maybe, s.ReportBlocked(ctx, db.DB))
			}
			if err != nil {
				return browserErr(cmd, cfg, err)
			}
			url, _ := s.Refresh()
			if noReaction {
				return browserOut(cmd, cfg, map[string]any{"hil_id": it.ID, "status": "clicked_no_reaction", "tabId": s.TabID(), "url": url, "note": idle.Error()}, func() {
					fmt.Fprintf(cmd.OutOrStdout(), "Repeated the submit on %s (approval %s used), but the page did not react: %s\n", it.Origin, it.ID, "nothing on the page changed, so the submit may not have gone through")
				})
			}
			return browserOut(cmd, cfg, map[string]any{"hil_id": it.ID, "status": "submitted", "tabId": s.TabID(), "url": url}, func() {
				fmt.Fprintf(cmd.OutOrStdout(), "Submitted on %s (approval %s used)\n", it.Origin, it.ID)
			})
		},
	}
	cmd.Flags().StringVar(&hilID, "hil", "", "The approved Human-in-Loop item's id")
	return cmd
}

// maybeSent is the failure of an approved submit that may have gone through:
// exit 3, code submit_may_have_been_sent, with the cards of the attempts the
// page made since (held, what ReportBlocked answered).
func maybeSent(hilID string, maybe error, held error) error {
	msg := maybe.Error()
	extra := map[string]any{"hil_id": hilID}
	var next *browserctl.AwaitingApproval
	if errors.As(held, &next) {
		extra["new_hil_ids"] = append([]string{next.HILID}, next.Also...)
		if len(next.Dropped) > 0 {
			extra["dropped"], extra["untrusted"] = next.Dropped, true
		}
		msg += ". A new attempt: " + next.Error()
	}
	return browserCLIError{error: errInvalidInput("%s", msg), code: "submit_may_have_been_sent", extra: extra}
}
