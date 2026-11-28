package health

import (
	"context"
	"errors"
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

// doctor skips the bridge checks and says why, in the line a skipped check
// prints, and offers no fix.
func TestRefusedBridgePortSkipsBridgeChecks(t *testing.T) {
	refuseBridgePort(t)
	ctx := context.Background()
	asked := false
	env := &Env{
		BridgeRefusal: extension.PortRefusal,
		Bridge:        func(context.Context) (BridgeInfo, bool) { asked = true; return BridgeInfo{}, false },
	}
	for name, check := range map[string]func(context.Context, *Env) Result{"bridge": checkBridge, "paired": checkPaired} {
		r := check(ctx, env)
		if r.Status != StatusSkip || r.FixID != "" || !strings.Contains(r.Summary, "not checked: "+extension.ExtensionPortEnv+"=9431 is refused") {
			t.Errorf("%s: %+v", name, r)
		}
	}
	for name, fix := range map[string]func(context.Context, *Env, func(string)) error{"restart": fixBridgeRestart, "restart service": fixBridgeServiceRestart} {
		if err := fix(ctx, env, func(string) {}); !errors.Is(err, extension.ErrPortRefused) && (err == nil || !strings.Contains(err.Error(), "9431 is refused")) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if asked {
		t.Error("a bridge was asked")
	}
}
