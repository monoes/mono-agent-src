package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/dbconn"
	"github.com/monoes/mono-agent/internal/monomind"
)

// ---------------------------------------------------------------------------
// People
// ---------------------------------------------------------------------------

// UpsertPerson inserts a new person or updates an existing one matched by
// platform_username + platform + profile_id (person.ProfileID; an empty
// ProfileID is refused with ErrNoProfile).
// personKGDisplayName returns the best available human-readable name for a
// knowledge-graph node representing a person.
func personKGDisplayName(p *Person) string {
	if p.FullName != "" {
		return p.FullName
	}
	return p.PlatformUsername
}

// personKGDescription summarizes a person's known fields for a
// knowledge-graph node description.
func personKGDescription(p *Person) string {
	desc := fmt.Sprintf("%s on %s", personKGDisplayName(p), p.Platform)
	if p.JobTitle != "" {
		desc += fmt.Sprintf(", %s", p.JobTitle)
	}
	if p.Introduction != "" {
		desc += fmt.Sprintf(" — %s", p.Introduction)
	}
	return desc
}

func (d *Database) UpsertPerson(person *Person) error {
	if person.ID == "" {
		person.ID = NewID()
	}
	if err := requireProfile(person.ProfileID); err != nil {
		return err
	}
	now := time.Now().UTC()

	// A row stored under another spelling of the platform is the same person:
	// update it, keeping its spelling.
	if spelling, ok, err := storedPlatform(d.DB, person.ProfileID, person.Platform, person.PlatformUsername); err != nil {
		return fmt.Errorf("looking up person %s/%s: %w", person.Platform, person.PlatformUsername, err)
	} else if ok {
		person.Platform = spelling
	}

	_, err := d.DB.Exec(`
		INSERT INTO people (
			id, platform_username, platform, full_name, image_url,
			contact_details, website, content_count, follower_count,
			following_count, introduction, is_verified, category, job_title,
			profile_id, created_at, updated_at, `+personContactInsertCols+`
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,`+personContactInsertVals+`)
		ON CONFLICT(platform_username, platform, profile_id)
		DO UPDATE SET`+personContactUpsertSet+`
			full_name       = COALESCE(excluded.full_name,              people.full_name),
			image_url       = COALESCE(excluded.image_url,              people.image_url),
			contact_details = COALESCE(excluded.contact_details,        people.contact_details),
			website         = COALESCE(excluded.website,                people.website),
			content_count   = COALESCE(NULLIF(excluded.content_count,   0), people.content_count),
			follower_count  = COALESCE(excluded.follower_count,         people.follower_count),
			following_count = COALESCE(NULLIF(excluded.following_count, 0), people.following_count),
			introduction    = COALESCE(excluded.introduction,           people.introduction),
			is_verified     = COALESCE(NULLIF(excluded.is_verified,     0), people.is_verified),
			category        = COALESCE(excluded.category,               people.category),
			job_title       = COALESCE(excluded.job_title,               people.job_title),
			updated_at      = excluded.updated_at`,
		append([]any{person.ID, person.PlatformUsername, person.Platform,
			nullStr(person.FullName), nullStr(person.ImageURL),
			nullStr(person.ContactDetails), nullStr(person.Website),
			person.ContentCount, nullStr(person.FollowerCount), person.FollowingCount,
			nullStr(person.Introduction), boolToInt(person.IsVerified),
			nullStr(person.Category), nullStr(person.JobTitle),
			person.ProfileID, now, now}, personContactArgs(person)...)...,
	)
	if err != nil {
		return fmt.Errorf("upserting person %s/%s: %w", person.Platform, person.PlatformUsername, err)
	}

	d.kg.start(func(started func()) {
		node := monomind.KGNode{Name: personKGDisplayName(person), Type: "person", Description: personKGDescription(person)}
		_ = monomind.SyncToKnowledgeGraphStarted(context.Background(), d.DB, person.ProfileID, []monomind.KGNode{node}, nil, "person:"+person.ID, started)
	})

	return nil
}

// GetPersonInProfile is GetPerson for a person of the profile: nil when the id belongs to another profile.
func (d *Database) GetPersonInProfile(profileID, id string) (*Person, error) {
	if err := requireProfile(profileID); err != nil {
		return nil, err
	}
	var one int
	err := d.DB.QueryRow(`SELECT 1 FROM people WHERE id = ? AND profile_id = ?`, id, profileID).Scan(&one)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting person %s: %w", id, err)
	}
	return d.GetPerson(id)
}

