package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/browserctl"
)

// browser press|type|select --hil <id>: do an Enter, a text with line breaks or
// a dropdown choice a person approved (browserctl's holdact.go).

// hilUsage is the --hil flag's help on those commands.
const hilUsage = "Do what the user approved: the held item's id"

// heldArgs refuses arguments beside --hil: the approved item holds them.
func heldArgs(hilID *string, normal cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if *hilID != "" {
			if len(args) > 0 || cmd.Flags().Changed("ref") || cmd.Flags().Changed("selector") || cmd.Flags().Changed("append") {
				return errInvalidInput("--hil takes no selector, text, key or other flag: they are in the approved item")
			}
			return nil
		}
		return normal(cmd, args)
	}
}

// runApprovedAction does a held action of kind via, once.
func runApprovedAction(cmd *cobra.Command, cfg *globalConfig, hilID, via string) error {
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
	giveBack := func(err error) error {
		_ = browserctl.ReleaseSubmitItem(ctx, db.DB, cfg.ProfileID, it.ID)
		return browserErr(cmd, cfg, err)
	}
	tgt, err := extensionApproved(cfg, db.DB, it)
	if err != nil {
		return giveBack(err)
	}
	sender, err := browserBridge()
	if err != nil {
		return giveBack(err)
	}
	perms, err := browserctl.LoadPermissions(db.DB)
	if err != nil {
		return giveBack(err)
	}
	// As for a submit: the approval covers the page it was given for.
	var allow []string
	if o, err := browserctl.NormalizeAllowEntry(it.Origin); err == nil {
		allow = append(allow, o)
	}
	s, err := browserctl.Open(browserctl.Options{
		Browser: it.Instance, Profile: cfg.ProfileID, Tab: it.TabID, Permissions: &perms, Allowlist: allow, Sender: sender, PinOrigin: pinOriginOf(tgt),
	})
	if err != nil {
		return giveBack(err)
	}
	if now := browserctl.Origin(s.URL()); now != it.Origin {
		return giveBack(errInvalidInput("tab %d is now on %s, but the approval was for %s", it.TabID, now, it.Origin))
	}
	err = s.PerformHeld(it, via)
	if errors.Is(err, browserctl.ErrNotSent) {
		return giveBack(err)
	}
	_ = browserctl.FinishSubmitItem(ctx, db.DB, cfg.ProfileID, it.ID, err)
	if err != nil {
		return browserErr(cmd, cfg, err)
	}
	// A further submit the action set off waits for its own approval.
	r := &browserRun{cfg: cfg, cmd: cmd, s: s, db: db}
	if err := s.AfterAct(ctx, db.DB); err != nil {
		return r.err(err)
	}
	url, _ := s.Refresh()
	return r.out(map[string]any{"hil_id": it.ID, "status": "done", "tabId": s.TabID(), "url": url}, func() {
		fmt.Fprintf(cmd.OutOrStdout(), "Done on %s (approval %s used)\n", it.Origin, it.ID)
	})
}
