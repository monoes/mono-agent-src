package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServiceMarkerRoundTrip(t *testing.T) {
	hbPath := filepath.Join(t.TempDir(), "daemon-heartbeat.json")
	t.Setenv("MONOAGENT_DAEMON_HEARTBEAT", hbPath)

	if pid, ok := ReadServiceMarker(); ok || pid != 0 {
		t.Fatalf("empty dir: got (%d, %v), want (0, false)", pid, ok)
	}

	myPID := os.Getpid()
	if err := WriteServiceMarker(myPID); err != nil {
		t.Fatalf("WriteServiceMarker: %v", err)
	}
	pid, ok := ReadServiceMarker()
	if !ok || pid != myPID {
		t.Fatalf("ReadServiceMarker = (%d, %v), want (%d, true)", pid, ok, myPID)
	}

	// Removing with a different PID leaves our marker intact.
	RemoveServiceMarker(myPID + 99999)
	if pid, ok := ReadServiceMarker(); !ok || pid != myPID {
		t.Fatalf("after mismatched remove: got (%d, %v), want (%d, true)", pid, ok, myPID)
	}

	RemoveServiceMarker(myPID)
	if pid, ok := ReadServiceMarker(); ok || pid != 0 {
		t.Fatalf("after remove: got (%d, %v), want (0, false)", pid, ok)
	}
}
