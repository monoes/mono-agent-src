package people

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/spf13/cobra"
)

// importOptions are the flags of `people import`.
type importOptions struct {
	file, platform, format, matchOn string
	dryRun                          bool
}

func (d Deps) newPeopleImportCmd() *cobra.Command {
	var o importOptions

	cmd := &cobra.Command{
		Use:   "import [file]",
		Short: "Import people and contacts from a JSON or CSV file",
		Long:  importHelp,
		Example: `  monoagentcli people import --file people.json --platform instagram
  monoagentcli people import --file contacts.csv --match-on email --dry-run
  monoagentcli people import contacts.csv --format csv`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.file == "" && len(args) == 1 {
				o.file = args[0]
			}
			if o.file == "" {
				return d.InvalidInput("--file is required")
			}
			return d.runPeopleImport(cmd, o)
		},
	}

	cmd.Flags().StringVar(&o.file, "file", "", "Path to the JSON array or CSV file of people (required)")
	cmd.Flags().StringVar(&o.platform, "platform", "", "Platform for every row (default: each row's platform, else generic)")
	cmd.Flags().StringVar(&o.format, "format", "", "File format: json or csv (default: from the file extension)")
	cmd.Flags().StringVar(&o.matchOn, "match-on", "", "Merge a row into the person already holding this: email, phone or external_id")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "Report what the import would do and save nothing")

	return cmd
}

func (d Deps) runPeopleImport(cmd *cobra.Command, o importOptions) error {
	format, err := importFormat(o.format, o.file)
	if err != nil {
		return d.InvalidInput("%v", err)
	}
	matchOn := strings.ToLower(strings.TrimSpace(o.matchOn))
	switch matchOn {
	case "", "email", "phone", "external_id":
	default:
		return d.InvalidInput("--match-on %q: use email, phone or external_id", o.matchOn)
	}

	db, err := d.OpenDB()
	if err != nil {
		return fmt.Errorf("initializing database: %w", err)
	}
	defer db.Close()

	data, err := readImportFile(o.file)
	if err != nil {
		return err
	}
	rawPeople, err := parseImportRows(data, format)
	if err != nil {
		return d.InvalidInput("%v", err)
	}
	if len(rawPeople) == 0 {
		if d.JSONOutput() {
			return writeJSONTo(os.Stdout, importReport{
				DryRun:      o.dryRun,
				SkippedRows: []skippedRow{},
				KeptRows:    []skippedRow{},
			})
		}
		fmt.Fprintln(os.Stderr, "No people found in file.")
		return nil
	}

	ctx := cmd.Context()
	tx, err := db.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	// Take the SQLite write lock before the first read (even on --dry-run, which
	// executes writes inside tx before rolling back) so a concurrent committer
	// cannot trigger SQLITE_BUSY_SNAPSHOT (517) on the first write.
	if _, err := tx.ExecContext(ctx, `UPDATE people SET updated_at = updated_at WHERE id = ''`); err != nil {
		return fmt.Errorf("acquiring write lock: %w", err)
	}

	imp := &importer{
		d: d, ctx: ctx, tx: tx, profileID: d.ProfileID(),
		platform: strings.TrimSpace(o.platform), matchOn: matchOn,
		now: time.Now().UTC(),
		// Run by anyone but the user, the import may not approve anyone
		// for outreach (peoplereview.NotOperatorCategory).
		notTheUser: opgate.RefusalFor("people"),
	}
	imp.report.DryRun = o.dryRun
	imp.report.SkippedRows = []skippedRow{}
	imp.report.KeptRows = []skippedRow{}
	var nodes []monomind.KGNode
	for i, raw := range rawPeople {
		node, err := imp.importRow(raw, i+1)
		if err != nil {
			return err
		}
		if node != nil {
			nodes = append(nodes, *node)
		}
	}

	if !o.dryRun {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("committing import: %w", err)
		}
		// Raw SQL above, so the storage layer's own sync did not run: send the
		// people to the knowledge graph and let it land before the process exits.
		if len(nodes) > 0 {
			var kg monomind.SyncGroup
			kg.Go(func(started func()) {
				_ = monomind.SyncToKnowledgeGraphStarted(ctx, db.DB, d.ProfileID(), nodes, nil, "people-import:"+nodes[0].Name, started)
			})
			kg.Settle()
		}
	}

	if d.JSONOutput() {
		return writeJSONTo(os.Stdout, imp.report)
	}
	imp.report.print(os.Stdout)
	return nil
}

// jsonArrayOrNil returns a stored JSON array as raw JSON, or nil when it is
// empty or not an array (so it drops out of the JSON output).
func jsonArrayOrNil(s string) json.RawMessage {
	var arr []json.RawMessage
	if s == "" || json.Unmarshal([]byte(s), &arr) != nil || len(arr) == 0 {
		return nil
	}
	return json.RawMessage(s)
}

// jsonObjectOrNil returns a stored JSON object as raw JSON, or nil when it
// is empty or not an object.
func jsonObjectOrNil(s string) json.RawMessage {
	var obj map[string]json.RawMessage
	if s == "" || json.Unmarshal([]byte(s), &obj) != nil || len(obj) == 0 {
		return nil
	}
	return json.RawMessage(s)
}

// nullableStr returns a sql.NullString; empty strings map to NULL.
func nullableStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// maxCount bounds a count a row may carry; anything above is not a count.
const maxCount = 1e12

// sane reports whether f is a usable count: finite, not negative, not absurd.
func sane(f float64) bool {
	return !math.IsNaN(f) && f >= 0 && f <= maxCount
}

// followerText reads follower_count as the text it was written as: a JSON
// string (kept as is, "1.2K" included, unless it is a number out of range) or a
// JSON number. Anything else is empty (not given); a nonsense number is an
// error naming the row.
func followerText(raw map[string]interface{}, row int) (string, error) {
	switch n := raw["follower_count"].(type) {
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil && !sane(f) {
			return "", fmt.Errorf("row %d: follower_count %q is not a usable count", row, n)
		}
		return n, nil
	case float64:
		if !sane(n) {
			return "", fmt.Errorf("row %d: follower_count %v is not a usable count", row, n)
		}
		return strconv.FormatFloat(n, 'f', -1, 64), nil
	}
	return "", nil
}

// countField reads a count that arrives as a JSON number or a numeric string.
// A missing key is 0 (not given); a value that is neither, or that is NaN,
// infinite, negative or above maxCount, is an error naming the row, never a
// silent zero or a platform-dependent int conversion.
func countField(raw map[string]interface{}, key string, row int) (int, error) {
	var f float64
	switch n := raw[key].(type) {
	case nil:
		return 0, nil
	case float64:
		f = n
	case string:
		if strings.TrimSpace(n) == "" {
			return 0, nil
		}
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(n), 64); err != nil {
			return 0, fmt.Errorf("row %d: %s %q is not a number", row, key, n)
		}
	default:
		return 0, fmt.Errorf("row %d: %s is not a number", row, key)
	}
	if !sane(f) {
		return 0, fmt.Errorf("row %d: %s %v is not a usable count", row, key, f)
	}
	return int(f), nil
}