// GetPerson retrieves a single person by ID, whatever profile it belongs to (GetPersonInProfile is the
// scoped form). Returns nil when not found.
func (d *Database) GetPerson(id string) (*Person, error) {
	p := &Person{}
	var fullName, imageURL, contactDetails, website, followerCount sql.NullString
	var introduction, category, jobTitle sql.NullString
	var isVerified, contentCount, followingCount sql.NullInt64
	var contact PersonContactScan

	err := d.DB.QueryRow(`
		SELECT id, COALESCE(platform_username, ''), COALESCE(platform, ''), full_name, image_url,
		       contact_details, website, COALESCE(content_count, 0), follower_count,
		       COALESCE(following_count, 0), introduction, COALESCE(is_verified, 0), category, job_title,
		       created_at, updated_at, `+PersonContactColumns+`
		FROM people WHERE id = ?`, id,
	).Scan(
		append([]any{&p.ID, &p.PlatformUsername, &p.Platform, &fullName, &imageURL,
			&contactDetails, &website, &contentCount, &followerCount,
			&followingCount, &introduction, &isVerified, &category, &jobTitle,
			&p.CreatedAt, &p.UpdatedAt}, contact.Dest()...)...,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting person %s: %w", id, err)
	}

	p.FullName = fullName.String
	p.ImageURL = imageURL.String
	p.ContactDetails = contactDetails.String
	p.Website = website.String
	p.FollowerCount = followerCount.String
	p.ContentCount = int(contentCount.Int64)
	p.FollowingCount = int(followingCount.Int64)
	p.Introduction = introduction.String
	p.IsVerified = isVerified.Valid && isVerified.Int64 != 0
	p.Category = category.String
	p.JobTitle = jobTitle.String
	contact.Apply(p)

	return p, nil
}

// GetPersonByUsername retrieves a single person by (platform_username,
// platform, profileID), the same unique key UpsertPerson conflicts on.
// Returns nil when not found.
func (d *Database) GetPersonByUsername(platformUsername, platform, profileID string) (*Person, error) {
	if err := requireProfile(profileID); err != nil {
		return nil, err
	}
	p := &Person{}
	var fullName, imageURL, contactDetails, website, followerCount sql.NullString
	var introduction, category, jobTitle sql.NullString
	var isVerified, contentCount, followingCount sql.NullInt64
	var contact PersonContactScan

	err := d.DB.QueryRow(`
		SELECT id, COALESCE(platform_username, ''), COALESCE(platform, ''), full_name, image_url,
		       contact_details, website, COALESCE(content_count, 0), follower_count,
		       COALESCE(following_count, 0), introduction, COALESCE(is_verified, 0), category, job_title,
		       profile_id, created_at, updated_at, `+PersonContactColumns+`
		FROM people WHERE platform_username = ? AND platform = ? AND profile_id = ?`, platformUsername, platform, profileID,
	).Scan(
		append([]any{&p.ID, &p.PlatformUsername, &p.Platform, &fullName, &imageURL,
			&contactDetails, &website, &contentCount, &followerCount,
			&followingCount, &introduction, &isVerified, &category, &jobTitle,
			&p.ProfileID, &p.CreatedAt, &p.UpdatedAt}, contact.Dest()...)...,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting person %s/%s: %w", platform, platformUsername, err)
	}

	p.FullName = fullName.String
	p.ImageURL = imageURL.String
	p.ContactDetails = contactDetails.String
	p.Website = website.String
	p.FollowerCount = followerCount.String
	p.ContentCount = int(contentCount.Int64)
	p.FollowingCount = int(followingCount.Int64)
	p.Introduction = introduction.String
	p.IsVerified = isVerified.Valid && isVerified.Int64 != 0
	p.Category = category.String
	p.JobTitle = jobTitle.String
	contact.Apply(p)

	return p, nil
}

