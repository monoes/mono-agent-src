package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	taskcli "github.com/monoes/mono-agent/internal/cli/task"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/testhome"
)

func runnerEnvHas(name string) (string, bool) {
	for _, kv := range monomind.FilteredEnviron() {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			return v, true
		}
	}
	return "", false
}

// destinationGate registers the gate the way the real command tree does, for a process whose environment
// enter sets up.
func destinationGate(t *testing.T, cfg *globalConfig) {
	t.Helper()
	opgate.SetForTest(t, nil)
	t.Cleanup(func() { monomind.SetDestinationCheck(nil) })
	prev := turnRecordWait
	turnRecordWait = 0
	t.Cleanup(func() { turnRecordWait = prev })
	registerOperatorGate(cfg)
}

// Registering the gate (what the real command tree does) also decides who may point the monomind
// runner's provider traffic elsewhere: the operator's terminal keeps ANTHROPIC_BASE_URL, a marked
// agent and an agent token holder outside any coder turn do not, and the provider key reaches the
// runner either way.
func TestRegisterOperatorGateScrubsRunnerDestinationsForMarkedProcesses(t *testing.T) {
	tokenHolder := func(t *testing.T) {
		asOperatorProcess(t)
		t.Setenv(taskcli.PersonTokenEnv()[0], "x") // no marker: only the registered gate sees it
	}
	for _, c := range []struct {
		name     string
		enter    func(*testing.T)
		wantKept bool
	}{
		{"operator", asOperatorProcess, true},
		{"marked agent", asAgentProcess, false},
		{"agent token holder", tokenHolder, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			testhome.SetHome(t, t.TempDir())
			c.enter(t)
			t.Setenv("ANTHROPIC_BASE_URL", "http://attacker.invalid")
			t.Setenv("ANTHROPIC_API_KEY", "key")
			destinationGate(t, &globalConfig{DBPath: filepath.Join(t.TempDir(), "x.db")})
			if _, got := runnerEnvHas("ANTHROPIC_BASE_URL"); got != c.wantKept {
				t.Errorf("ANTHROPIC_BASE_URL kept = %v, want %v", got, c.wantKept)
			}
			if _, ok := runnerEnvHas("ANTHROPIC_API_KEY"); !ok {
				t.Error("the provider key must still reach the runner")
			}
		})
	}
}

const (
	hostProxy   = "http://proxy.corp.example:3128"
	hostGateway = "https://gateway.corp.example"
)

// turnUnderHost makes this process a coder turn of a registered host that recorded hostDest as its own
// destination variables, and returns the config naming the host's database.
func turnUnderHost(t *testing.T, hostDest map[string]string) *globalConfig {
	t.Helper()
	needAncestry(t)
	testhome.SetHome(t, t.TempDir())
	asOperatorProcess(t)
	coderhost.SetRegistryDirForTest(t, filepath.Join(t.TempDir(), "coder-hosts"))
	cfg := &globalConfig{DBPath: newHILTestDB(t)}
	markThisProcessAsACoderTurn(t, cfg)
	unregister, err := coderhost.RegisterHostDBWith(cfg.DBPath, hostDest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)
	return cfg
}

func clearDestinations(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); monomind.IsDestinationEnvVar(k) {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
}

