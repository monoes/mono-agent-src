package browserctl

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Browser permissions (plan C8): a level per kind of agent, and per-site
// allow/block rules for all kinds, set by the user in Settings or with
// `browser permissions`. A human terminal is never restricted.

// PermissionsSetting is the configs-table row holding the permissions.
const PermissionsSetting = "browser_agent_permissions"

// Kinds of agent.
const (
	KindCoder = "coder" // coder chats and their dynorg workers
	KindApply = "apply" // the coder task that fills a job application (internal/applyfill)
	KindOrg   = "org"   // monomind org roles, org triggers
	KindChat  = "chat"  // the in-app chat and the workflow runs it starts
	KindOther = "other" // any other agent shell (Claude Code, Codex, … in a terminal)
)

// Kinds lists every kind, in the order the GUI shows them.
var Kinds = []string{KindCoder, KindApply, KindOrg, KindChat, KindOther}

// Levels, most to least access.
const (
	LevelFullNoApprovals = "full-no-approvals"
	LevelFull            = "full"
	LevelDev             = "dev"
	LevelAsk             = "ask"
	LevelOff             = "off"
)

// LevelInfo is one level as Settings shows it.
type LevelInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Catalog lists the levels with the label and one-line description the
// GUI shows verbatim.
func Catalog() []LevelInfo {
	return []LevelInfo{
		{LevelFullNoApprovals, "Full access, no approvals", "Any site; form submits go through without asking you, and scripts run on any page, where they can read that site's cookies and storage."},
		{LevelFull, "Full access", "Any site; a form submit on a real site waits for your approval."},
		{LevelDev, "Dev pages + allowed sites", "Localhost and dev pages, plus sites you allow; submits on real sites wait for your approval."},
		{LevelAsk, "Ask for new sites", "Like dev pages + allowed sites, but a new site asks you first instead of being refused."},
		{LevelOff, "Off", "This kind of agent can't use the browser."},
	}
}

// KindLabel is a kind's name in Settings and in messages.
func KindLabel(kind string) string {
	switch kind {
	case KindCoder:
		return "Coder chats"
	case KindApply:
		return "Application fill (coder task)"
	case KindOrg:
		return "Org roles"
	case KindChat:
		return "In-app chat"
	case KindOther:
		return "Other agents (terminal sessions)"
	}
	return kind
}

// DefaultLevels are the levels of kinds the user did not set: dev pages
// for every agent shell, as shipped in v0.141.0; the in-app chat keeps any
// site behind submit approvals, as it had.
//
// apply starts stricter, at ask, and can never be full-no-approvals: the
// submit of an application on a real site always waits for a person
// (levelAllowed).
var DefaultLevels = map[string]string{KindCoder: LevelDev, KindApply: LevelAsk, KindOrg: LevelDev, KindChat: LevelFull, KindOther: LevelDev}

// Presets set every kind's level at once (the onboarding's one-click
// choice); site rules are left as they are.
const (
	PresetAsk  = "ask"  // every kind full: a submit on a real site waits for approval
	PresetFree = "free" // every kind full-no-approvals, but apply, which can't be: full
	PresetOff  = "off"  // no agent uses the browser
)

// PresetLevels is the level of every kind under preset.
func PresetLevels(preset string) (map[string]string, error) {
	level := map[string]string{PresetAsk: LevelFull, PresetFree: LevelFullNoApprovals, PresetOff: LevelOff}[preset]
	if level == "" {
		return nil, fmt.Errorf("%q is not a preset: %s, %s or %s", preset, PresetAsk, PresetFree, PresetOff)
	}
	levels := map[string]string{}
	for _, k := range Kinds {
		levels[k] = level
		if !levelAllowed(k, level) {
			levels[k] = LevelFull
		}
	}
	return levels, nil
}

// ApplyPreset sets every kind to preset's level in one UpdatePermissions
// write and returns what it stored.
func ApplyPreset(db *sql.DB, preset string) (Permissions, error) {
	levels, err := PresetLevels(preset)
	if err != nil {
		return Permissions{}, err
	}
	return UpdatePermissions(db, func(p *Permissions) error {
		for k, l := range levels {
			if err := p.SetLevel(k, l); err != nil {
				return err
			}
		}
		return nil
	})
}

// Site rules.
const (
	RuleAllow = "allow"
	RuleBlock = "block"
)

// SiteRule is one site's rule; Origin is in its canonical stored form
// (scheme://host[:port] or *.host, and for a block also a bare host). An
// allow admits exactly that origin (*.host: the host and its subdomains);
// a block covers the host and its subdomains on every scheme and port.
type SiteRule struct {
	Origin string `json:"origin"`
	Rule   string `json:"rule"`
}

