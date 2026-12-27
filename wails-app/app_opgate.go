package main

import (
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// The per-name operator gate toggles (Settings -> "Operator gates").
// Like app_sandbox.go this shells out to `monoagentcli config opgate ... --json`
// and returns its stdout. Toggling any gate is unconditionally operator-only:
// both the desktop binding and the CLI check unconditional opgate.Refusal().

// installOpGateProvider wires opgate's disabled-gates provider in the Wails
// process so wails-app's own opgate.RefusalFor(...) checks honor persisted
// toggles with a 1s TTL cache.
func (a *App) installOpGateProvider() {
	var mu sync.Mutex
	var cached map[string]bool
	var at time.Time
	opgate.RegisterDisabledProvider(func() map[string]bool {
		mu.Lock()
		defer mu.Unlock()
		if !at.IsZero() && time.Since(at) < time.Second {
			return cached
		}
		if a.db != nil {
			if m, err := opgate.LoadDisabledFromDB(a.db); err == nil {
				cached = m
			}
		}
		at = time.Now()
		return cached
	})
}

// OpGateList returns `config opgate list --json`: every named operator gate
// with its description, enabled state, and the list of disabled gate names.
func (a *App) OpGateList() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.jsonResult("config", "opgate", "list")
}

// OpGateSet enables or disables a single named operator gate (unconditionally
// operator-only) and returns the updated gate list JSON.
func (a *App) OpGateSet(name string, enabled bool) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.Refusal(); why != "" {
		return taskRefusal("only the operator can change operator gates: " + why + " (operator_only)")
	}
	verb := "disable"
	if enabled {
		verb = "enable"
	}
	return a.jsonResult("config", "opgate", verb, name)
}
