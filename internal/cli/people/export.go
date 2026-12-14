package people

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// exportColumns are the fixed CSV columns of `people export`, in order; one
// custom.<key> column per custom field follows them.
var exportColumns = []string{
	"id", "full_name", "kind", "company", "job_title", "emails", "phones", "website",
	"address", "city", "country", "location", "external_id", "source", "consent",
	"consent_at", "suppressed", "platform", "platform_username",
}

// exportedPerson is one person as `people export` writes it.
type exportedPerson struct {
	ID               string            `json:"id"`
	FullName         string            `json:"full_name,omitempty"`
	Kind             string            `json:"kind"`
	Company          string            `json:"company,omitempty"`
	JobTitle         string            `json:"job_title,omitempty"`
	Emails           []string          `json:"emails"`
	Phones           []string          `json:"phones"`
	Website          string            `json:"website,omitempty"`
	Address          string            `json:"address,omitempty"`
	City             string            `json:"city,omitempty"`
	Country          string            `json:"country,omitempty"`
	Location         string            `json:"location,omitempty"`
	ExternalID       string            `json:"external_id,omitempty"`
	Source           string            `json:"source,omitempty"`
	Consent          string            `json:"consent"`
	ConsentAt        string            `json:"consent_at,omitempty"`
	Suppressed       bool              `json:"suppressed,omitempty"`
	Platform         string            `json:"platform"`
	PlatformUsername string            `json:"platform_username"`
	CustomFields     map[string]string `json:"custom_fields,omitempty"`
}

// csvRecord is p as a CSV record under exportColumns followed by keys.
func (p exportedPerson) csvRecord(keys []string) []string {
	rec := []string{
		p.ID, p.FullName, p.Kind, p.Company, p.JobTitle, strings.Join(p.Emails, ";"),
		strings.Join(p.Phones, ";"), p.Website, p.Address, p.City, p.Country, p.Location,
		p.ExternalID, p.Source, p.Consent, p.ConsentAt, suppressedCell(p.Suppressed), p.Platform,
		p.PlatformUsername,
	}
	for _, k := range keys {
		rec = append(rec, p.CustomFields[k])
	}
	return rec
}

// suppressedCell is "true" for a suppressed person and empty otherwise: an
// empty cell keeps the stored value on import, so re-importing an older
// export never lifts a suppression made since.
func suppressedCell(s bool) string {
	if s {
		return "true"
	}
	return ""
}

// writeExportCSV writes people as CSV: a header, then one record each.
func writeExportCSV(w io.Writer, people []exportedPerson) error {
	keySet := map[string]bool{}
	for _, p := range people {
		for k := range p.CustomFields {
			keySet[k] = true
		}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	header := append([]string(nil), exportColumns...)
	for _, k := range keys {
		header = append(header, customPrefix+k)
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, p := range people {
		if err := cw.Write(p.csvRecord(keys)); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// exportFormat is --format when given, else the --file extension (.json is
// JSON), else CSV.
func exportFormat(flag, path string) (string, error) {
	switch f := strings.ToLower(strings.TrimSpace(flag)); f {
	case "json", "csv":
		return f, nil
	case "":
		if strings.EqualFold(filepath.Ext(path), ".json") {
			return "json", nil
		}
		return "csv", nil
	default:
		return "", fmt.Errorf("--format %q: use csv or json", flag)
	}
}

func (d Deps) newPeopleExportCmd() *cobra.Command {
	var (
		filter            peopleFilter
		format, file      string
		includeSuppressed bool
	)
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export people and their contact fields to CSV or JSON",
		Long: `Writes the profile's people with their contact fields, for hand-off to a
mail tool or another system. CSV columns: ` + strings.Join(exportColumns, ", ") + `,
then one custom.<key> column per custom field. Several emails or phones are
joined with ";". The file imports back with 'people import'.

Suppressed contacts and contacts whose consent is withdrawn are left out
unless --include-suppressed is given.`,
		Example: `  monoagentcli people export --file contacts.csv
  monoagentcli people export --format json --platform generic
  monoagentcli people export --include-suppressed --file all.csv`,
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := exportFormat(format, file)
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.Close()

			where, params, err := filter.where(d.ProfileID())
			if err != nil {
				return d.InvalidInput("%v", err)
			}
			people, err := queryExport(cmd.Context(), db.DB, where, params, includeSuppressed)
			if err != nil {
				return err
			}
			var w io.Writer = os.Stdout
			if file != "" {
				out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
				if err != nil {
					return fmt.Errorf("creating %s: %w", file, err)
				}
				defer out.Close()
				w = out
			}
			if f == "json" {
				err = writeJSONTo(w, people)
			} else {
				err = writeExportCSV(w, people)
			}
			if err != nil {
				return fmt.Errorf("writing export: %w", err)
			}
			if file != "" {
				fmt.Fprintf(os.Stderr, "Exported %d person(s) to %s\n", len(people), file)
			}
			return nil
		},
	}
	filter.addFlags(cmd)
	cmd.Flags().StringVar(&format, "format", "", "csv or json (default: json for a .json --file, else csv)")
	cmd.Flags().StringVar(&file, "file", "", "File to write (default: standard output)")
	cmd.Flags().BoolVar(&includeSuppressed, "include-suppressed", false, "Also export suppressed contacts and those whose consent is withdrawn")
	return cmd
}
