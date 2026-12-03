//go:build !windows

package update

import (
	"context"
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

func TestRefusedBridgePortUpdateSaysTheBridgeWasNotChecked(t *testing.T) {
	refuseBridgePort(t)
	f := newFakeBridge("v0.176.0")
	bu := f.deps(testDeps(t, "http://127.0.0.1:1")).bridgeAfterUpdate(context.Background(), "v0.215.7", "")
	if bu == nil || bu.Action != "skipped" || !strings.Contains(bu.Message, "9431 is refused") || len(f.restarts) != 0 {
		t.Fatalf("bu = %+v, restarts = %v", bu, f.restarts)
	}
}
