package people

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/peopledupes"
	"github.com/spf13/cobra"
)

type dedupeReport struct {
	Applied bool                      `json:"applied"`
	Backup  string                    `json:"backup,omitempty"`
	Groups  []peopledupes.Group       `json:"groups"`
	Results []peopledupes.GroupResult `json:"results,omitempty"`
}

func (d Deps) newPeopleDedupeCmd() *cobra.Command {
	var (
		apply   bool
		backup  string
		only    []int
		exclude []int
	)
	cmd := &cobra.Command{
		Use:   "dedupe",
		Short: "Find (and with --apply merge) people stored twice",
		Long: "Lists groups of people who are one person written twice: the same username under a " +
			"platform spelled in two cases (instagram / INSTAGRAM), or the same email address in two " +
			"cases, or rows that share an email address, phone number or external id (compared " +
			"normalized; a chain of shared values is one group). For each group it shows the row that " +
			"would win (a social profile before a generic contact, then the one with the most data), " +
			"and which messages, tags and other rows would move to it. Nothing is changed unless " +
			"--apply is given. People of different profiles are never merged.\n\n" +
			"--apply merges every group in its own transaction. The winner keeps its own data and " +
			"fills its empty fields from the others; an approved person is never demoted (the " +
			"approved introduction is kept), emails, phones and custom fields are merged, and a " +
			"do-not-contact mark or a withdrawn consent of any row stays on the winner. A group holding " +
			"both an approved and a rejected row, or two different profiles that only share an email, " +
			"phone or external id, is skipped for you to decide. Before it changes anything it writes the rows it " +
			"will remove and re-point to --backup (default: a new file in ~/.monoagent/backups) " +
			"and prints the path. " + clicore.OperatorOnlyHelp + " Only --apply is the user's.",
		Example: `  monoagentcli --json people dedupe
  monoagentcli people dedupe --apply
  monoagentcli people dedupe --apply --backup ~/dedupe-undo.json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if apply {
				if why := opgate.RefusalFor("people"); why != "" {
					return clicore.OperatorOnly("only the user merges people (it removes rows): the user runs this in their own terminal after reading the dry run; this is not the user's terminal: %s", why)
				}
			}
			if backup != "" && !apply {
				return d.InvalidInput("--backup needs --apply")
			}
			if len(only) > 0 && len(exclude) > 0 {
				return d.InvalidInput("use either --group or --exclude, not both")
			}
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()

			groups, err := peopledupes.Find(cmd.Context(), db.DB, d.ProfileID())
			if err != nil {
				return err
			}
			groups, err = filterDedupeGroups(groups, only, exclude)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			rep := dedupeReport{Applied: apply, Groups: groups}
			if groups == nil {
				rep.Groups = []peopledupes.Group{}
			}
			if apply && len(groups) > 0 {
				if backup == "" {
					if backup, err = defaultDedupeBackup(); err != nil {
						return err
					}
				}
				if rep.Results, err = peopledupes.Apply(cmd.Context(), db.DB, d.ProfileID(), groups, backup); err != nil {
					return err
				}
				if _, statErr := os.Stat(backup); statErr == nil {
					rep.Backup = backup
				}
			}
			if d.JSONOutput() {
				if err := printReviewJSON(rep); err != nil {
					return err
				}
			} else {
				d.printDedupe(rep)
			}
			for _, r := range rep.Results {
				if r.Err != "" {
					err := fmt.Errorf("a group could not be merged and was rolled back; see the report (undo file: %s)", rep.Backup)
					if d.JSONOutput() {
						return clicore.Reported{Err: err}
					}
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "Merge the groups (default is a dry run that changes nothing)")
	cmd.Flags().StringVar(&backup, "backup", "", "Where --apply writes the undo file (default: ~/.monoagent/backups/people-dedupe-<time>.json)")
	cmd.Flags().IntSliceVar(&only, "group", nil, "Only include these 1-based group numbers from the dry run (e.g. --group 1,3)")
	cmd.Flags().IntSliceVar(&exclude, "exclude", nil, "Skip these 1-based group numbers from the dry run (e.g. --exclude 2)")
	return cmd
}

func filterDedupeGroups(groups []peopledupes.Group, only, exclude []int) ([]peopledupes.Group, error) {
	if len(only) == 0 && len(exclude) == 0 {
		return groups, nil
	}
	check := func(nums []int, flag string) (map[int]bool, error) {
		m := make(map[int]bool, len(nums))
		for _, n := range nums {
			if n < 1 || n > len(groups) {
				return nil, fmt.Errorf("%s %s is out of range (1..%d)", flag, strconv.Itoa(n), len(groups))
			}
			m[n] = true
		}
		return m, nil
	}
	if len(only) > 0 {
		keep, err := check(only, "--group")
		if err != nil {
			return nil, err
		}
		var out []peopledupes.Group
		for i, g := range groups {
			if keep[i+1] {
				out = append(out, g)
			}
		}
		return out, nil
	}
	drop, err := check(exclude, "--exclude")
	if err != nil {
		return nil, err
	}
	var out []peopledupes.Group
	for i, g := range groups {
		if !drop[i+1] {
			out = append(out, g)
		}
	}
	return out, nil
}

func defaultDedupeBackup() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding the home directory for the undo file (use --backup): %w", err)
	}
	dir := filepath.Join(home, ".monoagent", "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating %s (use --backup): %w", dir, err)
	}
	return filepath.Join(dir, "people-dedupe-"+time.Now().UTC().Format("20060102T150405Z")+".json"), nil
}

func (d Deps) printDedupe(rep dedupeReport) {
	if len(rep.Groups) == 0 {
		fmt.Println("No duplicate people found.")
		return
	}
	for i, g := range rep.Groups {
		fmt.Printf("Group %d: %s (%s)\n", i+1, g.Key, g.Reason)
		table := d.NewTable(os.Stdout, []string{"", "ID", "Platform", "Username", "Name", "Category", "Fields", "Messages", "Tags"}, nil)
		for _, m := range g.Members {
			role := "merge into winner"
			if m.ID == g.Winner {
				role = "WINNER"
			}
			table.Append([]string{role, m.ID, m.Platform, truncateStr(m.Username, 30), truncateStr(m.FullName, 24), m.Category,
				fmt.Sprint(m.Score), fmt.Sprint(m.Messages), fmt.Sprint(m.Tags)})
		}
		table.Render()
		if len(g.Repoint) > 0 {
			var parts []string
			for k, n := range g.Repoint {
				parts = append(parts, fmt.Sprintf("%s x%d", k, n))
			}
			sort.Strings(parts)
			fmt.Printf("  would re-point: %s\n", strings.Join(parts, ", "))
		}
		if len(g.Dropped) > 0 {
			var parts []string
			for k, n := range g.Dropped {
				parts = append(parts, fmt.Sprintf("%s x%d", k, n))
			}
			sort.Strings(parts)
			fmt.Printf("  would be dropped as duplicates of the winner's own rows: %s\n", strings.Join(parts, ", "))
		}
		if g.Conflict != "" {
			fmt.Printf("  NOT merged: %s\n", g.Conflict)
		}
		if i < len(rep.Results) {
			r := rep.Results[i]
			switch {
			case r.Err != "":
				fmt.Printf("  FAILED, rolled back: %s\n", r.Err)
			case r.Skipped != "":
				fmt.Printf("  skipped: %s\n", r.Skipped)
			default:
				fmt.Printf("  merged %d row(s)\n", r.Merged)
			}
		}
	}
	if rep.Applied {
		if rep.Backup != "" {
			fmt.Printf("\nUndo file: %s\n", rep.Backup)
		}
		return
	}
	fmt.Printf("\n%d group(s). This was a dry run; nothing changed. Merge them with: monoagentcli people dedupe --apply\n", len(rep.Groups))
}
