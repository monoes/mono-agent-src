package main

import (
	"slices"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestEveryAgentMarkerOfTheCLIRefusesADesktopGrant(t *testing.T) {
	for _, name := range browserctl.AgentContextEnv() {
		if !slices.Contains(desktopctl.AgentEnv(), name) {
			t.Errorf("the helper's marker list lacks %s", name)
		}
	}
}
