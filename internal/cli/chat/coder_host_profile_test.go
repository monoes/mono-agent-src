package chat

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const openRunOf = `INSERT INTO profiles (id, name) VALUES ('%[1]s','P'); INSERT INTO doomsday_runs (profile, generation, charter_id, state, mac) VALUES ('%[1]s', 1, 'c1', 'running', x'01')`

// foreignHostFixture is a running, current host (it holds the lock and publishes the run-gate marker) that recorded profile as the
// one it governs; stopped counts the stops of the restart.
func foreignHostFixture(t *testing.T, profile string) (*Deps, *int) {
	t.Helper()
	cfg, stopped := staleHostFixture(t)
	raw, _ := json.Marshal(hostInfo{PID: os.Getpid(), Stamp: stampOf(os.Getpid()), Instance: "host-p", RunGate: runGateVersion, Profile: profile})
	if err := os.WriteFile(filepath.Join(hostDir(cfg), hostInfoFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg, stopped
}

// #1878: a running host that governs another profile's runs is named, with the command that stops it; the host of this profile,
// a start that names no profile, a host that recorded none (built before) and the file of a host that is gone are not.
func TestForeignHostReasonNamesAHostOfAnotherProfile(t *testing.T) {
	cfg, _ := foreignHostFixture(t, "p-other")
	why := ForeignHostReason(cfg.DBPath(), "default", StaleThenStart)
	for _, want := range []string{"governs the open-ended runs of profile p-other, not of profile default", "coder host stop", StaleThenStart} {
		if !strings.Contains(why, want) {
			t.Fatalf("the reason %q lacks %q", why, want)
		}
	}
	if why := ForeignHostReason(cfg.DBPath(), "p-other", StaleThenStart); why != "" {
		t.Fatalf("the host's own profile: %q", why)
	}
	if why := ForeignHostReason(cfg.DBPath(), "", StaleThenStart); why != "" {
		t.Fatalf("no profile named: %q", why)
	}
	for name, info := range map[string]hostInfo{
		"no profile recorded": {PID: os.Getpid(), Stamp: stampOf(os.Getpid()), Instance: "host-p", RunGate: runGateVersion},
		"a host that is gone": {PID: os.Getpid(), Stamp: "123", Instance: "host-p", RunGate: runGateVersion, Profile: "p-other"},
	} {
		raw, _ := json.Marshal(info)
		if err := os.WriteFile(filepath.Join(hostDir(cfg), hostInfoFile), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if why := ForeignHostReason(cfg.DBPath(), "default", StaleThenStart); why != "" {
			t.Fatalf("%s: %q", name, why)
		}
	}
}

// #1878: `doomsday start` restarts an idle host of another profile, as it does a stale one, leaves the host of its own profile alone,
// and refuses with the reason when something depends on the other host. Revert proof: without the profile check in
// EnsureCurrentHostForStart the first check is red.
func TestEnsureCurrentHostForStartRestartsAnIdleHostOfAnotherProfile(t *testing.T) {
	cfg, stopped := foreignHostFixture(t, "p-other")
	if err := EnsureCurrentHostForStart(cfg); err != nil || *stopped != 1 {
		t.Fatalf("an idle host of another profile: err=%v stops=%d", err, *stopped)
	}

	cfg, stopped = foreignHostFixture(t, "default")
	if err := EnsureCurrentHostForStart(cfg); err != nil || *stopped != 0 {
		t.Fatalf("the host of the start's own profile: err=%v stops=%d", err, *stopped)
	}

	cfg, stopped = foreignHostFixture(t, "p-other")
	execOn(t, cfg, strings.ReplaceAll(openRunOf, "%[1]s", "p-other"))
	err := EnsureCurrentHostForStart(cfg)
	if err == nil || *stopped != 0 {
		t.Fatalf("a busy host of another profile: err=%v stops=%d", err, *stopped)
	}
	for _, want := range []string{"governs the open-ended runs of profile p-other", "was not restarted automatically because an open-ended run is open"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal lacks %q: %v", want, err)
		}
	}
}

// The host records the profile it governs as an id, resolved as the open-ended gate resolves its --profile; a flag that names no
// one profile records none.
func TestTheHostRecordsTheProfileItGovernsByID(t *testing.T) {
	cfg := testDeps(&testConfig{DBPath: filepath.Join(t.TempDir(), "x.db"), ProfileID: "Work"})
	cfg.ResolveProfileID = func(_ *sql.DB, s string) (string, error) {
		if s == "Work" {
			return "p-work", nil
		}
		return "", errors.New("no such profile")
	}
	if got := hostProfile(cfg, nil); got != "p-work" {
		t.Fatalf("hostProfile = %q, want p-work", got)
	}
	cfg.ProfileID = func() string { return "nobody" }
	if got := hostProfile(cfg, nil); got != "" {
		t.Fatalf("an unresolved profile was recorded: %q", got)
	}
}

// #1861: where a run's turns run in a process group the host makes (macOS), `coder host restart` is refused while an open-ended run
// is open, names the stop command and stops nothing; with no run open, or where a new host can take the turns over, it goes on.
// Revert proof: without restartWouldStopARun the restart stops the host and starts a new one.
func TestHostRestartIsRefusedWhileARunInAProcessGroupIsOpen(t *testing.T) {
	raw, _ := json.Marshal(testInfo)
	dbPath := hostWithInfo(t, string(raw))
	cfg := testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true})
	oldNeeds, oldStamp, oldStop, oldStart := unitNeedsHost, stampOf, stopHost, startHostProcess
	t.Cleanup(func() { unitNeedsHost, stampOf, stopHost, startHostProcess = oldNeeds, oldStamp, oldStop, oldStart })
	unitNeedsHost, stampOf = func() bool { return true }, func(int) string { return testInfo.Stamp }
	stops, starts := 0, 0
	stopHost = func(*Deps, hostInfo) (string, error) { stops++; return "", nil }
	startHostProcess = func(*Deps) error { starts++; return nil }

	if why := restartWouldStopARun(cfg); why != "" {
		t.Fatalf("no run open: %q", why)
	}
	execOn(t, cfg, strings.ReplaceAll(openRunOf, "%[1]s", "p1"))
	cmd := newCoderHostCmd(cfg)
	cmd.SetArgs([]string{"restart"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetOut(&bytes.Buffer{})
	err := cmd.Execute()
	if err == nil || stops != 0 || starts != 0 {
		t.Fatalf("a restart with a run open: err=%v stops=%d starts=%d", err, stops, starts)
	}
	for _, want := range []string{"was not restarted", "process group", "--profile p1 doomsday stop"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal lacks %q: %v", want, err)
		}
	}
	unitNeedsHost = func() bool { return false }
	if why := restartWouldStopARun(cfg); why != "" {
		t.Fatalf("a platform whose new host takes the turns over: %q", why)
	}
}