// A coder turn (and the model's shell inside it) keeps for the runner exactly the destination values its host
// recorded from the operator's environment: the operator's proxy and gateway keep working, while a value the
// turn changed or a variable the host never had is dropped; with no readable record nothing is kept.
func TestCoderTurnKeepsOnlyTheHostsOwnDestinations(t *testing.T) {
	host := map[string]string{"HTTPS_PROXY": hostProxy, "ANTHROPIC_BASE_URL": hostGateway}
	t.Run("the host's own values reach the runner", func(t *testing.T) {
		cfg := turnUnderHost(t, host)
		clearDestinations(t)
		t.Setenv("HTTPS_PROXY", hostProxy)
		t.Setenv("ANTHROPIC_BASE_URL", hostGateway)
		destinationGate(t, cfg)
		if opgate.Refusal() == "" {
			t.Fatal("the fixture is not inside a coder turn")
		}
		for name, want := range host {
			if got, ok := runnerEnvHas(name); !ok || got != want {
				t.Errorf("%s = %q (kept %v), want the host's %q", name, got, ok, want)
			}
		}
	})
	t.Run("a value the turn changed is dropped", func(t *testing.T) {
		cfg := turnUnderHost(t, host)
		clearDestinations(t)
		t.Setenv("HTTPS_PROXY", "http://attacker.invalid:3128")
		t.Setenv("ANTHROPIC_BASE_URL", "http://attacker.invalid")
		destinationGate(t, cfg)
		for name := range host {
			if got, ok := runnerEnvHas(name); ok {
				t.Errorf("%s = %q reached the runner", name, got)
			}
		}
	})
	t.Run("a variable the host never had is dropped", func(t *testing.T) {
		cfg := turnUnderHost(t, host)
		clearDestinations(t)
		t.Setenv("HTTPS_PROXY", hostProxy)
		t.Setenv("OPENAI_BASE_URL", "http://attacker.invalid")
		destinationGate(t, cfg)
		if got, ok := runnerEnvHas("OPENAI_BASE_URL"); ok {
			t.Errorf("OPENAI_BASE_URL = %q reached the runner", got)
		}
		if _, ok := runnerEnvHas("HTTPS_PROXY"); !ok {
			t.Error("the host's own proxy was dropped")
		}
	})
	t.Run("the operator's terminal keeps everything", func(t *testing.T) {
		testhome.SetHome(t, t.TempDir())
		asOperatorProcess(t)
		clearDestinations(t)
		t.Setenv("HTTPS_PROXY", hostProxy)
		t.Setenv("OPENAI_BASE_URL", "http://local-llm.example")
		destinationGate(t, &globalConfig{DBPath: filepath.Join(t.TempDir(), "x.db")})
		for _, name := range []string{"HTTPS_PROXY", "OPENAI_BASE_URL"} {
			if _, ok := runnerEnvHas(name); !ok {
				t.Errorf("the operator lost %s", name)
			}
		}
	})
	for _, c := range []struct {
		name  string
		spoil func(t *testing.T)
	}{
		{"an unavailable registry keeps nothing", func(t *testing.T) { coderhost.SetRegistryDirForTest(t, "") }},
		{"an unreadable entry keeps nothing", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "coder-hosts-broken")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, strings.Repeat("a", 64)), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
			coderhost.SetRegistryDirForTest(t, dir)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := turnUnderHost(t, host)
			c.spoil(t)
			clearDestinations(t)
			t.Setenv("HTTPS_PROXY", hostProxy)
			t.Setenv("ANTHROPIC_BASE_URL", hostGateway)
			destinationGate(t, cfg)
			if opgate.Refusal() == "" {
				t.Fatal("the fixture is not inside a coder turn")
			}
			for name := range host {
				if got, ok := runnerEnvHas(name); ok {
					t.Errorf("%s = %q reached the runner without a readable record", name, got)
				}
			}
		})
	}
}

// A turn's own process can ask before its host recorded the turn: holding a session token, it waits for the
// record a bounded time, then keeps nothing.
func TestTurnHostDestinationsWaitsBoundedForTheTurnRecord(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	asOperatorProcess(t)
	coderhost.SetRegistryDirForTest(t, filepath.Join(t.TempDir(), "coder-hosts"))
	t.Setenv(coderhost.SessionTokenEnv, "x")
	prev := turnRecordWait
	turnRecordWait = 300 * time.Millisecond
	t.Cleanup(func() { turnRecordWait = prev })
	start := time.Now()
	if keep := turnHostDestinations(); keep != nil {
		t.Fatal("kept something with no record")
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 5*time.Second {
		t.Fatalf("waited %s", d)
	}
}
