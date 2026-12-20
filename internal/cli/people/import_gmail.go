package people

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// gmailImportNode is the node `people import-gmail` runs: the command and a
// workflow step share one implementation.
const gmailImportNode = "people.import_gmail_contacts"

// gmailImportReport is what `people import-gmail` prints: the node's summary
// and one row per sender.
type gmailImportReport struct {
	Summary map[string]interface{}   `json:"summary"`
	Senders []map[string]interface{} `json:"senders"`
}

func (d Deps) newPeopleImportGmailCmd() *cobra.Command {
	var (
		connection, query, label string
		max                      int
		dryRun                   bool
	)
	cmd := &cobra.Command{
		Use:   "import-gmail",
		Short: "Turn the senders of a Gmail account's mail into People contacts",
		Long: "Reads the From and Date headers of the messages a Gmail search selects (never a body) " +
			"and makes each sender a contact of the active profile. A sender whose address a person " +
			"already holds is merged into that person (the address is added and the gmail_* fields " +
			"updated; consent and suppression are left as they are); any other sender becomes a new " +
			"generic contact with source \"inbox\" and consent \"unknown\". The account's own address " +
			"and automated senders (no-reply, mailer-daemon, postmaster, notifications) are skipped.\n\n" +
			"Each contact gets the custom fields gmail_last_message_at, gmail_thread_count and " +
			"gmail_message_count. --dry-run reports what would happen and changes nothing.",
		Example: `  monoagentcli people import-gmail --dry-run
  monoagentcli people import-gmail --connection gmail --query "newer_than:1y" --max 2000
  monoagentcli --json people import-gmail --label INBOX`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if max < 1 {
				return d.InvalidInput("--max must be at least 1")
			}
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()

			factory, ok := d.NodeRegistry(db.DB).Get(gmailImportNode)
			if !ok {
				return fmt.Errorf("%s node not registered", gmailImportNode)
			}
			ctx := cmd.Context()
			connStore := connections.NewStore(db.DB)
			chosen := connection
			if id := connStore.PinnedID(ctx, connection, d.ProfileID()); id != "" {
				chosen = id
			}
			// The token goes to Google: another service's connection is refused
			// before anything is resolved or sent.
			if conn, gerr := connStore.Get(ctx, chosen, d.ProfileID()); gerr == nil && conn != nil {
				if err := conn.CheckPlatform("gmail"); err != nil {
					return d.AuthConnection("%v", err)
				}
			}
			// The connection checked above is the one resolved.
			cred, err := d.ResolveCredential(ctx, connStore, chosen, d.ProfileID())
			if err != nil {
				return d.AuthConnection("resolving connection %q: %v", connection, err)
			}
			config := map[string]interface{}{}
			for k, v := range cred {
				config[k] = v
			}
			config["credential"] = cred
			config["credential_id"] = chosen
			config["query"] = query
			config["label"] = label
			config["max_messages"] = max
			config["dry_run"] = dryRun

			runCtx := vault.ContextWithProfileID(vault.ContextWithDB(ctx, db.DB), d.ProfileID())
			executor := factory()
			if _, handled, gerr := workflow.RunExecGuardFor(runCtx, executor, workflow.NodeInput{}, config); handled {
				if gerr != nil {
					return gerr
				}
				return fmt.Errorf("%s was held by the send guard and did not run", gmailImportNode)
			}
			outputs, err := executor.Execute(runCtx, workflow.NodeInput{}, config)
			if err != nil {
				return err
			}
			rep := gmailImportReport{Summary: map[string]interface{}{}, Senders: []map[string]interface{}{}}
			for _, o := range outputs {
				for _, it := range o.Items {
					if o.Handle == "summary" {
						rep.Summary = it.JSON
					} else {
						rep.Senders = append(rep.Senders, it.JSON)
					}
				}
			}
			if d.JSONOutput() {
				return printReviewJSON(rep)
			}
			d.printGmailImport(rep, dryRun)
			return nil
		},
	}
	cmd.Flags().StringVar(&connection, "connection", "gmail", "Gmail connection ID or platform name")
	cmd.Flags().StringVar(&query, "query", "", "Gmail search, e.g. \"newer_than:1y -category:promotions\"")
	cmd.Flags().StringVar(&label, "label", "", "Only messages with this label (name or id), e.g. INBOX")
	cmd.Flags().IntVar(&max, "max", 500, "Most messages to read (at most 5000)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Report what would be created or merged and change nothing")
	return cmd
}

func (d Deps) printGmailImport(rep gmailImportReport, dryRun bool) {
	if len(rep.Senders) == 0 {
		fmt.Println("No senders found in the selected messages.")
	} else {
		sort.SliceStable(rep.Senders, func(i, j int) bool {
			return getStr(rep.Senders[i], "action") < getStr(rep.Senders[j], "action")
		})
		table := d.NewTable(os.Stdout, []string{"Action", "Email", "Name", "Threads", "Last message", "Person", "Reason"}, nil)
		for _, s := range rep.Senders {
			table.Append([]string{getStr(s, "action"), getStr(s, "email"), truncateStr(getStr(s, "name"), 30),
				fmt.Sprint(s["thread_count"]), getStr(s, "last_message_at"), getStr(s, "person_id"), getStr(s, "reason")})
		}
		table.Render()
	}
	var parts []string
	for _, k := range []string{"created", "merged", "skipped"} {
		parts = append(parts, fmt.Sprintf("%v %s", rep.Summary[k], k))
	}
	line := fmt.Sprintf("%v messages read, %s", rep.Summary["messages_read"], strings.Join(parts, ", "))
	if dryRun {
		line += " (dry run: nothing was changed)"
	}
	fmt.Println(line)
}
