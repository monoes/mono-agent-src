package summarycli

import (
	"database/sql"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/automation"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/summary"
	"github.com/monoes/mono-agent/internal/workflow"
)

// summaryBridgeTimeout bounds the loopback bridge probe: summary is polled.
const summaryBridgeTimeout = 400 * time.Millisecond

func (d Deps) newSummaryCmd() *cobra.Command {
	var sections string
	var allProfiles bool
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "At-a-glance roll-up of everything that needs attention (read-only, local, fast)",
		Long: "Counts across workflows, runs, schedules, approvals, people, captures, applications, " +
			"automation packages, recordings, Jev usage, logins, the vault, the profile's task board and the background services. " +
			"Read-only and local: it never calls Jev, monomind or the network, so it is safe to poll. " +
			"A section that fails reports \"error\" inside itself; the command still succeeds. " +
			"The vault section is counts only. For orgs, use `org summary`.",
		Example: `  monoagentcli --json summary
  monoagentcli --json summary --section hil,executions
  monoagentcli --json summary --all-profiles`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			want, err := d.parseSummarySections(sections)
			if err != nil {
				return err
			}
			if allProfiles && want["tasks"] {
				return d.InvalidInput("a task board is one profile's, so --all-profiles has no tasks section: use --profile with --section tasks")
			}
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()
			var s summary.Summary
			if allProfiles {
				if s, err = d.buildGlobalSummary(cmd.Context(), db, want); err != nil {
					return err
				}
			} else {
				s = summary.Build(cmd.Context(), d.summaryOptions(db, d.ProfileID(), want))
			}
			// A run's error can hold a reply's token: a marked process
			// doesn't get it (workflow.ReplyRedactor).
			if opgate.RefusalFor("summary") != "" && s.Executions != nil {
				ids := make([]string, len(s.Executions.Recent))
				for i, r := range s.Executions.Recent {
					ids[i] = r.ID
				}
				rr := workflow.NewReplyRedactor(cmd.Context(), db.DB, ids...)
				for i := range s.Executions.Recent {
					s.Executions.Recent[i].Error = rr.String(s.Executions.Recent[i].Error)
				}
			}
			if d.JSONOutput() {
				return d.WriteJSON(cmd.OutOrStdout(), s)
			}
			printSummaryText(cmd.OutOrStdout(), s)
			return nil
		},
	}
	cmd.Flags().StringVar(&sections, "section", "", "Comma-separated sections to include (default: all): "+strings.Join(summary.SectionNames, ","))
	cmd.Flags().BoolVar(&allProfiles, "all-profiles", false, "Roll up every profile (the dashboard's All profiles view); list rows carry profile_id and profile_name")
	return cmd
}

// readOnlyHybridStore is openWorkflowStore without its file→SQLite backfill:
// summary is polled and must not write workflow rows. SetReadOnly keeps the store's own reads from
// writing them too (it neither takes in the files older versions left nor imports an outside edit,
// and it neither recovers an unfinished change nor stamps an owner into a file: a poll writes nothing).
func readOnlyHybridStore(db *storage.Database) *workflow.HybridWorkflowStore {
	sqlStore := workflow.NewSQLiteWorkflowStore(db.DB)
	dir := expandPath("~/.monoagent/workflows")
	fileStore, err := workflow.OpenWorkflowFileStore(dir) // never creates the folder
	if err != nil {
		return workflow.NewHybridWorkflowStore(nil, sqlStore)
	}
	store := workflow.NewHybridWorkflowStore(fileStore, sqlStore)
	store.SetReadOnly()
	return store
}

func (d Deps) parseSummarySections(csv string) (map[string]bool, error) {
	if strings.TrimSpace(csv) == "" {
		return nil, nil
	}
	known := map[string]bool{}
	for _, n := range summary.SectionNames {
		known[n] = true
	}
	want := map[string]bool{}
	for _, n := range strings.Split(csv, ",") {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if !known[n] {
			return nil, d.InvalidInput("unknown section %q (known: %s)", n, strings.Join(summary.SectionNames, ", "))
		}
		want[n] = true
	}
	if len(want) == 0 {
		return nil, nil
	}
	return want, nil
}

type summaryAutomations struct {
	reg *automation.Registry
	db  *sql.DB
}

func (a summaryAutomations) List() ([]automation.InstalledInfo, error) { return a.reg.List(false) }
func (a summaryAutomations) SelectorHealth() ([]automation.SelectorHealth, error) {
	return automation.LoadSelectorHealth(a.db, "")
}
func (a summaryAutomations) DeclaredKeys(id string) (map[string]bool, bool) {
	return automation.RegistrySelectorKeys(a.reg)(id)
}

// bridgeSkipped is why summary asks no bridge, "" when it may.
func bridgeSkipped() string {
	if err := extension.PortRefusal(); err != nil {
		return err.Error()
	}
	return ""
}

