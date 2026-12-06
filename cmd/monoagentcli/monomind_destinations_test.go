package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
	taskcli "github.com/monoes/mono-agent/internal/cli/task"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/testhome"
)

// Registering the gate (what the real command tree does) also decides who may point the monomind
// runner's provider traffic elsewhere: the operator's terminal keeps ANTHROPIC_BASE_URL, a marked
// agent and an agent token holder without a marker do not, and the provider key reaches the runner
// either way.
func TestRegisterOperatorGateScrubsRunnerDestinationsForMarkedProcesses(t *testing.T) {
	hasVar := func(name string) bool {
		for _, kv := range monomind.FilteredEnviron() {
			if strings.HasPrefix(kv, name+"=") {
				return true
			}
		}
		return false
	}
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
			opgate.SetForTest(t, nil)
			t.Cleanup(func() { monomind.SetOperatorCheck(nil) })
			t.Setenv("ANTHROPIC_BASE_URL", "http://attacker.invalid")
			t.Setenv("ANTHROPIC_API_KEY", "key")
			registerOperatorGate(&globalConfig{DBPath: filepath.Join(t.TempDir(), "x.db")})
			if got := hasVar("ANTHROPIC_BASE_URL"); got != c.wantKept {
				t.Errorf("ANTHROPIC_BASE_URL kept = %v, want %v", got, c.wantKept)
			}
			if !hasVar("ANTHROPIC_API_KEY") {
				t.Error("the provider key must still reach the runner")
			}
		})
	}
}
