package browserctl

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Storing the browser permissions: the configs row (PermissionsSetting),
// read with its legacy forms and changed with a compare-and-set.

// LoadPermissions reads the setting; kinds it does not name have their
// default level. With no setting yet, the old allowlist (browser_agent_
// allowlist) is read as allow rules; the first SavePermissions keeps them.
func LoadPermissions(db *sql.DB) (Permissions, error) {
	raw, found, err := permissionsRow(db)
	if err != nil {
		return DefaultPermissions(), err
	}
	p, legacy, err := parsePermissions(db, raw, found)
	if err == nil && legacy {
		// Saved back with the schema, so it happens once and a choice made
		// after it is kept; a writer that got there first wins.
		if _, b, err := encodePermissions(p); err == nil {
			_, _ = db.Exec(`UPDATE configs SET config_data = ?, updated_at = CURRENT_TIMESTAMP
				WHERE name = ? AND config_data = ?`, b, PermissionsSetting, raw)
		}
	}
	return p, err
}

// permissionsSchema is the stored setting's version, written with it. A
// row without one may hold org=full, the default of builds before the
// release (which made dev the default for org roles): read once, org goes
// back to its default.
const permissionsSchema = 2

// storedPermissions is the setting as the configs row holds it.
type storedPermissions struct {
	Schema int               `json:"schema,omitempty"`
	Levels map[string]string `json:"levels"`
	Sites  []SiteRule        `json:"sites"`
}

// permissionsRow is the stored setting's text; found is false when there
// is none yet.
func permissionsRow(db *sql.DB) (raw string, found bool, err error) {
	err = db.QueryRow(`SELECT config_data FROM configs WHERE name = ?`, PermissionsSetting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading the browser permissions: %w", err)
	}
	return raw, true, nil
}

// parsePermissions reads the stored text (found: there is a row). legacy
// reports a row from before permissionsSchema whose org=full was reset.
func parsePermissions(db *sql.DB, raw string, found bool) (p Permissions, legacy bool, err error) {
	p = DefaultPermissions()
	if !found {
		old, err := loadOldAllowlist(db)
		if err != nil {
			return p, false, err
		}
		for _, o := range old {
			p.Sites = append(p.Sites, SiteRule{Origin: o, Rule: RuleAllow})
		}
		return p, false, nil
	}
	var stored storedPermissions
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return p, false, fmt.Errorf("reading the browser permissions: %w", err)
	}
	for k, v := range stored.Levels {
		if k == KindOrg && v == LevelFull && stored.Schema < permissionsSchema {
			legacy = true
			continue
		}
		if validKind(k) && validLevel(v) && levelAllowed(k, v) {
			p.Levels[k] = v
		}
	}
	for _, s := range stored.Sites {
		if c, err := canonSite(s); err == nil {
			p.Sites = mergeSite(p.Sites, c)
		}
	}
	return p, legacy, nil
}

// canonSite checks one rule and puts its origin in canonical form.
func canonSite(s SiteRule) (SiteRule, error) {
	if s.Rule != RuleAllow && s.Rule != RuleBlock {
		return s, fmt.Errorf("%s: a site rule is allow or block, not %q", s.Origin, s.Rule)
	}
	o, err := normalizeSiteEntry(s.Origin, s.Rule)
	if err != nil {
		return s, err
	}
	return SiteRule{Origin: o, Rule: s.Rule}, nil
}

// mergeSite adds s to sites, one rule per origin: a block wins over an
// allow stored under the same canonical origin.
func mergeSite(sites []SiteRule, s SiteRule) []SiteRule {
	for i, have := range sites {
		if have.Origin == s.Origin {
			if s.Rule == RuleBlock {
				sites[i] = s
			}
			return sites
		}
	}
	return append(sites, s)
}

// SavePermissions stores p (sites sorted, one rule per origin), replacing
// what is stored. A change to the stored permissions goes through
// UpdatePermissions, so a concurrent one is never lost.
func SavePermissions(db *sql.DB, p Permissions) error {
	_, b, err := encodePermissions(p)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO configs (name, config_data, created_at, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(name) DO UPDATE SET config_data = excluded.config_data, updated_at = excluded.updated_at`,
		PermissionsSetting, b)
	if err != nil {
		return fmt.Errorf("saving the browser permissions: %w", err)
	}
	return nil
}

// errPermissionsBusy: other writers kept changing the setting under
// UpdatePermissions.
var errPermissionsBusy = errors.New("the browser permissions kept changing while saving: try again")

// afterPermissionsRead runs between UpdatePermissions' read and its write
// (tests interleave a second writer there).
var afterPermissionsRead func()

// UpdatePermissions applies change to the stored permissions atomically:
// it reads them, applies change, and stores the result only if the row
// still holds what it read (a compare-and-set on the configs row), reading
// again when another writer got there first. It returns what it stored.
func UpdatePermissions(db *sql.DB, change func(*Permissions) error) (Permissions, error) {
	for range 50 {
		raw, found, err := permissionsRow(db)
		if err != nil {
			return Permissions{}, err
		}
		p, _, err := parsePermissions(db, raw, found)
		if err != nil {
			return p, err
		}
		if err := change(&p); err != nil {
			return p, err
		}
		out, b, err := encodePermissions(p)
		if err != nil {
			return p, err
		}
		if afterPermissionsRead != nil {
			afterPermissionsRead()
		}
		var res sql.Result
		if found {
			res, err = db.Exec(`UPDATE configs SET config_data = ?, updated_at = CURRENT_TIMESTAMP
				WHERE name = ? AND config_data = ?`, b, PermissionsSetting, raw)
		} else {
			res, err = db.Exec(`INSERT INTO configs (name, config_data, created_at, updated_at)
				VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP) ON CONFLICT(name) DO NOTHING`, PermissionsSetting, b)
		}
		if err != nil {
			return p, fmt.Errorf("saving the browser permissions: %w", err)
		}
		if n, err := res.RowsAffected(); err == nil && n == 1 {
			return out, nil
		}
	}
	return Permissions{}, errPermissionsBusy
}

// encodePermissions checks p and returns its stored form and text (with
// permissionsSchema).
func encodePermissions(p Permissions) (Permissions, string, error) {
	out := DefaultPermissions()
	for k, v := range p.Levels {
		if !validKind(k) || !validLevel(v) {
			return out, "", fmt.Errorf("%s: %s is not a level for %s", PermissionsSetting, v, k)
		}
		if !levelAllowed(k, v) {
			return out, "", fmt.Errorf("%s: %s can never be %s: a submit on a real site always waits for a person", PermissionsSetting, k, v)
		}
		out.Levels[k] = v
	}
	for _, s := range p.Sites {
		c, err := canonSite(s)
		if err != nil {
			return out, "", err
		}
		out.Sites = mergeSite(out.Sites, c)
	}
	sort.Slice(out.Sites, func(i, j int) bool { return out.Sites[i].Origin < out.Sites[j].Origin })
	b, err := json.Marshal(storedPermissions{Schema: permissionsSchema, Levels: out.Levels, Sites: out.Sites})
	return out, string(b), err
}
