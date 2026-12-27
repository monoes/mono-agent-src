package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/testhome"
)

func TestWaitForExecutionMissingRowReturnsImmediately(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	rt := newTestServer(t, true).rt

	start := time.Now()
	got := waitForExecution(context.Background(), rt, "exec-does-not-exist", 10*time.Second, false)
	if got.Status != "UNKNOWN" {
		t.Fatalf("status = %q, want UNKNOWN", got.Status)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waitForExecution took %v for missing row, want immediate return", elapsed)
	}
}

func TestWaitForExecutionStoreErrorRespectsTimeout(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	rt := newTestServer(t, true).rt
	// Close the underlying DB so GetExecutionStatus fails on every poll.
	if err := rt.db.Close(); err != nil {
		t.Fatal(err)
	}

	const timeout = 400 * time.Millisecond
	start := time.Now()
	got := waitForExecution(context.Background(), rt, "exec-unreadable", timeout, false)
	if got.Status != "UNKNOWN" {
		t.Fatalf("status = %q, want UNKNOWN", got.Status)
	}
	if elapsed := time.Since(start); elapsed < timeout || elapsed > 3*time.Second {
		t.Fatalf("waitForExecution returned after %v, want ~%v", elapsed, timeout)
	}
}
