package profilectx

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/extension"
)

// refuseBridgePort makes this process one that asked for a custom bridge port
// and may not choose it, as an agent's shell is.
func refuseBridgePort(t *testing.T) {
	t.Helper()
	t.Setenv(extension.ExtensionPortEnv, "9431")
	extension.SetPortEnvPolicy(func() bool { return false })
	t.Cleanup(func() { extension.SetPortEnvPolicy(nil) })
}

func TestRefusedBridgePortExtensionIsNotChecked(t *testing.T) {
	refuseBridgePort(t)
	got := probeExtension()
	if got.Status != "not_checked" || !strings.Contains(got.Note, "9431 is refused") {
		t.Errorf("probeExtension = %+v", got)
	}
	block := (&Context{Extension: got}).Block()
	if !strings.Contains(block, "Browser extension: not_checked ("+extension.ExtensionPortEnv) {
		t.Errorf("block:\n%s", block)
	}
}