// summaryBridge probes the addresses `extension status` uses, in parallel,
// and reports the first (in probe order) that answers as a bridge.
func (d Deps) summaryBridge() (*summary.BridgeStatus, error) {
	addrs := d.ProbeAddrs()
	found := make([]*summary.BridgeStatus, len(addrs))
	var wg sync.WaitGroup
	for i, addr := range addrs {
		wg.Add(1)
		go func(i int, addr string) {
			defer wg.Done()
			if st, err := extension.FetchStatusTimeout(addr, summaryBridgeTimeout); err == nil {
				found[i] = &summary.BridgeStatus{Status: st.Status, Connected: st.Connected,
					Addr: addr, InFlight: st.InFlight, Version: st.Version}
			}
		}(i, addr)
	}
	wg.Wait()
	for _, b := range found {
		if b != nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("no bridge")
}

func errSuffix(e string) string {
	if e == "" {
		return ""
	}
	return " (error: " + e + ")"
}

func printSummaryText(out io.Writer, s summary.Summary) {
	if w := s.Workflows; w != nil {
		fmt.Fprintf(out, "workflows     %d (%d active)%s\n", w.Total, w.Active, errSuffix(w.Error))
	}
	if e := s.Executions; e != nil {
		waiting := ""
		if e.Waiting > 0 {
			waiting = fmt.Sprintf(", %d waiting", e.Waiting)
		}
		fmt.Fprintf(out, "runs          %d running, %d queued%s · last 24h: %d ok, %d failed%s\n",
			e.Running, e.Queued, waiting, e.Last24h.Success, e.Last24h.Failed, errSuffix(e.Error))
	}
	if sc := s.Schedules; sc != nil && len(sc.Upcoming) > 0 {
		state := ""
		if !sc.DaemonRunning {
			state = " (daemon not running — schedules will not fire)"
		}
		fmt.Fprintf(out, "next run      %s %s%s%s\n", sc.Upcoming[0].NextRun, sc.Upcoming[0].WorkflowName, state, errSuffix(sc.Error))
	}
	if h := s.HIL; h != nil {
		coder := 0
		for _, n := range h.CoderItems {
			coder += n
		}
		fmt.Fprintf(out, "needs you     %d (approvals %d, leads %d, drafts %d, links %d, coder requests %d)%s\n",
			h.Total, h.WorkflowPending, h.PeopleReview, h.Drafts, h.LinkSuggestions, coder, errSuffix(h.Error))
	}
	if p := s.People; p != nil {
		fmt.Fprintf(out, "people        %d (+%d this week, %d lists)%s\n", p.Total, p.Added7d, p.Lists, errSuffix(p.Error))
	}
	if a := s.Activity; a != nil {
		fmt.Fprintf(out, "activity      %d captures, %d messages in, %d out (7 days)%s\n", a.Captures7d, a.MessagesIn7d, a.MessagesOut7d, errSuffix(a.Error))
	}
	if ap := s.Applications; ap != nil {
		fmt.Fprintf(out, "applications  %d pending, %d applied%s\n", ap.ByStatus["pending"], ap.ByStatus["applied"], errSuffix(ap.Error))
	}
	if a := s.Automations; a != nil {
		fmt.Fprintf(out, "automations   %d installed · selectors broken %d, decaying %d%s\n", a.Installed, a.Selectors.Broken, a.Selectors.Decaying, errSuffix(a.Error))
	}
	if r := s.Recordings; r != nil {
		fmt.Fprintf(out, "recordings    %d (%d unsaved)%s\n", r.Total, r.Unsaved, errSuffix(r.Error))
	}
	if j := s.Jev; j != nil {
		fmt.Fprintf(out, "jev           %d calls, $%.2f (24h)%s\n", j.Calls24h, j.EstimatedUSD24h, errSuffix(j.Error))
	}
	if ac := s.Accounts; ac != nil {
		fmt.Fprintf(out, "logins        %d active (%d expiring), %d expired%s\n", ac.Active, ac.ExpiringSoon, ac.Expired, errSuffix(ac.Error))
	}
	if v := s.Vault; v != nil {
		fmt.Fprintf(out, "vault         %d secrets, %d images%s\n", v.Secrets, v.Images, errSuffix(v.Error))
	}
	if tk := s.Tasks; tk != nil && tk.Inbox+tk.Ready+tk.InProgress+tk.Review > 0 { // a line only when there is open work
		line := fmt.Sprintf("tasks         %d inbox, %d ready, %d in progress (%d stale), %d to review", tk.Inbox, tk.Ready, tk.InProgress, tk.Stale, tk.Review)
		if tk.Next != nil {
			line += fmt.Sprintf(" · next #%d %s", tk.Next.ID, taskCut(tk.Next.Title, 60))
		}
		fmt.Fprintln(out, line+errSuffix(tk.Error))
	}
	if sv := s.Services; sv != nil {
		fmt.Fprintf(out, "services      daemon %s · bridge %s · org serve %s%s\n",
			onOff(sv.Daemon.Running), bridgeState(sv.Bridge, sv.BridgeSkipped), onOff(sv.OrgServe.Running), errSuffix(sv.Error))
		if sv.BridgeSkipped != "" {
			fmt.Fprintf(out, "              bridge not checked: %s\n", sv.BridgeSkipped)
		}
	}
}

func onOff(b bool) string {
	if b {
		return "running"
	}
	return "stopped"
}

func bridgeState(b *summary.BridgeStatus, skipped string) string {
	if skipped != "" {
		return "not checked"
	}
	if b == nil {
		return "stopped"
	}
	return b.Status
}
