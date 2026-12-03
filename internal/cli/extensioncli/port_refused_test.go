package extensioncli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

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

// serve, status, browsers and the binding commands fail with the refusal
// instead of using the default ports.
func TestRefusedBridgePortFailsExtensionCommands(t *testing.T) {
	refuseBridgePort(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	for name, run := range map[string]func() error{
		"serve":                    func() error { return runExtensionServe(ctx, &out, "dev") },
		"status":                   func() error { return runExtensionStatus(&out, false) },
		"browsers":                 func() error { return runExtensionBrowsers(ctx, testDeps(false), &out) },
		"bind":                     func() error { _, _, err := bridgeBrowsers(); return err },
		"unbind a deleted profile": func() error { _, err := UnbindProfile(ctx, "p1"); return err },
	} {
		err := run()
		if err == nil || !strings.Contains(err.Error(), extension.ExtensionPortEnv+"=9431 is refused") {
			t.Errorf("%s: %v, want the refusal", name, err)
		}
	}
	if out.Len() != 0 {
		t.Errorf("printed an answer as well: %q", out.String())
	}
}
