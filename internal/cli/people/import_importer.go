package people

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/peoplereview"
	"github.com/monoes/mono-agent/internal/storage"
)

// importer writes the rows of one `people import` in one transaction.
type importer struct {
	d          Deps
	ctx        context.Context
	tx         *sql.Tx
	profileID  string
	platform   string // --platform, or "" for each row's own
	matchOn    string // --match-on, or ""
	now        time.Time
	notTheUser string // opgate.Refusal(): non-empty when an agent runs the import
	report     importReport
	matches    *matchIndex // the --match-on values, read at the first row
}

// invalid is the error for a row that makes the whole import fail.
func (imp *importer) invalid(err error) error {
	return imp.d.InvalidInput("%v; nothing was imported", err)
}

// importRow writes one row: it creates a person, merges into an existing one,
// or skips the row (in the report). It returns the person's knowledge-graph
// node, nil for a skipped row. An error fails the whole import.
func (imp *importer) importRow(raw map[string]interface{}, row int) (*monomind.KGNode, error) {
	platform := imp.platform
	if platform == "" {
		platform, _ = raw["platform"].(string)
		platform = strings.TrimSpace(platform)
	}
	if platform == "" {
		platform = peoplecontact.PlatformGeneric
	}
	generic := strings.EqualFold(platform, peoplecontact.PlatformGeneric)
	username, _ := raw["platform_username"].(string)
	if username == "" {
		username, _ = raw["username"].(string)
	}
	username = strings.TrimSpace(username)

	contact, err := readContactRow(raw, row, imp.now)
	if err != nil {
		return nil, imp.invalid(err)
	}
	fullName, _ := raw["full_name"].(string)
	imageURL, _ := raw["image_url"].(string)
	contactDetails, _ := raw["contact_details"].(string)
	website, _ := raw["website"].(string)
	introduction, _ := raw["introduction"].(string)
	category, _ := raw["category"].(string)
	jobTitle, _ := raw["job_title"].(string)
	followerCount, err := followerText(raw, row)
	if err != nil {
		return nil, imp.invalid(err)
	}
	contentCount, err := countField(raw, "content_count", row)
	if err != nil {
		return nil, imp.invalid(err)
	}
	followingCount, err := countField(raw, "following_count", row)
	if err != nil {
		return nil, imp.invalid(err)
	}
	isVerified, _, err := boolField(raw, "is_verified", row)
	if err != nil {
		return nil, imp.invalid(err)
	}
	if username == "" && generic {
		username = peoplecontact.GenericUsername(contact.text["external_id"], contact.emails, contact.phones, strings.TrimSpace(website))
	}

	stored, err := imp.target(raw, contact, platform, username)
	if err != nil {
		return nil, err
	}
	if stored == nil && username == "" {
		if generic {
			imp.report.skip(row, "no platform_username, external_id, email, phone or website to identify the contact")
		} else {
			imp.report.skip(row, "no platform_username")
		}
		return nil, nil
	}
	// A new person gets the canonical (upper-case) spelling of the platform,
	// as storage.ResolvePlatform gives it; a stored one keeps its own.
	storedPlatform := strings.ToUpper(platform)
	// The review state of the row the write lands on: the same row
	// peoplereview.StoredPerson reads (its exact spelling sorts first).
	var review peoplereview.Stored
	if stored != nil {
		storedPlatform, username = stored.platform, stored.username
		review = peoplereview.Stored{Found: true, Category: stored.category, Introduction: stored.introduction}
	}
	if imp.notTheUser != "" {
		// Marking someone do-not-contact is open to anyone; lifting it or
		// recording consent is the user's, like an approval.
		if err := guardNotTheUser(contact, stored, "an import not run by the user ("+imp.notTheUser+")"); err != nil {
			return nil, imp.d.InvalidInput("importing %s: row %d: %v; nothing was imported", username, row, err)
		}
	}
	if imp.notTheUser != "" {
		// A key the row leaves out keeps the stored value, so it is not a
		// change of the text; a key it names, empty included, is.
		intro := introduction
		if _, named := raw["introduction"]; !named && review.Found {
			intro = review.Introduction
		}
		// An empty category is a request to clear it; an agent may not
		// demote an approved person that way by accident, so it counts as
		// leaving the stored one alone.
		named := category != ""
		if !named {
			delete(raw, "category")
		}
		category, err = peoplereview.NotOperatorCategory(review, category, named, intro, "an import an agent, the chat or a workflow runs")
		if err != nil {
			return nil, imp.d.InvalidInput("importing %s: %v (%s); nothing was imported", username, err, imp.notTheUser)
		}
		if !named && review.Found && category != "" {
			// The edit queued the person (Pending): store it.
			raw["category"] = category
		}
	}
	// The same category in another spelling ("APPROVED ", "Approved") is not
	// a change: keep the stored spelling, so a reader that matches it exactly
	// still sees the person as it was.
	if review.Found && strings.EqualFold(strings.TrimSpace(category), strings.TrimSpace(review.Category)) {
		category = review.Category
	}

	base := map[string]interface{}{
		"full_name": nullableStr(fullName), "image_url": nullableStr(imageURL),
		"contact_details": nullableStr(contactDetails), "website": nullableStr(website),
		"content_count": contentCount, "follower_count": nullableStr(followerCount),
		"following_count": followingCount, "introduction": nullableStr(introduction),
		"is_verified": boolInt(isVerified), "category": nullableStr(category),
		"job_title": nullableStr(jobTitle),
	}
	var w personWrite
	for _, c := range importColumns {
		// A new person gets every base column; a stored one only those the
		// row names.
		if _, named := raw[c.key]; named || stored == nil {
			w.set(c.col, base[c.key])
		}
	}
	if kept := w.applyContact(contact, stored); kept != "" {
		imp.report.keep(row, kept)
	}
	w.set("updated_at", imp.now)
	if stored != nil {
		if err := w.update(imp.ctx, imp.tx, stored.id); err != nil {
			return nil, fmt.Errorf("importing person %s: %w", username, err)
		}
		imp.matched(stored.id, contact)
		imp.report.Merged++
	} else {
		id := imp.newID(raw)
		w.set("id", id)
		w.set("platform_username", username)
		w.set("platform", storedPlatform)
		w.set("profile_id", imp.profileID)
		w.set("created_at", imp.now)
		if err := w.insert(imp.ctx, imp.tx); err != nil {
			return nil, fmt.Errorf("importing person %s: %w", username, err)
		}
		imp.matched(id, contact)
		imp.report.Created++
	}

	name := fullName
	if name == "" {
		name = username
	}
	desc := name + " on " + strings.ToLower(storedPlatform)
	if jobTitle != "" {
		desc += ", " + jobTitle
	}
	if introduction != "" {
		desc += " — " + introduction
	}
	return &monomind.KGNode{Name: name, Type: "person", Description: desc}, nil
}

