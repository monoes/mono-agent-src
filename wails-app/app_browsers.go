package main

// Settings → Browsers: which browser each profile's automations run in. Any
// number of profiles may share a browser. Everything shells out to
// `monoagentcli extension browsers|assign|bind|unbind`; the binding itself is
// stored in each browser's extension.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// BrowserRow mirrors one row of `extension browsers --json`.
type BrowserRow struct {
	Instance string `json:"instance"`
	Label    string `json:"label"`
	// ProfileID/ProfileName are the first profile, for older CLIs.
	ProfileID   string `json:"profile_id"`
	ProfileName string `json:"profile_name"`
	// ProfileIDs/ProfileNames are every profile this browser runs.
	ProfileIDs   []string `json:"profile_ids"`
	ProfileNames []string `json:"profile_names"`
	Legacy       bool     `json:"legacy"`
	Conflict     bool     `json:"conflict"`
	Version      string   `json:"version"`
	ConnectedAt  string   `json:"connected_at"`
	// PairedID is the browser's own pairing record (app_browsers_access.go),
	// or "" when it has none, and then the three fields below say nothing.
	PairedID        string   `json:"paired_id"`
	Restricted      bool     `json:"restricted"`
	AllowedProfiles []string `json:"allowed_profiles"`
	// Any: the browser may run every profile (not Restricted).
	Any bool `json:"any"`
}

// AssignReport mirrors `extension assign --json`.
type AssignReport struct {
	ProfileID string       `json:"profile_id"`
	Instance  string       `json:"instance"`
	Changed   []BrowserRow `json:"changed"`
}

// BrowsersReport mirrors `extension browsers --json`, plus the pairings of
// `extension browsers list --json`.
type BrowsersReport struct {
	Running  bool         `json:"running"`
	Hint     string       `json:"hint"`
	Browsers []BrowserRow `json:"browsers"`
	// Paired is every paired browser, connected or not. PairedError says why
	// it could not be read; the connected browsers are listed all the same.
	Paired      []PairedBrowserRow `json:"paired"`
	PairedError string             `json:"paired_error"`
}

// GetBrowsers lists the browsers attached to the bridge, each with what its
// pairing lets it run, and every paired browser.
func (a *App) GetBrowsers() (*BrowsersReport, error) {
	if err := a.signedOut(); err != nil {
		return nil, err
	}
	var r BrowsersReport
	if err := a.cliJSON(profileCLITimeout, &r, "extension", "browsers"); err != nil {
		return nil, err
	}
	if r.Browsers == nil {
		r.Browsers = []BrowserRow{}
	}
	var paired pairedReport
	if err := a.cliJSON(profileCLITimeout, &paired, "extension", "browsers", "list"); err != nil {
		r.PairedError = err.Error()
	}
	r.Paired = pairedRows(paired.Paired)
	for i := range r.Browsers {
		r.Browsers[i].setAccess(r.Paired)
	}
	return &r, nil
}

// assignCLITimeout bounds `extension assign`: it lists the browsers, asks
// each browser whose profiles change to store them (at most 10 seconds each,
// extension.SetBinding), and lists them again. A variable so tests can
// shorten it.
var assignCLITimeout = 60 * time.Second

// AssignBrowser makes instance the only browser profileID runs in; an empty
// instance removes the profile from every browser (the default browser
// runs it again). Other profiles in that browser are left alone. The person
// choosing the browser here is the operator, so a paired browser that may not
// run profileID yet is allowed to first (allowForAssign). The logic lives in
// `extension assign`; everything together is stopped after assignCLITimeout.
func (a *App) AssignBrowser(profileID, instance string) (*AssignReport, error) {
	if err := a.signedOut(); err != nil {
		return nil, err
	}
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("no profile given")
	}
	instance = strings.TrimSpace(instance)
	if strings.HasPrefix(profileID, "-") || strings.HasPrefix(instance, "-") {
		return nil, errors.New("invalid profile or browser")
	}
	args := []string{"extension", "assign", profileID}
	if instance != "" {
		args = append(args, instance)
	}
	fullArgs, err := a.scopedArgs(args...)
	if err != nil {
		return nil, err
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, assignCLITimeout)
	defer cancel()
	var r AssignReport
	if instance != "" {
		err = a.allowForAssign(ctx, profileID, instance)
	}
	if err == nil {
		err = a.runCLIArgsCtx(ctx, "", &r, fullArgs)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("assigning the browser did not finish within %s and was stopped: check that the browser is open with the MonoAgent Bridge extension and that the bridge is running, then look at Settings → Browsers before trying again (a browser may already have changed)", assignCLITimeout)
		}
		return nil, err
	}
	if r.Changed == nil {
		r.Changed = []BrowserRow{}
	}
	return &r, nil
}

// GetExtensionStatus returns `monoagentcli extension status --json`
// verbatim: whether a bridge is running, whether the extension is attached,
// and whether this client's pairing token is accepted (clientPairing). The
// dashboard reads it so "connected" means usable, not just "port open".
func (a *App) GetExtensionStatus() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.rawCLI(profileCLITimeout, "extension", "status")
}

// PairExtension returns `monoagentcli extension pair --open --json`
// verbatim: it opens the running bridge's one-time pairing page and says
// whether it did, or what to do instead ({opened, url, fallback, hint,
// error}; never the token itself).
func (a *App) PairExtension() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.rawCLI(profileCLITimeout, "extension", "pair", "--open")
}
