package doomsday

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// After a reboot the run's unit is gone and no turn of the run can start, while the run still reads as running. The host
// stops such a run by itself when it starts, with the reason as its cause (#1817); a run whose unit is alive is left alone.
func TestTheHostStopsARunWhoseUnitIsGoneAndSaysWhy(t *testing.T) {
	ctx := context.Background()
	w, _ := newWire(t, func() error { return nil }, fakeKernel{}, nil)
	w.start(t)
	if d, ok, err := w.w.StopDeadRun(ctx); err != nil || ok {
		t.Fatalf("a run whose unit is alive was taken for dead: %+v %v %v", d, ok, err)
	}
	if r, _ := w.w.Store.GetRun(ctx, "p1", 1); r.State != store.StateRunning {
		t.Fatalf("the live run is %s", r.State)
	}
	w.world.mu.Lock()
	w.world.boot = "after-a-reboot"
	w.world.mu.Unlock()
	d, ok, err := w.w.StopDeadRun(ctx)
	if err != nil || !ok || !d.Stopped || d.Generation != 1 || !strings.Contains(d.Why, "rebooted") {
		t.Fatalf("the dead run: %+v %v %v", d, ok, err)
	}
	r, err := w.w.Store.GetRun(ctx, "p1", 1)
	if err != nil || r.State != store.StateQuiescent || !strings.HasPrefix(r.Cause, deadRunCause+": ") || !strings.Contains(r.Cause, "rebooted") {
		t.Fatalf("the run after the host's stop: %+v %v", r, err)
	}
	if !strings.Contains(d.String(), "stopped by the app") {
		t.Fatalf("the host's line: %q", d.String())
	}
	// it never resumes, and a second look finds nothing to do
	if _, ok, err := w.w.StopDeadRun(ctx); ok || err != nil {
		t.Fatalf("a second look: %v %v", ok, err)
	}
}

func TestTheDeadRunMessageSaysTheAppStoppedItAndThatItIsNotResumed(t *testing.T) {
	m := deadRunMessage("the run's containment unit is gone (the machine rebooted since the unit was recorded)", time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC))
	for _, want := range []string{"stopped by the app", "rebooted", "not resumed"} {
		if !strings.Contains(m, want) {
			t.Fatalf("%q lacks %q", m, want)
		}
	}
	if strings.Contains(m, "by you") {
		t.Fatalf("the app's stop is not the person's: %q", m)
	}
}
