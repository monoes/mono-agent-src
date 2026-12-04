package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/dynorg"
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
	p := startAcceptanceProbe(t.Context(), t.TempDir(), func(string, ...any) {})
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

// A sandbox that builds but whose canaries fail (a secret seen, nothing confined) is not ok: the probe runs the self test a
// check runs, so it never says ok where every check would be refused.
func TestTheHostsProbeRunsTheSelfTest(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probe answers at once off Linux")
	}
	old := buildConfiner
	t.Cleanup(func() { buildConfiner = old })
	for _, tc := range []struct {
		testErr error
		want    string
	}{{nil, sandboxOK}, {errors.New("C4 secrets by path: broken"), sandboxUnavailable}} {
		fake := &verifier.FakeConfiner{TestErr: tc.testErr}
		buildConfiner = func(context.Context, string) (verifier.Confiner, error) { return fake, nil }
		p := startAcceptanceProbe(t.Context(), t.TempDir(), func(string, ...any) {})
		for i := 0; p.status().State == sandboxProbing && i < 2000; i++ {
			time.Sleep(time.Millisecond)
		}
		if s := p.status(); s.State != tc.want || fake.Tests != 1 || (tc.testErr != nil && !strings.Contains(s.Reason, "C4")) {
			t.Fatalf("self test %v: probe %+v after %d self tests", tc.testErr, s, fake.Tests)
		}
	}
}

// A probe that failed is tried again, so one failed self test does not take the checks away until the host restarts.
func TestAFailedHostProbeIsTriedAgain(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probe answers at once off Linux")
	}
	oldBuild, oldRetry := buildConfiner, probeRetry
	t.Cleanup(func() { buildConfiner, probeRetry = oldBuild, oldRetry })
	probeRetry = time.Millisecond
	fake := &verifier.FakeConfiner{}
	var builds int32
	buildConfiner = func(context.Context, string) (verifier.Confiner, error) {
		if atomic.AddInt32(&builds, 1) == 1 {
			return nil, errors.New("the self test timed out")
		}
		return fake, nil
	}
	p := startAcceptanceProbe(t.Context(), t.TempDir(), func(string, ...any) {})
	for i := 0; p.status().State != sandboxOK && i < 2000; i++ {
		time.Sleep(time.Millisecond)
	}
	if s := p.status(); s.State != sandboxOK || atomic.LoadInt32(&builds) != 2 {
		t.Fatalf("probe %+v after %d builds: a failed probe was not tried again", s, atomic.LoadInt32(&builds))
	}
}

// A build that timed out is not the turn's answer: it is not cached, it says the check may pass later, and the next check
// builds again.
func TestATimedOutConfinerBuildIsRetriedNotCached(t *testing.T) {
	cfg, tc, builds := checksFor(t, nil)
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxOK})
	ok := tc.build
	tc.build = func(ctx context.Context, s string) (verifier.Confiner, error) {
		if atomic.LoadInt32(builds) == 0 {
			atomic.AddInt32(builds, 1)
			return nil, fmt.Errorf("building the sandbox took longer than 2m0s: %w", context.DeadlineExceeded)
		}
		return ok(ctx, s)
	}
	err := tc.Unavailable(context.Background())
	if !errors.Is(err, dynorg.ErrChecksRetry) {
		t.Fatalf("a timed-out build: %v, want a retry", err)
	}
	if err := tc.Unavailable(context.Background()); err != nil || atomic.LoadInt32(builds) != 2 {
		t.Fatalf("the next check: %v, builds %d: want a second build that holds", err, atomic.LoadInt32(builds))
	}
}

// staleConfiner is a fake confinement that changes the live work folder while a command runs, as a busy writer would.
type staleConfiner struct {
	*verifier.FakeConfiner
	root string
}

func (s staleConfiner) Place(cmd *exec.Cmd) (func(), error) {
	os.WriteFile(filepath.Join(s.root, "written-meanwhile.txt"), []byte("x"), 0o644)
	return s.FakeConfiner.Place(cmd)
}

// A confinement whose self test fails this time, and a copy that went stale while the commands ran, are attempts that may
// pass later (dynorg.ErrChecksRetry), not blocks for the person.
func TestASelfTestFailureAndAStaleCopyAreRetries(t *testing.T) {
	cfg, tc, _ := checksFor(t, nil)
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxOK})
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha"), 0o644)
	fc := &verifier.FakeConfiner{TestErr: errors.New("canary C1 was readable")}
	tc.build = func(context.Context, string) (verifier.Confiner, error) { return fc, nil }
	_, err := tc.Run(context.Background(), root, []string{"cat a.txt"})
	if !errors.Is(err, dynorg.ErrChecksRetry) || !strings.Contains(err.Error(), "canary C1") {
		t.Fatalf("a failed self test: %v, want a retry with the canary", err)
	}

	_, tc2, _ := checksFor(t, nil)
	tc2.hint = tc.hint
	tc2.build = func(context.Context, string) (verifier.Confiner, error) {
		return staleConfiner{FakeConfiner: &verifier.FakeConfiner{}, root: root}, nil
	}
	_, err = tc2.Run(context.Background(), root, []string{"cat a.txt"})
	if err != nil && strings.Contains(err.Error(), noNetworkBlock) {
		t.Skip("no network block here: commands are not started")
	}
	if !errors.Is(err, dynorg.ErrChecksRetry) || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("a stale copy: %v, want a retry", err)
	}
}

// noNetworkBlock is what a run's error says on a platform where the checks' network cannot be blocked (macOS, Windows):
// the commands are not started there, so a test of what they do skips.
var noNetworkBlock = verifier.Message(verifier.OutcomeCannotCheck, verifier.ReasonNoNetworkBlock)

// placedProgram refuses every placement and keeps the program it was asked to start: nothing runs.
type placedProgram struct {
	*verifier.FakeConfiner
	prog string
}

func (p *placedProgram) Place(cmd *exec.Cmd) (func(), error) {
	if len(cmd.Args) > 0 {
		p.prog = cmd.Args[len(cmd.Args)-1]
	}
	return nil, errors.New("recorded, not started")
}

// A command's program is looked up on the PATH the app uses, after the system path, so go installed for the user (mise) is
// found; the confiner then decides what of its folder the sandbox may see.
func TestATurnLooksTheProgramUpOnTheAppsPath(t *testing.T) {
	cfg, tc, _ := checksFor(t, nil)
	runningHost(t, cfg, &acceptanceSandbox{State: sandboxOK})
	apps := t.TempDir()
	tool := filepath.Join(apps, "monoagent-test-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", apps+string(os.PathListSeparator)+os.Getenv("PATH"))
	pc := &placedProgram{FakeConfiner: &verifier.FakeConfiner{}}
	tc.build = func(context.Context, string) (verifier.Confiner, error) { return pc, nil }
	_, err := tc.Run(context.Background(), t.TempDir(), []string{"monoagent-test-tool"})
	if err != nil && strings.Contains(err.Error(), noNetworkBlock) {
		t.Skip("no network block here: commands are not started")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(pc.prog, "monoagent-test-tool") || !strings.Contains(pc.prog, apps) {
		t.Fatalf("the sandbox was asked to start %q, want %s", pc.prog, tool)
	}
}
