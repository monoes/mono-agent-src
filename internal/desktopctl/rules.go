package desktopctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Access levels of a listed app.
const (
	AccessNone = ""
	AccessLook = "look"
	AccessUse  = "use"
	// AccessFull is use without the one-time approvals. Only the rules file
	// gives it.
	AccessFull = "full"
	// everyApp as a rule's name stands for all apps; only with full.
	everyApp = "*"
)

// AppRule lets agents look at or use one app.
type AppRule struct {
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
	Access   string `json:"access"`
}

// Matches compares with what the driver observed, never with an agent's word.
func (r AppRule) Matches(a App) bool {
	if r.BundleID != "" {
		return r.BundleID == a.BundleID
	}
	return r.Name != "" && strings.EqualFold(r.Name, a.Name)
}

// Rules is the admin-owned standing rules file.
type Rules struct {
	Version             int       `json:"version"`
	Apps                []AppRule `json:"apps"`
	MaxActionsPerMinute int       `json:"max_actions_per_minute,omitempty"`
}

// Access of the first rule that matches; full counts as use.
func (r Rules) Access(a App) string {
	if got := r.listed(a); got != AccessFull {
		return got
	}
	return AccessUse
}

// Full reports that the app is listed as never asking.
func (r Rules) Full(a App) bool { return r.listed(a) == AccessFull }

// Everything reports that the user listed every app as never asking.
func (r Rules) Everything() bool {
	for _, rule := range r.Apps {
		if rule.Name == everyApp && rule.Access == AccessFull {
			return true
		}
	}
	return false
}

// listed prefers a rule naming the app, so that one can narrow "*".
func (r Rules) listed(a App) string {
	for _, rule := range r.Apps {
		if rule.Matches(a) {
			return rule.Access
		}
	}
	if r.Everything() {
		return AccessFull
	}
	return AccessNone
}

// LoadRules reads path. owner is the uid that must own it (0 in production).
// A missing, broken or writable-by-others file gives an error and no rules:
// then nothing is allowed by rule.
func LoadRules(path string, owner int) (Rules, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Rules{}, err
	}
	if !fi.Mode().IsRegular() {
		return Rules{}, errors.New("the rules file is not a regular file")
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return Rules{}, errors.New("the rules file is writable by others than its owner")
	}
	if !ownedBy(fi, owner) {
		return Rules{}, fmt.Errorf("the rules file is not owned by uid %d", owner)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Rules{}, err
	}
	return ParseRules(b)
}

// ParseRules decodes strictly: an unknown field, version or access fails.
func ParseRules(b []byte) (Rules, error) {
	var r Rules
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return Rules{}, fmt.Errorf("rules file: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return Rules{}, errors.New("rules file: text after the JSON document")
	}
	if r.Version != 1 {
		return Rules{}, fmt.Errorf("rules file: unsupported version %d", r.Version)
	}
	for _, a := range r.Apps {
		if a.Name == everyApp && a.Access != AccessFull {
			return Rules{}, fmt.Errorf("rules file: %q takes only %q access", everyApp, AccessFull)
		}
		if (a.Name == "" && a.BundleID == "") || (a.Access != AccessLook && a.Access != AccessUse && a.Access != AccessFull) {
			return Rules{}, fmt.Errorf("rules file: bad app entry %q (access %q)", a.Name, a.Access)
		}
	}
	return r, nil
}
