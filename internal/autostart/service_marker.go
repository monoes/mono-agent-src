package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/daemonhb"
)

// ServiceMarkerPath is the path where a daemon started with --service-managed
// records its PID so platforms whose service manager does not expose a main PID
// (Windows Scheduled Tasks) can still verify that the running daemon belongs to
// the registered service. It sits beside daemonhb.Path() so tests that override
// MONOAGENT_DAEMON_HEARTBEAT isolate it automatically.
func ServiceMarkerPath() string {
	return daemonhb.Path() + ".service"
}

// WriteServiceMarker atomically records pid as the service-managed daemon PID.
func WriteServiceMarker(pid int) error {
	path := ServiceMarkerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(strconv.Itoa(pid) + "\n")
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write service marker: %w", werr)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename service marker: %w", err)
	}
	return nil
}

// ReadServiceMarker returns the live PID recorded by a service-managed daemon.
func ReadServiceMarker() (int, bool) {
	b, err := os.ReadFile(ServiceMarkerPath())
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if !daemonhb.ProcessAlive(pid) {
		return 0, false
	}
	return pid, true
}

// RemoveServiceMarker removes the marker file if it still names pid.
func RemoveServiceMarker(pid int) {
	b, err := os.ReadFile(ServiceMarkerPath())
	if err != nil {
		return
	}
	if cur, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && cur == pid {
		_ = os.Remove(ServiceMarkerPath())
	}
}
