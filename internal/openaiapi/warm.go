package openaiapi

import (
	"context"
	"time"

	"github.com/monoes/mono-agent/internal/account"
)

// Discovery of monomind is kept fresh in the background, so that no request
// pays for it (Deps.Warm).
const (
	// warmEvery is how often the discovery is refreshed: less than the shortest
	// TTL of what it refreshes (binTTL), so an entry does not expire between two.
	warmEvery = 4 * time.Minute
	// warmLook is how often the loop looks whether it may refresh, so that a
	// first key or a sign-in is followed soon.
	warmLook = 30 * time.Second
)

// startWarm refreshes now and then every warmEvery, until the gateway shuts down.
func (g *Gateway) startWarm() {
	if g.deps.Warm == nil {
		close(g.warmDone)
		return
	}
	go func() {
		defer close(g.warmDone)
		tk := time.NewTicker(warmLook)
		defer tk.Stop()
		var last time.Time
		failing := false
		for {
			// A sign-out by another process: the waiting processes go within warmLook.
			if g.deps.Prewarm.Ready() > 0 && g.gate()(g.shutdownCtx) != nil {
				g.deps.Prewarm.Drop()
			}
			if time.Since(last) >= warmEvery-warmLook/2 {
				ran, err := g.warm(g.shutdownCtx)
				if ran {
					last = time.Now()
					if err != nil && !failing && g.shutdownCtx.Err() == nil {
						g.deps.Logf("looking for monomind ahead of requests failed: %v", err)
					}
					failing = err != nil
				}
			}
			select {
			case <-g.shutdownCtx.Done():
				return
			case <-tk.C:
			}
		}
	}()
}

// warm runs one refresh, and reports whether it did. It does not while the
// account is locked, nor while no API key exists (no request could be served).
func (g *Gateway) warm(ctx context.Context) (bool, error) {
	if g.gate()(ctx) != nil {
		return false, nil
	}
	if keys, err := g.deps.Keys.ListAll(ctx, false); err != nil || len(keys) == 0 {
		return false, nil
	}
	started := time.Now()
	bin, err := g.deps.Warm(ctx)
	if bin != "" {
		g.bin.set(bin, started)
	}
	return true, err
}

func (g *Gateway) gate() func(context.Context) error {
	if g.deps.Gate != nil {
		return g.deps.Gate
	}
	return account.Require
}

// set keeps v, found at at, unless a newer answer is already kept.
func (b *binCache) set(v string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !at.Before(b.at) {
		b.v, b.at = v, at
	}
}