// DeletePerson removes a person row of the profile. Knowledge-graph entries created for
// this person are intentionally left in place as a historical record —
// there is no KG delete/rollback wired up here (out of scope).
// A person of another profile is "not found".
func (d *Database) DeletePerson(profileID, id string) error {
	if err := requireProfile(profileID); err != nil {
		return err
	}
	result, err := d.DB.Exec("DELETE FROM people WHERE id = ? AND profile_id = ?", id, profileID)
	if err != nil {
		return fmt.Errorf("deleting person %s: %w", id, err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("person %s not found", id)
	}
	return nil
}

// BatchUpsertPeople inserts or updates multiple people within a single
// transaction. Like UpsertPerson, an empty field never overwrites a stored
// value, so re-saving a person with fewer fields keeps their enrichment.
func (d *Database) BatchUpsertPeople(people []*Person) error {
	if len(people) == 0 {
		return nil
	}
	for _, p := range people {
		if err := requireProfile(p.ProfileID); err != nil {
			return err
		}
	}

	ctx := context.Background()
	if err := dbconn.WithWriteTx(ctx, d.DB, func(conn *sql.Conn) error {
		stmt, err := conn.PrepareContext(ctx, `
			INSERT INTO people (
				id, platform_username, platform, full_name, image_url,
				contact_details, website, content_count, follower_count,
				following_count, introduction, is_verified, category, job_title,
				profile_id, created_at, updated_at, `+personContactInsertCols+`
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,`+personContactInsertVals+`)
			ON CONFLICT(platform_username, platform, profile_id)
			DO UPDATE SET`+personContactUpsertSet+`
				full_name       = COALESCE(excluded.full_name,              people.full_name),
				image_url       = COALESCE(excluded.image_url,              people.image_url),
				contact_details = COALESCE(excluded.contact_details,        people.contact_details),
				website         = COALESCE(excluded.website,                people.website),
				content_count   = COALESCE(NULLIF(excluded.content_count,   0), people.content_count),
				follower_count  = COALESCE(excluded.follower_count,         people.follower_count),
				following_count = COALESCE(NULLIF(excluded.following_count, 0), people.following_count),
				introduction    = COALESCE(excluded.introduction,           people.introduction),
				is_verified     = COALESCE(NULLIF(excluded.is_verified,     0), people.is_verified),
				category        = COALESCE(excluded.category,               people.category),
				job_title       = COALESCE(excluded.job_title,              people.job_title),
				updated_at      = excluded.updated_at`)
		if err != nil {
			return fmt.Errorf("preparing batch people upsert: %w", err)
		}
		defer stmt.Close()

		txq := dbconn.ConnTx{Ctx: ctx, Conn: conn}
		now := time.Now().UTC()
		for _, p := range people {
			if p.ID == "" {
				p.ID = NewID()
			}
			if spelling, ok, err := storedPlatform(txq, p.ProfileID, p.Platform, p.PlatformUsername); err != nil {
				return fmt.Errorf("looking up person %s/%s: %w", p.Platform, p.PlatformUsername, err)
			} else if ok {
				p.Platform = spelling
			}
			if _, err := stmt.ExecContext(ctx,
				append([]any{p.ID, p.PlatformUsername, p.Platform,
					nullStr(p.FullName), nullStr(p.ImageURL),
					nullStr(p.ContactDetails), nullStr(p.Website),
					p.ContentCount, nullStr(p.FollowerCount), p.FollowingCount,
					nullStr(p.Introduction), boolToInt(p.IsVerified),
					nullStr(p.Category), nullStr(p.JobTitle),
					p.ProfileID, now, now}, personContactArgs(p)...)...,
			); err != nil {
				return fmt.Errorf("upserting person %s/%s: %w", p.Platform, p.PlatformUsername, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// Batches are expected to belong to a single profile in practice;
	// group by profile defensively rather than assuming that. Each profile's
	// sync is a sync of its own, so each counts as started when its monomind
	// process runs.
	byProfile := make(map[string][]monomind.KGNode)
	for _, p := range people {
		node := monomind.KGNode{Name: personKGDisplayName(p), Type: "person", Description: personKGDescription(p)}
		byProfile[p.ProfileID] = append(byProfile[p.ProfileID], node)
	}
	for profileID, nodes := range byProfile {
		d.kg.start(func(started func()) {
			_ = monomind.SyncToKnowledgeGraphStarted(context.Background(), d.DB, profileID, nodes, nil, "people-batch:"+people[0].ID, started)
		})
	}

	return nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// nullStr converts an empty string to a sql.NullString with Valid=false,
// otherwise returns a valid NullString.
func nullStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// boolToInt converts a Go bool to a SQLite-friendly integer (0 or 1).
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullTime converts a zero time.Time to a sql.NullTime with Valid=false,
// otherwise returns a valid NullTime.
func nullTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t, Valid: true}
}