// Permissions is the stored setting.
type Permissions struct {
	Levels map[string]string `json:"levels"`
	Sites  []SiteRule        `json:"sites"`
}

// DefaultPermissions has every kind at its default level and no site rules.
func DefaultPermissions() Permissions {
	p := Permissions{Levels: map[string]string{}, Sites: []SiteRule{}}
	for k, v := range DefaultLevels {
		p.Levels[k] = v
	}
	return p
}

func validLevel(level string) bool {
	for _, l := range Catalog() {
		if l.ID == level {
			return true
		}
	}
	return false
}

// levelAllowed reports whether kind may be set to level: apply never gets
// full-no-approvals, whoever asks.
func levelAllowed(kind, level string) bool {
	return !(kind == KindApply && level == LevelFullNoApprovals)
}

func validKind(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// Level is kind's level.
func (p Permissions) Level(kind string) string {
	if l, ok := p.Levels[kind]; ok && levelAllowed(kind, l) {
		return l
	}
	return DefaultLevels[kind]
}

// SetLevel sets kind's level.
func (p *Permissions) SetLevel(kind, level string) error {
	if !validKind(kind) {
		return fmt.Errorf("%q is not a kind of agent: %s", kind, strings.Join(Kinds, ", "))
	}
	if !validLevel(level) {
		ids := []string{}
		for _, l := range Catalog() {
			ids = append(ids, l.ID)
		}
		return fmt.Errorf("%q is not a level: %s", level, strings.Join(ids, ", "))
	}
	if p.Levels == nil {
		p.Levels = map[string]string{}
	}
	if !levelAllowed(kind, level) {
		return fmt.Errorf("%s can never be %s: a submit on a real site always waits for a person", kind, level)
	}
	p.Levels[kind] = level
	return nil
}

// SetSite sets origin's rule (allow or block), or with "clear" removes it,
// and returns the origin as stored (canonical). found reports whether it
// had a rule.
func (p *Permissions) SetSite(origin, rule string) (stored string, found bool, err error) {
	if rule != RuleAllow && rule != RuleBlock && rule != "clear" {
		return "", false, fmt.Errorf("a site rule is allow, block or clear, not %q", rule)
	}
	o, err := normalizeSiteEntry(origin, rule)
	if err != nil {
		return "", false, err
	}
	kept := []SiteRule{}
	for _, s := range p.Sites {
		if s.Origin == o {
			found = true
			continue
		}
		kept = append(kept, s)
	}
	if rule != "clear" {
		kept = append(kept, SiteRule{Origin: o, Rule: rule})
	}
	p.Sites = kept
	return o, found, nil
}

// Rule is origin's stored rule ("" for none).
func (p Permissions) Rule(origin string) string {
	o, err := normalizeSiteEntry(origin, RuleBlock)
	if err != nil {
		return ""
	}
	for _, s := range p.Sites {
		if s.Origin == o {
			return s.Rule
		}
	}
	return ""
}

// Sited lists the origins with rule (allow or block).
func (p Permissions) Sited(rule string) []string {
	out := []string{}
	for _, s := range p.Sites {
		if s.Rule == rule {
			out = append(out, s.Origin)
		}
	}
	return out
}

// Blocked reports whether a block rule covers rawURL's host (an origin
// works too).
func (p Permissions) Blocked(rawURL string) bool {
	var be *SiteBlockedError
	return errors.As(Policy{Agent: true, Level: LevelFullNoApprovals, Blocklist: p.Sited(RuleBlock)}.Check(rawURL), &be)
}

// StricterKind is whichever of kinds a and b has the stricter level in p
// (a when they have the same one), for a caller that could be either.
func (p Permissions) StricterKind(a, b string) string {
	if strictness[p.Level(b)] > strictness[p.Level(a)] {
		return b
	}
	return a
}

// PolicyFor is the policy for an agent of kind ("" is a human terminal:
// unrestricted).
func (p Permissions) PolicyFor(kind string) Policy {
	return p.PolicyForCaller(Caller{Kind: kind})
}

// PolicyForCaller is the policy for c, at LevelOf(c).
func (p Permissions) PolicyForCaller(c Caller) Policy {
	if c.Kind == "" {
		return Policy{}
	}
	return Policy{Agent: true, Kind: c.Kind, Declared: c.Declared, Level: p.LevelOf(c), Allowlist: p.Sited(RuleAllow), Blocklist: p.Sited(RuleBlock)}
}
