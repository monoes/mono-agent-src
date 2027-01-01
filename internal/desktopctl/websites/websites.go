// Package websites is the helper's reading of the browser permissions
// (internal/browserctl), for web page content seen through the desktop. It
// reads the stored setting itself so that the helper binary stays small.
//
// The helper cannot tell which kind of agent is calling, so a site is open
// only when every kind has full access and no rule blocks it. Anything that
// cannot be read closes it. The database is the user's: this is not a defence
// against a process of the same user that rewrites it.
package websites

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"

	_ "modernc.org/sqlite" // the database driver
)

const setting = "browser_agent_permissions"

// kinds are browserctl.Kinds.
var kinds = []string{"coder", "apply", "org", "chat", "other"}

type stored struct {
	Schema int               `json:"schema"`
	Levels map[string]string `json:"levels"`
	Sites  []struct {
		Origin string `json:"origin"`
		Rule   string `json:"rule"`
	} `json:"sites"`
}

// Gate answers for the database at path, read afresh each time.
func Gate(path string) func(rawURL string) bool { return gate(path, true) }

// Unblocked opens any site no rule blocks, for a user who gave every app full
// access. A blocked site is their refusal and stays closed.
func Unblocked(path string) func(rawURL string) bool { return gate(path, false) }

func gate(path string, needFull bool) func(rawURL string) bool {
	return func(rawURL string) bool {
		s, ok := load(path)
		if !ok {
			return false
		}
		for _, k := range kinds {
			if l := s.Levels[k]; needFull && l != "full" && l != "full-no-approvals" {
				return false
			}
		}
		// Rows from before schema 2 hold an old default for org.
		if needFull && s.Schema < 2 {
			return false
		}
		u, err := url.Parse(rawURL)
		if err != nil || u.Hostname() == "" {
			return false
		}
		host := strings.ToLower(u.Hostname())
		// Browsers may hide a leading "www.".
		hosts := []string{host, "www." + host}
		for _, rule := range s.Sites {
			if rule.Rule == "allow" {
				continue
			}
			blocked := hostOf(rule.Origin)
			if rule.Rule != "block" || blocked == "" {
				return false
			}
			for _, h := range hosts {
				if h == blocked || strings.HasSuffix(h, "."+blocked) {
					return false
				}
			}
		}
		return true
	}
}

// hostOf is the host of a stored origin, "" when it cannot be compared.
func hostOf(origin string) string {
	o := strings.ToLower(origin)
	if !strings.Contains(o, "://") {
		o = "https://" + o
	}
	u, err := url.Parse(strings.Replace(o, "://*.", "://", 1))
	if err != nil {
		return ""
	}
	h := strings.TrimSuffix(u.Hostname(), ".")
	for _, r := range h {
		if r > 127 {
			return ""
		}
	}
	return h
}

func load(path string) (stored, bool) {
	var s stored
	if _, err := os.Stat(path); err != nil {
		return s, false
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}).String())
	if err != nil {
		return s, false
	}
	defer db.Close()
	var raw string
	if db.QueryRow(`SELECT config_data FROM configs WHERE name = ?`, setting).Scan(&raw) != nil {
		return s, false
	}
	return s, json.Unmarshal([]byte(raw), &s) == nil
}
