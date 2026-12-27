package main

// Settings → Browsers: which profiles each paired browser may run. Shells out
// to `monoagentcli extension browsers list|allow|revoke`. Those commands stay
// operator-only in the CLI; these bindings are reachable only from the window,
// where the person clicking is the operator.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/extension"
)

// minBindExtension is the first extension that can hold a profile binding.
const minBindExtension = "1.5.0"

// PairedBrowserRow is one row of `extension browsers list --json`.
type PairedBrowserRow struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Instance string `json:"instance"`
	PairedAt string `json:"paired_at"`
	// Restricted browsers may run only AllowedProfiles; Any is the opposite.
	Restricted      bool     `json:"restricted"`
	AllowedProfiles []string `json:"allowed_profiles"`
	Any             bool     `json:"any"`
}

type pairedReport struct {
	Paired []PairedBrowserRow `json:"paired"`
}

// pairedRows fills what the CLI leaves out: Any, and a non-nil list for JS.
func pairedRows(in []PairedBrowserRow) []PairedBrowserRow {
	out := make([]PairedBrowserRow, 0, len(in))
	for _, p := range in {
		p.Any = !p.Restricted
		if p.AllowedProfiles == nil {
			p.AllowedProfiles = []string{}
		}
		out = append(out, p)
	}
	return out
}

// pairedFor is the pairing that holds instance, if any.
func pairedFor(paired []PairedBrowserRow, instance string) (PairedBrowserRow, bool) {
	i := slices.IndexFunc(paired, func(p PairedBrowserRow) bool { return instance != "" && p.Instance == instance })
	if i < 0 {
		return PairedBrowserRow{}, false
	}
	return paired[i], true
}

func (b *BrowserRow) setAccess(paired []PairedBrowserRow) {
	b.AllowedProfiles = []string{}
	if p, ok := pairedFor(paired, b.Instance); ok {
		b.PairedID, b.Restricted, b.AllowedProfiles, b.Any = p.ID, p.Restricted, p.AllowedProfiles, p.Any
	}
}

// AllowBrowserProfiles sets which profiles a paired browser may run: exactly
// profiles, or every profile with anyProfile. No profiles and no anyProfile
// means none.
func (a *App) AllowBrowserProfiles(pairedID string, profiles []string, anyProfile bool) (*PairedBrowserRow, error) {
	if err := a.signedOut(); err != nil {
		return nil, err
	}
	return a.allowBrowserProfiles(a.parentCtx(), pairedID, profiles, anyProfile)
}

func (a *App) allowBrowserProfiles(ctx context.Context, pairedID string, profiles []string, anyProfile bool) (*PairedBrowserRow, error) {
	pairedID, err := checkPairedID(pairedID)
	if err != nil {
		return nil, err
	}
	args := []string{"extension", "browsers", "allow", pairedID}
	if anyProfile {
		if len(profiles) > 0 {
			return nil, errors.New("choose either any profile or specific profiles, not both")
		}
		args = append(args, "--any")
	}
	for _, p := range profiles {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "-") {
			return nil, errors.New("invalid profile")
		}
		args = append(args, p)
	}
	full, err := a.scopedArgs(args...)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, profileCLITimeout)
	defer cancel()
	var r struct {
		Browser PairedBrowserRow `json:"browser"`
	}
	if err := a.runCLIArgsCtx(ctx, "", &r, full); err != nil {
		return nil, err
	}
	return &pairedRows([]PairedBrowserRow{r.Browser})[0], nil
}

// RevokeBrowser cuts a paired browser off: its token stops working and it has
// to pair again.
func (a *App) RevokeBrowser(pairedID string) error {
	if err := a.signedOut(); err != nil {
		return err
	}
	pairedID, err := checkPairedID(pairedID)
	if err != nil {
		return err
	}
	var r struct{}
	return a.cliJSON(profileCLITimeout, &r, "extension", "browsers", "revoke", pairedID)
}

func checkPairedID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.HasPrefix(id, "-") {
		return "", errors.New("invalid paired browser")
	}
	return id, nil
}

// allowForAssign lets the paired browser behind instance run profileID, on top
// of what it may run already, before `extension assign` binds it. A browser
// that is unrestricted or has no pairing record needs nothing. A lookup that
// fails is not an error here: assign then reports the real problem itself.
func (a *App) allowForAssign(ctx context.Context, profileID, instance string) error {
	read := func(result any, args ...string) bool {
		full, err := a.scopedArgs(args...)
		return err == nil && a.runCLIArgsCtx(ctx, "", result, full) == nil
	}
	var connected BrowsersReport
	if read(&connected, "extension", "browsers") {
		for _, b := range connected.Browsers {
			if b.Instance == instance && (b.Legacy || (b.Version != "" && extension.VersionOlder(b.Version, minBindExtension))) {
				return fmt.Errorf("this browser's MonoAgent Bridge extension is too old to be assigned a profile (it needs %s or later): update it, click Reload on the browser's extensions page, then try again", minBindExtension)
			}
		}
	}
	var list pairedReport
	if !read(&list, "extension", "browsers", "list") {
		return nil
	}
	p, ok := pairedFor(list.Paired, instance)
	if !ok || !p.Restricted || slices.Contains(p.AllowedProfiles, profileID) {
		return nil
	}
	allowed := append(a.existingProfiles(p.AllowedProfiles), profileID)
	if _, err := a.allowBrowserProfiles(ctx, p.ID, allowed, false); err != nil {
		return fmt.Errorf("allowing this browser to run the profile: %w", err)
	}
	return nil
}

// existingProfiles is ids without the profiles deleted since they were
// allowed: `browsers allow` refuses the whole list over one unknown id. When
// the profiles cannot be read, ids is returned whole.
func (a *App) existingProfiles(ids []string) []string {
	out := slices.Clone(ids)
	if len(ids) == 0 {
		return out
	}
	profiles, err := a.GetProfiles()
	if err != nil {
		return out
	}
	return slices.DeleteFunc(out, func(id string) bool {
		return !slices.ContainsFunc(profiles, func(p ProfileInfo) bool { return p.ID == id })
	})
}
