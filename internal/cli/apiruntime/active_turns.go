package apiruntime

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/daemonhb"
)

// ActiveTurnsState is the on-disk record of in-flight OpenAI-compatible API
// turns served by the daemon, read by `monoagentcli update` so an update never
// restarts the daemon in the middle of an active API turn.
type ActiveTurnsState struct {
	PID         int `json:"pid"`
	ActiveTurns int `json:"active_turns"`
}

// ActiveTurnsPath sits beside daemonhb.Path() so tests overriding
// MONOAGENT_DAEMON_HEARTBEAT isolate it automatically.
func ActiveTurnsPath() string {
	return daemonhb.Path() + ".api-turns"
}

// WriteActiveTurns atomically writes the daemon's current active API turn count.
func WriteActiveTurns(pid, count int) error {
	if count < 0 {
		count = 0
	}
	path := ActiveTurnsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(ActiveTurnsState{PID: pid, ActiveTurns: count})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(b)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return werr
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// RemoveActiveTurns removes the state file if it still names pid.
func RemoveActiveTurns(pid int) {
	b, err := os.ReadFile(ActiveTurnsPath())
	if err != nil {
		return
	}
	var st ActiveTurnsState
	if json.Unmarshal(b, &st) == nil && st.PID == pid {
		_ = os.Remove(ActiveTurnsPath())
	}
}

// ReadActiveTurns returns the number of active API turns recorded for pid, or 0
// when no file exists, it is unreadable, or it belongs to another process.
func ReadActiveTurns(pid int) int {
	if pid <= 0 {
		return 0
	}
	b, err := os.ReadFile(ActiveTurnsPath())
	if err != nil {
		return 0
	}
	var st ActiveTurnsState
	if err := json.Unmarshal(b, &st); err != nil || st.PID != pid || st.ActiveTurns <= 0 {
		return 0
	}
	return st.ActiveTurns
}
