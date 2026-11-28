package main

import (
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/monoes/mono-agent/internal/browserctl"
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

// Every command that drives the browser: no probe, no bridge of its own, no
// wait for the extension, and the refusal as the error.
func TestRefusedBridgePortStopsBrowserCommands(t *testing.T) {
	refuseBridgePort(t)
	start := time.Now()
	b := setupProfileBridge("default", zerolog.Nop(), time.Second)
	if b.IsConnected() {
		t.Error("connected to a bridge")
	}
	if err := ensureExtensionConnected(b, 30*time.Second); !errors.Is(err, extension.ErrPortRefused) {
		t.Errorf("ensureExtensionConnected: %v", err)
	}
	if _, err := b.CreateTab("https://example.com"); !errors.Is(err, extension.ErrPortRefused) {
		t.Errorf("CreateTab: %v", err)
	}
	if _, err := browserctl.FindBridge(); !errors.Is(err, extension.ErrPortRefused) {
		t.Errorf("FindBridge: %v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s, want no waiting", took)
	}
}
