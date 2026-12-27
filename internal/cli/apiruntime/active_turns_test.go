package apiruntime

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestActiveTurnsStateRoundTrip(t *testing.T) {
	t.Setenv("MONOAGENT_DAEMON_HEARTBEAT", filepath.Join(t.TempDir(), "daemon-heartbeat.json"))
	pid := os.Getpid()

	if got := ReadActiveTurns(pid); got != 0 {
		t.Fatalf("initial ReadActiveTurns = %d, want 0", got)
	}
	if err := WriteActiveTurns(pid, 3); err != nil {
		t.Fatalf("WriteActiveTurns: %v", err)
	}
	if got := ReadActiveTurns(pid); got != 3 {
		t.Fatalf("ReadActiveTurns(%d) = %d, want 3", pid, got)
	}
	if got := ReadActiveTurns(pid + 1); got != 0 {
		t.Fatalf("ReadActiveTurns(other) = %d, want 0", got)
	}
	RemoveActiveTurns(pid + 1)
	if got := ReadActiveTurns(pid); got != 3 {
		t.Fatalf("after mismatched remove: got %d, want 3", got)
	}
	RemoveActiveTurns(pid)
	if got := ReadActiveTurns(pid); got != 0 {
		t.Fatalf("after remove: got %d, want 0", got)
	}
}

func TestTrackTurnCountsInFlightRequestsAndPersists(t *testing.T) {
	t.Setenv("MONOAGENT_DAEMON_HEARTBEAT", filepath.Join(t.TempDir(), "daemon-heartbeat.json"))
	rt := &Runtime{}
	rt.EnableTurnTracking()
	defer rt.ClearTurnTracking()

	entered := make(chan struct{})
	release := make(chan struct{})
	h := rt.trackTurn(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))

	done := make(chan struct{})
	go func() {
		defer close(done)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	}()

	<-entered
	if got := rt.ActiveTurns(); got != 1 {
		t.Fatalf("ActiveTurns during request = %d, want 1", got)
	}
	if got := ReadActiveTurns(os.Getpid()); got != 1 {
		t.Fatalf("ReadActiveTurns during request = %d, want 1", got)
	}

	close(release)
	<-done
	if got := rt.ActiveTurns(); got != 0 {
		t.Fatalf("ActiveTurns after request = %d, want 0", got)
	}
	if got := ReadActiveTurns(os.Getpid()); got != 0 {
		t.Fatalf("ReadActiveTurns after request = %d, want 0", got)
	}

	// Non-turn routes (e.g. GET /v1/models) do not increment the counter.
	seen := 0
	hModels := rt.trackTurn(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = rt.ActiveTurns()
		w.WriteHeader(http.StatusOK)
	}))
	hModels.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if seen != 0 {
		t.Fatalf("GET /v1/models counted as active turn: got %d, want 0", seen)
	}
}
