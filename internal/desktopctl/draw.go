package desktopctl

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	segmentPause = 150 * time.Millisecond
	// ownInput allows for the clock between our last event and its return.
	ownInput = 50 * time.Millisecond
	// drawTime stays inside the client's three minutes.
	drawTime = 140 * time.Second
)

// deliver hands the planned action to the driver. The note says how far a
// drawing that did not finish got.
func (b *Broker) deliver(ctx context.Context, c Caller, p plan, a Action) (d Delivery, note string, err error) {
	if a.Kind != ActDraw {
		d, err = b.driver(c).Act(ctx, a)
		return d, "", err
	}
	total, done := 0, 0
	for _, s := range p.strokes {
		total += len(s) - 1
	}
	partial := func(why error) (Delivery, string, error) {
		return Delivery{State: "delivery_uncertain", Retry: "unsafe"},
			fmt.Sprintf("Drew %d of %d segments, then stopped: %v.", done, total, why), nil
	}
	// A segment that started is let finish: killing the driver mid-drag would
	// leave the mouse button down. Stop is checked between segments.
	whole := context.WithoutCancel(ctx)
	start := time.Now()
	var last time.Time
	for si, stroke := range p.strokes {
		if si > 0 {
			if err := b.stillSafe(ctx, c, p, p.strokes[si:]); err != nil {
				return partial(err)
			}
		}
		for i := 1; i < len(stroke); i++ {
			if done > 0 {
				if time.Since(start) > drawTime {
					return partial(errors.New("one call may not take longer"))
				}
				if err := b.goOn(ctx, c, last); err != nil {
					return partial(err)
				}
			}
			a.Point, a.To, a.Focus = stroke[i-1], stroke[i], i == 1
			d, err = b.driver(c).Act(whole, a)
			last = time.Now()
			if err != nil {
				if done == 0 {
					return d, "", err
				}
				return partial(err)
			}
			if d.State == "delivery_uncertain" || d.State == "unknown" || d.State == "not_delivered" {
				return partial(errors.New("a segment was not delivered for certain"))
			}
			done++
		}
	}
	return d, "", nil
}

// stillSafe looks again before a further stroke: the window is where it was
// and no secret field has come under what is left to draw.
func (b *Broker) stillSafe(ctx context.Context, c Caller, p plan, left [][]Point) error {
	snap, err := b.driver(c).Snapshot(ctx, SnapshotRequest{App: p.app.Name, WindowID: p.action.WindowID})
	if err != nil {
		return errors.New("the window cannot be read")
	}
	if snap.WindowID != p.action.WindowID || snap.Bounds == nil || !snap.Bounds.same(p.frame) {
		return errors.New("the window moved or was resized")
	}
	return clearOfSecrets(snap.Tree, left)
}

// goOn checks, between two segments, stop, the screen and that the only input
// since our last one was ours.
func (b *Broker) goOn(ctx context.Context, c Caller, last time.Time) error {
	select {
	case <-ctx.Done():
		return errors.New("stopped")
	case <-time.After(segmentPause):
	}
	if b.Stopped() {
		return errors.New("stopped")
	}
	if locked, err := b.System.ScreenLocked(ctx); err != nil || locked {
		return errors.New("the screen is locked or its state is unknown")
	}
	idle, err := b.System.IdleFor(ctx)
	if err != nil || idle < time.Since(last)-ownInput {
		return errors.New("the user is using the Mac")
	}
	return b.acquire(c, time.Now())
}
