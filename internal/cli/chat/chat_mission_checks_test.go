package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/missionpursuit/verifier"
)

// checksFor is the turn's checks over a test database, with a build that counts its calls and never starts a unit.
func checksFor(t *testing.T, buildErr error) (*Deps, *turnChecks, *int32) {
	t.Helper()
	cfg := testDeps(&testConfig{DBPath: newChatCLITestDB(t), ProfileID: "default"})
	var builds int32
	tc := &turnChecks{hint: func() (acceptanceSandbox, bool) { return hostSandboxHint(cfg) }, scratch: t.TempDir(),
		build: func(context.Context, string) (verifier.Confiner, error) {
			atomic.AddInt32(&builds, 1)
			if buildErr != nil {
				return nil, buildErr
			}
			return &verifier.FakeConfiner{}, nil
		}}
	return cfg, tc, &builds
}

// runningHost holds the host lock and publishes host.json with the given probe.
func runningHost(t *testing.T, cfg *Deps, probe *acceptanceSandbox) {
	t.Helper()
	if err := os.MkdirAll(hostDir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := daemonhb.LockFile(hostLockPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	info := testInfo
	info.Acceptance = probe
	raw, _ := json.Marshal(info)
	if err := os.WriteFile(filepath.Join(hostDir(cfg), hostInfoFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestATurnWithNoRunningHostHasNoSandboxAndNeverProbes(t *testing.T) {
	_, tc, builds := checksFor(t, nil)
	err := tc.Unavailable(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no coder host is running") {
		t.Fatalf("unavailable: %v", err)
	}
	if *builds != 0 {
		t.Fatalf("probed %d times with no host", *builds)
	}
}

func TestATurnWhoseHostFoundNoSandboxGivesTheHostsReasonAndNeverProbes(t *testing.T) {
	cfg, tc, builds := checksFor(t, nil)
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxUnavailable, Reason: "no systemd user manager"})
	err := tc.Unavailable(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no systemd user manager") {
		t.Fatalf("unavailable: %v", err)
	}
	if *builds != 0 {
		t.Fatalf("probed %d times though the host said unavailable", *builds)
	}
}

// The host's "ok" is a hint: the turn still builds its own confiner, once, and a failed build is the answer for the turn.
func TestATurnBuildsItsOwnConfinerOnceWhateverTheHostSays(t *testing.T) {
	cfg, tc, builds := checksFor(t, errors.New("systemd 252 is older than 256"))
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxOK})
	for i := 0; i < 3; i++ {
		if err := tc.Unavailable(context.Background()); err == nil || !strings.Contains(err.Error(), "older than 256") {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if *builds != 1 {
		t.Fatalf("built %d times: want once per turn", *builds)
	}
	cfg2, tc2, builds2 := checksFor(t, nil)
	runningHost(t, cfg2, nil) // a host that has not answered yet
	if err := tc2.Unavailable(context.Background()); err != nil || *builds2 != 1 {
		t.Fatalf("unavailable %v, builds %d", err, *builds2)
	}
}

func TestAShellCommandIsNotRunAndSaysWhy(t *testing.T) {
	cfg, tc, _ := checksFor(t, nil)
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxOK})
	res, err := tc.Run(context.Background(), t.TempDir(), []string{"go build ./... && go test ./...", "make lint | tee out"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Result != "not-run" || !strings.Contains(r.Detail, "shell syntax") {
			t.Fatalf("result %+v: want not run because of shell syntax", r)
		}
	}
}

func TestTheHostsProbeIsPublishedAndReadBack(t *testing.T) {
	old := buildConfiner
	t.Cleanup(func() { buildConfiner = old })
	buildConfiner = func(context.Context, string) (verifier.Confiner, error) { return nil, errors.New("no user manager") }
	p := startAcceptanceProbe(context.Background(), t.TempDir(), func(string, ...any) {})
	deadline := 0
	for p.status().State == sandboxProbing && deadline < 2000 {
		deadline++
		time.Sleep(time.Millisecond)
	}
	if s := p.status(); s.State != sandboxUnavailable || !strings.Contains(s.Reason, "no user manager") {
		if !(s.State == sandboxUnavailable && strings.Contains(s.Reason, "Linux")) { // off Linux it answers at once
			t.Fatalf("probe %+v", s)
		}
	}
	cfg := testDeps(&testConfig{DBPath: newChatCLITestDB(t), ProfileID: "default"})
	runningHost(t, cfg, p.status())
	if h, running := hostSandboxHint(cfg); !running || h.State != sandboxUnavailable {
		t.Fatalf("hint %+v running %v", h, running)
	}
}
