package chat

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/daemonhb"
)

func hostRestartJSON(t *testing.T, cfg *Deps) map[string]any {
	t.Helper()
	cmd := newCoderHostCmd(cfg)
	cmd.SetArgs([]string{"restart"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("host restart: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatalf("output %q: %v", out.String(), err)
	}
	return m
}

// #1836: `coder host restart` stops the running host as `stop` does and starts a new one, so the app can apply a saved judge
// with one confirmed click; with no host running it only starts one.
func TestHostRestartStopsTheHostAndStartsANewOne(t *testing.T) {
	dbPath := newChatCLITestDB(t)
	cfg := testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true})
	if err := os.MkdirAll(hostDir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := daemonhb.LockFile(hostLockPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(testInfo)
	if err := os.WriteFile(filepath.Join(hostDir(cfg), hostInfoFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	oldStamp, oldStop, oldSettle, oldStart := stampOf, stopHost, hostStopSettle, startHostProcess
	t.Cleanup(func() { stampOf, stopHost, hostStopSettle, startHostProcess = oldStamp, oldStop, oldSettle, oldStart })
	stampOf, hostStopSettle = func(int) string { return testInfo.Stamp }, 100*time.Millisecond
	stops, starts := 0, 0
	stopHost = func(*Deps, hostInfo) (string, error) { stops++; release(); return "", nil }
	startHostProcess = func(c *Deps) error { // stands in for the detached host: takes the lock
		starts++
		rel, err := daemonhb.LockFile(hostLockPath(c))
		if err == nil {
			t.Cleanup(rel)
		}
		return err
	}
	m := hostRestartJSON(t, cfg)
	if stops != 1 || starts != 1 || m["stopped"] != true || m["started"] != true || m["running"] != true || m["pid"] != float64(testInfo.PID) {
		t.Fatalf("restart of a running host: %v (stops %d, starts %d)", m, stops, starts)
	}
}

func TestHostRestartWithNoHostOnlyStartsOne(t *testing.T) {
	dbPath := newChatCLITestDB(t)
	cfg := testDeps(&testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true})
	oldStop, oldStart := stopHost, startHostProcess
	t.Cleanup(func() { stopHost, startHostProcess = oldStop, oldStart })
	stopHost = func(*Deps, hostInfo) (string, error) { t.Error("stopped a host that was not running"); return "", nil }
	startHostProcess = func(c *Deps) error {
		rel, err := daemonhb.LockFile(hostLockPath(c))
		if err == nil {
			t.Cleanup(rel)
		}
		return err
	}
	if m := hostRestartJSON(t, cfg); m["stopped"] != false || m["started"] != true || m["running"] != true {
		t.Fatalf("restart with no host: %v", m)
	}
}
