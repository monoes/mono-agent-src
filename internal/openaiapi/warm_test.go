package openaiapi

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

func TestWarmRunsOnlyForASignedInAccountWithAKey(t *testing.T) {
	var warmed, asked int
	locked := errors.New("locked")
	var gate error
	h := newHarness(t, monomind.Exec, func(d *Deps, _ *Config) {
		d.Bin = func(context.Context) (string, error) { asked++; return "/inline/monomind", nil }
		d.Gate = func(context.Context) error { return gate }
	})
	// Set after New, so that the loop of New does not run beside the test.
	h.g.deps.Warm = func(context.Context) (string, error) { warmed++; return "/warm/monomind", nil }
	ctx := context.Background()

	if ran, _ := h.g.warm(ctx); ran || warmed != 0 {
		t.Fatal("warmed with no API key")
	}
	h.key(t, "default", "k", false)
	gate = locked
	if ran, _ := h.g.warm(ctx); ran || warmed != 0 {
		t.Fatal("warmed for a locked account")
	}
	gate = nil
	if ran, err := h.g.warm(ctx); !ran || err != nil || warmed != 1 {
		t.Fatalf("warm: ran %v err %v warmed %d", ran, err, warmed)
	}
	if bin, err := h.g.bin.get(ctx); err != nil || bin != "/warm/monomind" || asked != 0 {
		t.Fatalf("bin = %q %v, looked up %d times during a request", bin, err, asked)
	}
}
