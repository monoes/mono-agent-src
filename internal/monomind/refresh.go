package monomind

import (
	"context"
	"time"
)

// RefreshDiscovery re-reads, ahead of their expiry, what a long-running server
// keeps about monomind: where it is, its capabilities and the runtimes' sandbox
// modes. It returns the binary path.
//
// It never extends the life of an old answer: each entry keeps its own TTL, so
// when a refresh fails, the next request looks for itself as before. It runs
// the processes outside the caches' locks, so no request waits for it. Nothing
// is written to disk. The caller checks that the account may run turns.
func RefreshDiscovery(ctx context.Context) (string, error) {
	started := time.Now()
	bin, err := Find()
	var vi *VersionInfo
	if err == nil {
		vi, err = Handshake(ctx, bin)
	}
	if err != nil {
		if ctx.Err() == nil { // monomind is gone or unusable: drop what said otherwise
			capCache.Lock()
			capCache.set = nil
			capCache.gen++
			capCache.Unlock()
			resetSandboxModes()
		}
		return "", err
	}
	capCache.Lock()
	capCache.set, capCache.at = NewCapabilitySet(vi.Version, vi.Capabilities...), started
	capCache.gen++
	capCache.Unlock()

	// The scan is the dear one: only once its answer is half way to expiring.
	scanModes.Lock()
	due := scanModes.modes == nil || time.Since(scanModes.at) >= sandboxModesTTL/2
	scanModes.Unlock()
	if due {
		if _, err := Scan(ctx); err != nil {
			return bin, err
		}
	}
	return bin, nil
}
