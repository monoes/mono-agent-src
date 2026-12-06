//go:build linux

package chat

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

type signalNumber = syscall.Signal

type pidfd struct{ fd int }

// pinProcessOS opens a pidfd: the kernel keeps it naming this process, and a signal sent through it
// can never reach another process that got the pid later. Without pidfd_open (a kernel before 5.3)
// the process is not stopped.
func pinProcessOS(pid int) (pinnedProcess, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	switch {
	case err == nil:
		return &pidfd{fd}, nil
	case errors.Is(err, unix.ESRCH):
		return nil, errNoProcess
	}
	return nil, fmt.Errorf("%w: pidfd_open: %v", errCannotPin, err)
}

// alive: only ESRCH means the process is gone; EPERM and anything else it cannot tell keep it alive.
func (p *pidfd) alive() bool {
	return !errors.Is(unix.PidfdSendSignal(p.fd, 0, nil, 0), unix.ESRCH)
}

func (p *pidfd) signal(sig signalNumber) error {
	return unix.PidfdSendSignal(p.fd, sig, nil, 0)
}

func (p *pidfd) pinsPid() bool { return true }
func (p *pidfd) close()        { _ = unix.Close(p.fd) }

// procViewOS reads the process group and start time of pid from /proc/<pid>/stat.
func procViewOS(pid int) (procView, bool) {
	f := procStatFields(pid) // state, ppid, pgrp, … starttime at index 19
	if len(f) < 20 {
		return procView{}, false
	}
	pgrp, err1 := strconv.Atoi(f[2])
	start, err2 := strconv.ParseUint(f[19], 10, 64)
	if err1 != nil || err2 != nil {
		return procView{}, false
	}
	return procView{pgrp: pgrp, start: start}, true
}

// groupCandidatesOS lists the pids /proc shows in process group pgid, other than pgid itself.
func groupCandidatesOS(pgid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == pgid {
			continue
		}
		if v, ok := procViewOS(pid); ok && v.pgrp == pgid {
			out = append(out, pid)
		}
	}
	return out
}
