package peoplenodes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/peoplepatch"
)

// contactPatch is the contact fields of an item (#1929). A field the item
// leaves empty keeps the stored value. The website is not in it: the upsert
// writes it with the profile fields. A kind other than person or company (a
// scraped item's own "kind") is not the person's and is left out.
func contactPatch(data map[string]interface{}) (peoplepatch.Patch, error) {
	fields := make(map[string]any, len(peoplepatch.Keys))
	for _, k := range peoplepatch.Keys {
		if v, ok := data[k]; ok && k != "website" {
			fields[k] = v
		}
	}
	if k, ok := fields["kind"].(string); ok {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "person" && k != "company" {
			delete(fields, "kind")
		}
	}
	return peoplepatch.Decode(fields, true)
}

// matchedPerson is the platform and username of the person of profileID whose
// matchOn field matches the item's, or ok false.
func matchedPerson(ctx context.Context, tx *sql.Tx, profileID, matchOn string, p peoplepatch.Patch) (platform, username string, ok bool, err error) {
	value := p.Key(matchOn)
	if matchOn == "" || value == "" {
		return "", "", false, nil
	}
	id, err := peoplecontact.FindMatch(ctx, tx, profileID, matchOn, value)
	if err != nil || id == "" {
		return "", "", false, err
	}
	err = tx.QueryRowContext(ctx, `SELECT platform, platform_username FROM people WHERE id = ? AND profile_id = ?`, id, profileID).
		Scan(&platform, &username)
	return platform, username, err == nil, err
}

// personID is the id of the person platform/username of profileID, or "".
func personID(ctx context.Context, tx *sql.Tx, profileID, platform, username string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM people WHERE platform_username = ? AND platform = ? AND profile_id = ?`,
		username, platform, profileID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("looking up %s/%s: %w", platform, username, err)
	}
	return id, nil
}
