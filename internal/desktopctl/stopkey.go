package desktopctl

import (
	"context"
	"sync/atomic"
	"time"
)

// Keys reads the physical keyboard, for the stop key.
type Keys interface {
	// Allowed reports that the OS lets this process read the keyboard. It never
	// prompts.
	Allowed() bool
	// EscDown reports that Esc is held now.
	EscDown() bool
}

// StopKeyOn is Status.StopKey when Esc twice stops desktop control.
const StopKeyOn = "on"

const (
	stopKeyNeeds  = "off: the helper needs Input Monitoring (System Settings > Privacy & Security), then restart it"
	escWithin     = 600 * time.Millisecond
	allowedEvery  = 3 * time.Second
	activeRecency = 2 * time.Minute
)

// StopKeyInterval is how often the key is read: shorter than a key press.
const StopKeyInterval = 25 * time.Millisecond

// Active reports that agents are on the desktop now or were a moment ago. The
// stop key only counts then, so that Esc Esc in an editor stops nothing on an
// idle desktop.
func (b *Broker) Active() bool {
	if b.holder() != "" || (b.Runs != nil && b.Runs.live()) {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.actTimes)
	return len(b.cancels) > 0 || (n > 0 && time.Since(b.actTimes[n-1]) < activeRecency)
}

// StopKeyWatcher arms Esc twice as a stop: it sets b.StopKey and returns the
// loop, which reads keys once per tick until ctx ends. Call it before serving.
func (b *Broker) StopKeyWatcher(keys Keys, logf ...func(string, ...any)) func(ctx context.Context, ticks <-chan time.Time) {
	var allowed atomic.Bool
	allowed.Store(keys.Allowed())
	b.StopKey = func() string {
		if allowed.Load() {
			return StopKeyOn
		}
		return stopKeyNeeds
	}
	return func(ctx context.Context, ticks <-chan time.Time) {
		var checked, first time.Time
		down := false
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticks:
				if now.Sub(checked) >= allowedEvery {
					checked = now
					allowed.Store(keys.Allowed())
				}
				if !allowed.Load() {
					continue
				}
				was := down
				if down = keys.EscDown(); !down || was {
					continue
				}
				// Only Esc is ever logged, never another key.
				for _, f := range logf {
					f("esc down: since previous %v, active %v, stopped %v", now.Sub(first).Round(time.Millisecond), b.Active(), b.Stopped())
				}
				if first.IsZero() || now.Sub(first) > escWithin {
					first = now
					continue
				}
				first = time.Time{}
				if b.Active() && !b.Stopped() {
					_ = b.Stop(Caller{Session: "stop-key"})
				}
			}
		}
	}
}
