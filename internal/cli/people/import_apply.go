package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/peoplepatch"
)

// importReport is what an import did, or with --dry-run would do.
type importReport struct {
	DryRun      bool         `json:"dry_run"`
	Created     int          `json:"created"`
	Merged      int          `json:"merged"`
	Skipped     int          `json:"skipped"`
	SkippedRows []skippedRow `json:"skipped_rows"`
	// KeptRows are rows imported without the change they asked of a
	// do-not-contact mark or a withdrawn consent.
	KeptRows []skippedRow `json:"kept_rows"`
}

// skippedRow is a row the import left out (or a part of it it kept), and why.
type skippedRow struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

func (r *importReport) skip(row int, reason string) {
	r.Skipped++
	r.SkippedRows = append(r.SkippedRows, skippedRow{Row: row, Reason: reason})
}

func (r *importReport) keep(row int, reason string) {
	r.KeptRows = append(r.KeptRows, skippedRow{Row: row, Reason: reason})
}

// print writes the report as text.
func (r importReport) print(w io.Writer) {
	if r.DryRun {
		fmt.Fprintf(w, "Dry run, nothing was saved: %d would be created, %d merged, %d skipped.\n", r.Created, r.Merged, r.Skipped)
	} else {
		fmt.Fprintf(w, "Imported %d person(s): %d created, %d merged, %d skipped.\n", r.Created+r.Merged, r.Created, r.Merged, r.Skipped)
	}
	for _, s := range r.SkippedRows {
		fmt.Fprintf(w, "  row %d skipped: %s\n", s.Row, s.Reason)
	}
	for _, k := range r.KeptRows {
		fmt.Fprintf(w, "  row %d: %s\n", k.Row, k.Reason)
	}
}

// storedContact is what an import reads of a stored person before writing
// it: its key, the multi-valued fields it merges into, and the do-not-contact
// state only the user may lift.
type storedContact struct {
	id, platform, username string
	emails, phones         []string
	custom                 map[string]string
	consent                string
	suppressed             bool
	// category and introduction are its review state (peoplereview.Stored).
	category, introduction string
}

// loadStoredContact reads the person id.
func loadStoredContact(ctx context.Context, tx *sql.Tx, id string) (storedContact, error) {
	s := storedContact{id: id}
	var emails, phones, custom string
	var suppressed int
	err := tx.QueryRowContext(ctx,
		`SELECT platform, platform_username, COALESCE(emails,''), COALESCE(phones,''), COALESCE(custom_fields,''),
		        COALESCE(consent,''), COALESCE(suppressed,0), COALESCE(category,''), COALESCE(introduction,'')
		 FROM people WHERE id = ?`, id).Scan(&s.platform, &s.username, &emails, &phones, &custom, &s.consent, &suppressed,
		&s.category, &s.introduction)
	if err != nil {
		return s, fmt.Errorf("reading person %s: %w", id, err)
	}
	s.emails, s.phones, s.custom = jsonList(emails), jsonList(phones), customMap(custom)
	s.suppressed = suppressed != 0
	return s, nil
}

// guardNotTheUser is peoplepatch.GuardNotOperator for a row written by a
// process that is not the user's: it may mark the person suppressed or
// withdraw their consent (with its time), never clear suppressed, set
// consent granted, change a withdrawn consent, or date a consent otherwise.
// A consent of unknown is left out: the import never writes it over a
// stored one. consent_at counts only when the row names it, not the time
// the import stamps on a consent given without one.
func guardNotTheUser(c contactRow, stored *storedContact, who string) error {
	var p peoplepatch.Patch
	if c.consentSet && c.consent != peoplecontact.ConsentUnknown {
		v := c.consent
		p.Consent = &v
	}
	if c.consentAtNamed {
		p.ConsentAt = c.consentAt
	}
	if c.suppressedSet {
		v := c.suppressed
		p.Suppressed = &v
	}
	var s peoplepatch.Stored
	if stored != nil {
		s = peoplepatch.Stored{Found: true, Suppressed: stored.suppressed, Consent: stored.consent}
	}
	return peoplepatch.GuardNotOperator(s, p, who)
}

