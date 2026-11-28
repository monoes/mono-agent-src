package daemon

import (
	"context"
	"errors"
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

// The daemon runs on without a bridge: it asks none and starts none.
func TestRefusedBridgePortDaemonStartsNoBridge(t *testing.T) {
	refuseBridgePort(t)
	addr, closeBridge, err := startDaemonBridge(context.Background(), Deps{
		ProbeAddrs: func() []string { t.Error("probed"); return nil },
	})
	closeBridge()
	if !errors.Is(err, extension.ErrPortRefused) || addr != "" {
		t.Errorf("startDaemonBridge = %q, %v", addr, err)
	}
}
