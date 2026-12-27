package people

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/donotcontact"
	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/storage"
)

// The do-not-contact flags of a person (#1929): suppressed, and consent with
// the time it was given or withdrawn. A suppressed person, or one whose
// consent is withdrawn, is never contacted (internal/donotcontact). Anyone
// may make a person harder to contact; only the user lifts it: an agent may
// suppress and withdraw, never unsuppress or set consent to granted or
// unknown.

func (d Deps) newPeopleSuppressCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "suppress <id>...",
		Short: "Mark people do-not-contact: no send reaches them",
		Long: "Marks people do-not-contact. Every send (workflow nodes, approved sends, people messages, " +
			"review --send) refuses them from then on, whatever their consent says. `people unsuppress` lifts it.",
		Example: `  monoagentcli people suppress 3f2a… 9c1d…`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.setSuppressed(cmd.Context(), args, true)
		},
	}
}

func (d Deps) newPeopleUnsuppressCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unsuppress <id>...",
		Short: "Lift people's do-not-contact mark",
		Long: "Lifts the do-not-contact mark of people. A person whose consent is withdrawn stays " +
			"uncontactable until their consent changes. " + clicore.OperatorOnlyHelp,
		Example: `  monoagentcli people unsuppress 3f2a…`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if why := opgate.RefusalFor("people"); why != "" {
				return clicore.OperatorOnly("only the user lifts a do-not-contact mark, which lets sends reach the person again: "+
					"the user runs this in their own terminal; this is not the user's terminal: %s", why)
			}
			return d.setSuppressed(cmd.Context(), args, false)
		},
	}
}

func (d Deps) setSuppressed(ctx context.Context, ids []string, on bool) error {
	db, err := d.OpenDB()
	if err != nil {
		return fmt.Errorf("initializing database: %w", err)
	}
	defer db.Close()
	if err := d.peopleExist(ctx, db, ids); err != nil {
		return err
	}
	v := 0
	if on {
		v = 1
	}
	for _, id := range ids {
		if _, err := db.DB.ExecContext(ctx, `UPDATE people SET suppressed = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND profile_id = ?`,
			v, id, d.ProfileID()); err != nil {
			return fmt.Errorf("updating person %s: %w", id, err)
		}
	}
	if d.JSONOutput() {
		return printReviewJSON(map[string]interface{}{"ids": ids, "suppressed": on})
	}
	verb := "Marked %d people do-not-contact.\n"
	if !on {
		verb = "Lifted the do-not-contact mark of %d people.\n"
	}
	fmt.Fprintf(os.Stdout, verb, len(ids))
	return nil
}

// peopleExist fails, changing nothing, unless every id is a person of the
// profile.
func (d Deps) peopleExist(ctx context.Context, db *storage.Database, ids []string) error {
	for _, id := range ids {
		var n int
		if err := db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM people WHERE id = ? AND profile_id = ?`, id, d.ProfileID()).Scan(&n); err != nil {
			return fmt.Errorf("reading person %s: %w", id, err)
		}
		if n == 0 {
			return d.NotFound("person %q not found in profile %s; nothing changed", id, d.ProfileID())
		}
	}
	return nil
}

func (d Deps) newPeopleConsentCmd() *cobra.Command {
	var set, at string
	cmd := &cobra.Command{
		Use:   "consent <id>... --set unknown|granted|withdrawn",
		Short: "Record people's consent to be contacted",
		Long: "Records consent and when it was given or withdrawn (--at, RFC 3339; now if omitted). " +
			"A person whose consent is withdrawn is never contacted; unknown consent does not block. " +
			"Withdrawing is open to anyone; setting granted or unknown is the user's own. " + clicore.OperatorOnlyHelp,
		Example: `  monoagentcli people consent 3f2a… --set withdrawn
  monoagentcli people consent 3f2a… --set granted --at 2026-12-01T10:00:00Z`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(set) == "" {
				return d.InvalidInput("--set is required: unknown, granted or withdrawn")
			}
			consent, err := peoplecontact.ParseConsent(set)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			if consent != peoplecontact.ConsentWithdrawn {
				if why := opgate.RefusalFor("people"); why != "" {
					return clicore.OperatorOnly("only the user sets consent to %s, which can let sends reach the person again; an agent may only withdraw it: "+
						"the user runs this in their own terminal; this is not the user's terminal: %s", consent, why)
				}
			}
			when := time.Now().UTC()
			if at != "" {
				if when, err = time.Parse(time.RFC3339, at); err != nil {
					return d.InvalidInput("--at %q: want an RFC 3339 time such as 2026-12-01T10:00:00Z", at)
				}
				when = when.UTC()
			}
			ctx := cmd.Context()
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()
			if err := d.peopleExist(ctx, db, args); err != nil {
				return err
			}
			for _, id := range args {
				if _, err := db.DB.ExecContext(ctx, `UPDATE people SET consent = ?, consent_at = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND profile_id = ?`,
					consent, when, id, d.ProfileID()); err != nil {
					return fmt.Errorf("updating person %s: %w", id, err)
				}
			}
			if d.JSONOutput() {
				return printReviewJSON(map[string]interface{}{"ids": args, "consent": consent, "consent_at": when.Format(time.RFC3339)})
			}
			fmt.Fprintf(os.Stdout, "Set consent of %d people to %s (%s).\n", len(args), consent, when.Format(time.RFC3339))
			return nil
		},
	}
	cmd.Flags().StringVar(&set, "set", "", "Consent: unknown, granted or withdrawn (required)")
	cmd.Flags().StringVar(&at, "at", "", "When consent was given or withdrawn, RFC 3339 (default: now)")
	return cmd
}

// refuseSuppressedPerson is the refusal of a send to the person with id
// personID when they must not be contacted, or nil.
func refuseSuppressedPerson(ctx context.Context, db *storage.Database, personID string) error {
	b, err := donotcontact.Person(ctx, db.DB, personID)
	if err != nil {
		return fmt.Errorf("checking whether %s may be contacted: %w", personID, err)
	}
	if b != nil {
		return donotcontact.Refusal([]*donotcontact.Block{b})
	}
	return nil
}
