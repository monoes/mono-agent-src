package configcli

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/spf13/cobra"
)

type opGateStatus struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

type opGateReport struct {
	Gates    []opGateStatus `json:"gates"`
	Disabled []string       `json:"disabled"`
}

func (d Deps) newConfigOpGateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "opgate",
		Short: "Inspect and toggle per-name operator gates",
		Long:  "List, enable, or disable individual operator gates. All gates are ON (guarded) by default. Enabling or disabling a gate is unconditionally operator-only.",
	}
	cmd.AddCommand(
		d.newConfigOpGateListCmd(),
		d.newConfigOpGateToggleCmd(true),
		d.newConfigOpGateToggleCmd(false),
	)
	return cmd
}

func (d Deps) newConfigOpGateListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all named operator gates and their status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()

			disabled, err := opgate.LoadDisabledFromDB(db.DB)
			if err != nil {
				return err
			}
			return d.writeOpGateReport(cmd, disabled)
		},
	}
}

func (d Deps) newConfigOpGateToggleCmd(enable bool) *cobra.Command {
	verb := "disable"
	short := "Disable an operator gate (operator only)"
	if enable {
		verb = "enable"
		short = "Enable an operator gate (operator only)"
	}
	return &cobra.Command{
		Use:   verb + " <name>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.ToLower(strings.TrimSpace(args[0]))
			// Unconditional operator gate: agents can never toggle any opgate,
			// even if other gates have been disabled.
			if why := opgate.Refusal(); why != "" {
				return clicore.OperatorOnly("%s: only the operator can %s operator gate %q; run it in your own terminal", why, verb, name)
			}
			what := fmt.Sprintf("%s operator gate %q", verb, name)
			if err := clicore.RequireOperator(d.RequireOperator, what); err != nil {
				return err
			}
			if !opgate.Known(name) {
				return clicore.InvalidInput("unknown operator gate %q; run `monoagentcli config opgate list` to see available gates", name)
			}

			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()

			disabled, err := opgate.LoadDisabledFromDB(db.DB)
			if err != nil {
				return err
			}
			if enable {
				delete(disabled, name)
			} else {
				disabled[name] = true
			}
			if err := opgate.SaveDisabledToDB(db.DB, disabled); err != nil {
				return err
			}
			return d.writeOpGateReport(cmd, disabled)
		},
	}
}

func (d Deps) writeOpGateReport(cmd *cobra.Command, disabled map[string]bool) error {
	gates := opgate.Gates()
	rep := opGateReport{
		Gates:    make([]opGateStatus, 0, len(gates)),
		Disabled: make([]string, 0, len(disabled)),
	}
	for _, g := range gates {
		on := !disabled[g.Name]
		rep.Gates = append(rep.Gates, opGateStatus{
			Name:        g.Name,
			Description: g.Description,
			Enabled:     on,
		})
		if !on {
			rep.Disabled = append(rep.Disabled, g.Name)
		}
	}
	sort.Strings(rep.Disabled)

	out := cmd.OutOrStdout()
	if d.JSONOutput() {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	table := clicore.NewPlainTable(out, []string{"Gate", "Status", "Description"}, nil)
	for _, g := range rep.Gates {
		status := "ON"
		if !g.Enabled {
			status = "OFF"
		}
		table.Append([]string{g.Name, status, g.Description})
	}
	table.Render()
	return nil
}
