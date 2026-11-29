package coderhost

import (
	"context"
	"testing"
	"time"
)

// PursuitPassForTest runs one pursuit pass now, on the caller's goroutine, so a test in another package (the CLI's
// end-to-end tests, which cannot be in this package: the CLI imports it) drives the loop without a ticker or a sleep. It
// panics outside a test binary.
func (h *Host) PursuitPassForTest(t testing.TB) {
	t.Helper()
	if !testing.Testing() {
		panic("coderhost.PursuitPassForTest is a test seam and may only be used from a test binary")
	}
	h.pursuitPass(context.Background())
}

// CheckinPassForTest runs one check-in pass at now, on the caller's goroutine, for the same reason. It panics outside a
// test binary.
func (h *Host) CheckinPassForTest(t testing.TB, now time.Time) {
	t.Helper()
	if !testing.Testing() {
		panic("coderhost.CheckinPassForTest is a test seam and may only be used from a test binary")
	}
	h.checkinPass(now)
}
