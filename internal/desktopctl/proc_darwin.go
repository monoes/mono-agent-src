package desktopctl

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/monoes/mono-agent/internal/procchain"
)

type darwinProcs struct{}

// NewProcs reads processes with sysctl.
func NewProcs() Procs { return darwinProcs{} }

func (darwinProcs) Chain(pid int) []Proc {
	var out []Proc
	for i := 0; i < 64 && pid > 1; i++ {
		k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err != nil || int(k.Proc.P_pid) != pid {
			break
		}
		out = append(out, Proc{PID: pid, Stamp: procchain.Stamp(pid)})
		pid = int(k.Eproc.Ppid)
	}
	return out
}

func (darwinProcs) Args(pid int) ([]string, []string, bool) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, nil, false
	}
	return parseProcArgs(b)
}

// parseProcArgs reads KERN_PROCARGS2: argc, the executable path, padding, argc
// arguments, then the environment.
func parseProcArgs(b []byte) (argv, env []string, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	argc := int(binary.NativeEndian.Uint32(b))
	_, rest, found := bytes.Cut(b[4:], []byte{0})
	if !found {
		return nil, nil, false
	}
	rest = bytes.TrimLeft(rest, "\x00")
	for len(rest) > 0 {
		s, next, _ := bytes.Cut(rest, []byte{0})
		rest = next
		switch {
		case len(argv) < argc:
			argv = append(argv, string(s))
		case len(s) == 0:
			return argv, env, true
		default:
			env = append(env, string(s))
		}
	}
	return argv, env, len(argv) == argc
}

// KeepAwake stops display and idle sleep until released, and never outlives
// this process.
func KeepAwake() (release func()) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "/usr/bin/caffeinate", "-d", "-i", "-w", strconv.Itoa(os.Getpid()))
	if cmd.Start() != nil {
		cancel()
		return func() {}
	}
	go func() { _ = cmd.Wait() }()
	return cancel
}
