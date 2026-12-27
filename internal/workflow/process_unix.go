//go:build !windows

package workflow

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func init() {
	processOwnerAlive = processOwnerAliveUnix
}

// pidReuseSlack absorbs one-second timestamp truncation in SQLite and kernel
// boot-time accounting when comparing a process start time against an
// execution's creation time.
const pidReuseSlack = 5 * time.Second

// processAlive reports whether a process with the given pid is currently running.
// Signal 0 probes for existence without affecting the target; EPERM means the
// process exists but is owned by another user.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// processOwnerAliveUnix reports whether pid is alive and could still be the
// process that owned an execution created at execCreatedAt. It returns false
// for dead processes, Linux zombies, and processes that started after the
// execution was created (PID reuse after a reboot or PID wrap).
func processOwnerAliveUnix(pid int, execCreatedAt time.Time) bool {
	if !processAlive(pid) {
		return false
	}
	if runtime.GOOS == "linux" && isLinuxZombie(pid) {
		return false
	}
	if !execCreatedAt.IsZero() {
		if started, ok := processStartTimeUnix(pid); ok && started.After(execCreatedAt.Add(pidReuseSlack)) {
			return false
		}
	}
	return true
}

func isLinuxZombie(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(stat)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return false
	}
	fields := strings.Fields(s[i+1:])
	return len(fields) > 0 && fields[0] == "Z"
}

func processStartTimeUnix(pid int) (time.Time, bool) {
	if runtime.GOOS == "linux" {
		return linuxProcessStart(pid)
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if err != nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(time.ANSIC, strings.Join(strings.Fields(string(out)), " "), time.Local)
	return t, err == nil
}

func linuxProcessStart(pid int) (time.Time, bool) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return time.Time{}, false
	}
	s := string(stat)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	procStat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(procStat), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, false
			}
			const clockTicksPerSecond = 100
			return time.Unix(boot+ticks/clockTicksPerSecond, 0), true
		}
	}
	return time.Time{}, false
}
