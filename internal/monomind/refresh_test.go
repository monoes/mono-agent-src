package monomind

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// countingMonomind is a monomind that logs each spawn to calls. An empty
// version makes every handshake fail.
func countingMonomind(t *testing.T, version string) (write func(version string), calls func() (handshakes, scans int)) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake monomind is a shell script")
	}
	ResetCapabilityCache()
	t.Cleanup(ResetCapabilityCache)
	dir := t.TempDir()
	bin, log := filepath.Join(dir, "monomind"), filepath.Join(dir, "calls.txt")
	t.Setenv(EnvOverride, bin)
	write = func(version string) {
		t.Helper()
		answer := `exit 1`
		if version != "" {
			answer = `echo '{"v":1,"version":"` + version + `","min_caller":"1.0.0","capabilities":["` +
				strings.Join(append([]string{CapAgentExecSandbox}, RequiredCapabilities...), `","`) + `"]}'; exit 0`
		}
		script := "#!/bin/sh\necho \"$1 $2\" >> '" + log + "'\n" +
			`if [ "$1" = "--version" ]; then ` + answer + "; fi\n" +
			`if [ "$1" = "agent" ]; then echo '{"v":1,"agents":[{"id":"codex","installed":true,"sandbox_modes":["workspace-write"]}]}'; exit 0; fi` + "\nexit 2\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(version)
	calls = func() (handshakes, scans int) {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "--version"), strings.Count(string(b), "agent scan")
	}
	return write, calls
}

func TestEnsureReusesTheHandshakeOfAnUnchangedBinary(t *testing.T) {
	write, calls := countingMonomind(t, "9.0.0")
	ctx := context.Background()
	for range 3 {
		if _, vi, err := Ensure(ctx); err != nil || vi.Version != "9.0.0" {
			t.Fatalf("Ensure: %v %v", vi, err)
		}
	}
	if h, _ := calls(); h != 1 {
		t.Fatalf("handshakes = %d, want 1", h)
	}
	write("9.0.10") // upgraded in place
	if _, vi, err := Ensure(ctx); err != nil || vi.Version != "9.0.10" {
		t.Fatalf("after an upgrade: %v %v", vi, err)
	}
	write("")
	if _, _, err := Ensure(ctx); err == nil {
		t.Fatal("a binary that no longer answers was accepted")
	}
}

func TestScanFillsTheSandboxModes(t *testing.T) {
	_, calls := countingMonomind(t, "9.0.0")
	ctx := context.Background()
	if _, err := Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if got := SandboxModesFor(ctx, "codex"); len(got) != 1 {
		t.Fatalf("modes = %v", got)
	}
	if h, s := calls(); h != 1 || s != 1 {
		t.Fatalf("handshakes %d, scans %d, want 1 and 1", h, s)
	}
}

func TestRefreshDiscovery(t *testing.T) {
	write, calls := countingMonomind(t, "9.0.0")
	ctx := context.Background()
	bin, err := RefreshDiscovery(ctx)
	if err != nil || bin == "" {
		t.Fatalf("refresh: %q %v", bin, err)
	}
	// Everything a turn asks for is there: no further spawn.
	set, err := Capabilities(ctx)
	if err != nil || !set.Has(CapAgentExecSandbox) || len(SandboxModesFor(ctx, "codex")) != 1 {
		t.Fatalf("after a refresh: %v %v", set, err)
	}
	if set, err := capabilitiesFor(ctx, bin); err != nil || !set.Has(CapAgentExecSandbox) {
		t.Fatalf("capabilitiesFor: %v %v", set, err)
	}
	if h, s := calls(); h != 1 || s != 1 {
		t.Fatalf("handshakes %d, scans %d, want 1 and 1", h, s)
	}

	// A young scan is kept; one past half its life is made again.
	if _, err := RefreshDiscovery(ctx); err != nil {
		t.Fatal(err)
	}
	if h, s := calls(); h != 2 || s != 1 {
		t.Fatalf("handshakes %d, scans %d, want 2 and 1", h, s)
	}
	scanModes.Lock()
	scanModes.at = time.Now().Add(-sandboxModesTTL / 2)
	scanModes.Unlock()
	if _, err := RefreshDiscovery(ctx); err != nil {
		t.Fatal(err)
	}
	if _, s := calls(); s != 2 {
		t.Fatalf("scans = %d, want 2", s)
	}

	// An unusable monomind leaves nothing that says it can sandbox.
	write("")
	if _, err := RefreshDiscovery(ctx); err == nil {
		t.Fatal("no error")
	}
	if _, err := Capabilities(ctx); err == nil {
		t.Fatal("the old capabilities outlived a failed refresh")
	}
	if _, err := capabilitiesFor(ctx, bin); err == nil {
		t.Fatal("the old handshake outlived a failed refresh")
	}
	scanModes.Lock()
	defer scanModes.Unlock()
	if scanModes.modes != nil {
		t.Fatal("the old sandbox modes outlived a failed refresh")
	}
}

func TestCapabilitiesForDetectsInPlaceUpgrade(t *testing.T) {
	write, _ := countingMonomind(t, "9.0.0")
	ctx := context.Background()
	bin, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	set, err := capabilitiesFor(ctx, bin)
	if err != nil || set.Version != "9.0.0" {
		t.Fatalf("initial capabilitiesFor = %+v %v", set, err)
	}
	write("9.1.0")
	set, err = capabilitiesFor(ctx, bin)
	if err != nil || set.Version != "9.1.0" {
		t.Fatalf("after in-place upgrade capabilitiesFor = %+v %v", set, err)
	}
}
