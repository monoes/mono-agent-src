package opgate

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// ConfigName is the reserved configs-table row holding the JSON array of
// disabled gate names. Absent or empty means all gates are guarded (ON).
const ConfigName = "opgate.disabled"

// Gate describes one individually toggleable operator gate.
type Gate struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// registry is the canonical, sorted list of all named operator gates.
// Every opgate call site outside gate-config itself checks one of these names.
var registry = []Gate{
	{Name: "account", Description: "monoes.me account login and logout"},
	{Name: "agent", Description: "AI agent runtime installation, purposes, and mode"},
	{Name: "api", Description: "HTTP API configuration and API key management"},
	{Name: "automation", Description: "Automation packages and browser recording"},
	{Name: "browser", Description: "Browser permissions, allowlists, extension pairing, and launch"},
	{Name: "coder", Description: "Coder mode, sessions, mission authority, and pursuit controls"},
	{Name: "daemon", Description: "Background daemon install, uninstall, and restart"},
	{Name: "db", Description: "Database backup pruning"},
	{Name: "doctor", Description: "Doctor fixes, previews, and guided setup"},
	{Name: "doomsday", Description: "Open-ended (doomsday) mode start, stop, finish, and rubric"},
	{Name: "hil", Description: "Human-in-the-loop approvals, pending list, and publication claims"},
	{Name: "jev", Description: "Jev decision provider configuration and keys"},
	{Name: "library", Description: "monoes.me library login and package install"},
	{Name: "login", Description: "Third-party platform logins"},
	{Name: "nodejs", Description: "Managed Node.js runtime removal"},
	{Name: "org", Description: "Organization approvals, autonomy, grants, proposals, and roles"},
	{Name: "orgsign", Description: "Organization file signing"},
	{Name: "people", Description: "People consent, suppression, dedupe, import, drafts, and review"},
	{Name: "profile", Description: "Profile edits, folder, and document removal"},
	{Name: "release", Description: "Release signing key generation"},
	{Name: "reveal", Description: "Revealing sensitive values in CLI output"},
	{Name: "summary", Description: "Summary execution details"},
	{Name: "tasks", Description: "Task session guards"},
	{Name: "update", Description: "CLI and desktop app self-update"},
	{Name: "vault", Description: "Secret vault access, reserved secrets, updates, and keyring rebind"},
	{Name: "workflows", Description: "Workflow import, management, execution, cancellation, and node runs"},
}

var knownGates = func() map[string]bool {
	m := make(map[string]bool, len(registry))
	for _, g := range registry {
		m[g.Name] = true
	}
	return m
}()

var (
	disabledMu       sync.RWMutex
	disabledProvider func() map[string]bool
)

// Gates returns a copy of all registered named operator gates, sorted by name.
func Gates() []Gate {
	out := make([]Gate, len(registry))
	copy(out, registry)
	return out
}

// Known reports whether name is a registered operator gate name.
func Known(name string) bool {
	return knownGates[name]
}

// IsDisabled reports whether the named gate has been explicitly disabled by the operator.
// Unknown gate names always return false (fail closed).
func IsDisabled(name string) bool {
	if !knownGates[name] {
		return false
	}
	disabledMu.RLock()
	fn := disabledProvider
	disabledMu.RUnlock()
	if fn == nil {
		return false
	}
	m := fn()
	return m != nil && m[name]
}

// RefusalFor returns "" if the named gate is disabled by the operator, otherwise Refusal().
// Unknown gate names fail closed and evaluate Refusal().
func RefusalFor(name string) string {
	if IsDisabled(name) {
		return ""
	}
	return Refusal()
}

// RecoveryRefusalFor returns "" if the named gate is disabled by the operator, otherwise RecoveryRefusal().
// Unknown gate names fail closed and evaluate RecoveryRefusal().
func RecoveryRefusalFor(name string) string {
	if IsDisabled(name) {
		return ""
	}
	return RecoveryRefusal()
}

// RecoveryCheckFor returns ("", nil) if the named gate is disabled by the operator, otherwise RecoveryCheck().
// Unknown gate names fail closed and evaluate RecoveryCheck().
func RecoveryCheckFor(name string) (string, error) {
	if IsDisabled(name) {
		return "", nil
	}
	return RecoveryCheck()
}

// RefusalFunc returns a func() string bound to RefusalFor(name).
func RefusalFunc(name string) func() string { return func() string { return RefusalFor(name) } }

// RecoveryRefusalFunc returns a func() string bound to RecoveryRefusalFor(name).
func RecoveryRefusalFunc(name string) func() string {
	return func() string { return RecoveryRefusalFor(name) }
}

// RecoveryCheckFunc returns a func() (string, error) bound to RecoveryCheckFor(name).
func RecoveryCheckFunc(name string) func() (string, error) {
	return func() (string, error) { return RecoveryCheckFor(name) }
}

// RegisterDisabledProvider installs the provider that returns the currently disabled gate names.
// Only package main (cmd/monoagentcli or wails-app) may call it.
func RegisterDisabledProvider(f func() map[string]bool) {
	pc, _, _, ok := runtime.Caller(1)
	if fn := runtime.FuncForPC(pc); !ok || fn == nil || !(strings.HasPrefix(fn.Name(), "main.") || strings.HasPrefix(fn.Name(), "github.com/monoes/mono-agent/cmd/monoagentcli.")) {
		panic("opgate.RegisterDisabledProvider may only be called from package main or cmd/monoagentcli")
	}
	disabledMu.Lock()
	disabledProvider = f
	disabledMu.Unlock()
}

// SetDisabledForTest replaces the disabled-gates provider for the duration of the test.
// It panics outside a test binary.
func SetDisabledForTest(t testing.TB, names ...string) {
	t.Helper()
	if !testing.Testing() {
		panic("opgate.SetDisabledForTest is a test seam and may only be used from a test binary")
	}
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	disabledMu.Lock()
	prev := disabledProvider
	disabledProvider = func() map[string]bool { return m }
	disabledMu.Unlock()
	t.Cleanup(func() {
		disabledMu.Lock()
		disabledProvider = prev
		disabledMu.Unlock()
	})
}

// ParseDisabled parses a JSON array of disabled gate names from the configs table.
// Unknown names are ignored; empty or invalid JSON fails closed (returns empty map).
func ParseDisabled(raw string) map[string]bool {
	out := map[string]bool{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return out
	}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if knownGates[n] {
			out[n] = true
		}
	}
	return out
}

// FormatDisabled encodes the known disabled gate names as a sorted JSON array.
func FormatDisabled(disabled map[string]bool) string {
	names := make([]string, 0, len(disabled))
	for n, off := range disabled {
		if off && knownGates[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	b, _ := json.Marshal(names)
	return string(b)
}

// LoadDisabledFromDB reads the disabled gate set from the configs table.
// An absent row returns an empty map (all gates enabled).
func LoadDisabledFromDB(db *sql.DB) (map[string]bool, error) {
	var raw string
	err := db.QueryRow(`SELECT config_data FROM configs WHERE name = ?`, ConfigName).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", ConfigName, err)
	}
	return ParseDisabled(raw), nil
}

// SaveDisabledToDB persists the disabled gate set to the configs table.
func SaveDisabledToDB(db *sql.DB, disabled map[string]bool) error {
	val := FormatDisabled(disabled)
	_, err := db.Exec(`INSERT INTO configs (name, config_data, created_at, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(name) DO UPDATE SET config_data = excluded.config_data, updated_at = excluded.updated_at`,
		ConfigName, val)
	if err != nil {
		return fmt.Errorf("saving %s: %w", ConfigName, err)
	}
	return nil
}