// personIDByKey is the id of the person platform/username of profileID, or
// "" when there is none. It picks the row storage.ResolvePlatform and
// peoplereview.StoredPerson pick: the platform compared without case, the
// exact spelling first, then the most recently updated. The "+" keeps SQLite
// on the username index rather than scanning the whole profile.
func personIDByKey(ctx context.Context, tx *sql.Tx, profileID, platform, username string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM people WHERE platform_username = ? AND +profile_id = ? AND UPPER(platform) = UPPER(?)
		 ORDER BY (platform = ?) DESC, updated_at DESC LIMIT 1`,
		username, profileID, platform, platform).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// personWrite is the columns one import row writes: the base columns it
// names, and the contact columns.
type personWrite struct {
	cols map[string]interface{}
}

// set names column col with value v.
func (w *personWrite) set(col string, v interface{}) {
	if w.cols == nil {
		w.cols = map[string]interface{}{}
	}
	w.cols[col] = v
}

// applyContact adds the contact fields of c to w, merged into stored (nil
// for a new person): emails, phones and custom fields are a union with what
// the person has; the rest overwrite when the row names them, except that an
// unknown consent never replaces a stored one, and a stored do-not-contact
// mark or withdrawn consent (with its time) is never changed: only `people
// unsuppress` and `people consent` change them. kept says what the row asked
// to change of them and did not, "" for nothing.
func (w *personWrite) applyContact(c contactRow, stored *storedContact) (kept string) {
	var sEmails, sPhones []string
	var sCustom map[string]string
	if stored != nil {
		sEmails, sPhones, sCustom = stored.emails, stored.phones, stored.custom
	}
	if len(c.emails) > 0 {
		b, _ := json.Marshal(mergeList(sEmails, c.emails, peoplecontact.NormalizeEmail))
		w.set("emails", string(b))
	}
	if len(c.phones) > 0 {
		b, _ := json.Marshal(mergeList(sPhones, c.phones, peoplecontact.NormalizePhone))
		w.set("phones", string(b))
	}
	if c.custom != nil {
		merged := map[string]string{}
		for k, v := range sCustom {
			merged[k] = v
		}
		for k, v := range c.custom {
			if v == nil {
				delete(merged, k)
			} else {
				merged[k] = *v
			}
		}
		b, _ := json.Marshal(merged)
		w.set("custom_fields", string(b))
	}
	for col, v := range c.text {
		if col == "kind" {
			w.set(col, v)
			continue
		}
		w.set(col, nullableStr(v))
	}
	var keptWhat []string
	if stored != nil && strings.EqualFold(stored.consent, peoplecontact.ConsentWithdrawn) {
		if c.consentAtNamed || (c.consentSet && c.consent != peoplecontact.ConsentUnknown && c.consent != peoplecontact.ConsentWithdrawn) {
			keptWhat = append(keptWhat, "consent withdrawn")
		}
	} else {
		if c.consentSet && (stored == nil || c.consent != peoplecontact.ConsentUnknown) {
			w.set("consent", c.consent)
		}
		if c.consentAt != nil {
			w.set("consent_at", *c.consentAt)
		}
	}
	if c.suppressedSet {
		if stored != nil && stored.suppressed && !c.suppressed {
			keptWhat = append(keptWhat, "suppressed")
		} else {
			w.set("suppressed", boolInt(c.suppressed))
		}
	}
	if len(keptWhat) == 0 {
		return ""
	}
	return "kept do-not-contact (" + strings.Join(keptWhat, ", ") + "); use people consent or people unsuppress to change it"
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sortedCols is the columns of w in a fixed order.
func (w personWrite) sortedCols() []string {
	cols := make([]string, 0, len(w.cols))
	for c := range w.cols {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	return cols
}

// insert adds a new person with the columns of w.
func (w personWrite) insert(ctx context.Context, tx *sql.Tx) error {
	cols := w.sortedCols()
	args := make([]interface{}, len(cols))
	for i, c := range cols {
		args[i] = w.cols[c]
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO people (`+strings.Join(cols, ", ")+`) VALUES (?`+strings.Repeat(",?", len(cols)-1)+`)`, args...)
	return err
}

// update writes the columns of w to the person id.
func (w personWrite) update(ctx context.Context, tx *sql.Tx, id string) error {
	cols := w.sortedCols()
	set := make([]string, len(cols))
	args := make([]interface{}, 0, len(cols)+1)
	for i, c := range cols {
		set[i] = c + " = ?"
		args = append(args, w.cols[c])
	}
	_, err := tx.ExecContext(ctx, `UPDATE people SET `+strings.Join(set, ", ")+` WHERE id = ?`, append(args, id)...)
	return err
}
