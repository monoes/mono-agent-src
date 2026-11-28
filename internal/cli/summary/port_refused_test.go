package summarycli

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/summary"
)

// refuseBridgePort makes this process one that asked for a custom bridge port
// and may not choose it, as an agent's shell is.
func refuseBridgePort(t *testing.T) {
	t.Helper()
	t.Setenv(extension.ExtensionPortEnv, "9431")
	extension.SetPortEnvPolicy(func() bool { return false })
	t.Cleanup(func() { extension.SetPortEnvPolicy(nil) })
}

func TestRefusedBridgePortSummaryNamesTheSkippedBridge(t *testing.T) {
	refuseBridgePort(t)
	s := summary.Build(context.Background(), summary.Options{
		Sections:      map[string]bool{"services": true},
		Bridge:        func() (*summary.BridgeStatus, error) { t.Error("probed"); return nil, nil },
		BridgeSkipped: bridgeSkipped,
	})
	var out strings.Builder
	printSummaryText(&out, s)
	if !strings.Contains(out.String(), "bridge not checked") || !strings.Contains(out.String(), "9431 is refused") {
		t.Errorf("summary:\n%s", out.String())
	}
}