// target is the stored person the row updates, or nil for a new one: the
// person --match-on finds, else the one with the row's id, else the one with
// the row's platform and username.
func (imp *importer) target(raw map[string]interface{}, c contactRow, platform, username string) (*storedContact, error) {
	id, err := imp.match(c)
	if err != nil {
		return nil, err
	}
	if id == "" {
		if rowID, _ := raw["id"].(string); rowID != "" {
			if id, err = imp.idInProfile(rowID); err != nil {
				return nil, err
			}
		}
	}
	if id == "" && username != "" {
		if id, err = personIDByKey(imp.ctx, imp.tx, imp.profileID, platform, username); err != nil {
			return nil, fmt.Errorf("looking up %s: %w", username, err)
		}
	}
	if id == "" {
		return nil, nil
	}
	s, err := loadStoredContact(imp.ctx, imp.tx, id)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// match is the id of the person of the profile that already holds one of the
// row's values of the --match-on key, or "".
func (imp *importer) match(c contactRow) (string, error) {
	if imp.matchOn == "" {
		return "", nil
	}
	if imp.matches == nil {
		idx, err := loadMatchIndex(imp.ctx, imp.tx, imp.profileID, imp.matchOn)
		if err != nil {
			return "", err
		}
		imp.matches = idx
	}
	return imp.matches.find(imp.matches.rowValues(c)), nil
}

// matched records that person id now holds the --match-on values of c.
func (imp *importer) matched(id string, c contactRow) {
	if imp.matches != nil {
		imp.matches.add(id, imp.matches.rowValues(c))
	}
}

// idInProfile is id when a person of the profile has it, else "".
func (imp *importer) idInProfile(id string) (string, error) {
	var found string
	err := imp.tx.QueryRowContext(imp.ctx, `SELECT id FROM people WHERE id = ? AND profile_id = ?`, id, imp.profileID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return found, err
}

// newID is the id of a new person: the row's id when no person has it yet,
// else a fresh one.
func (imp *importer) newID(raw map[string]interface{}) string {
	if id, _ := raw["id"].(string); id != "" {
		var n int
		if imp.tx.QueryRowContext(imp.ctx, `SELECT COUNT(*) FROM people WHERE id = ?`, id).Scan(&n) == nil && n == 0 {
			return id
		}
	}
	return storage.NewID()
}
