package chat

import (
	"errors"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// DesktopKeeperPID starts the coder host when none runs and returns its pid: the
// process that keeps an open-ended run's desktop grant.
func DesktopKeeperPID(cfg *Deps) (int, error) {
	if err := ensureHost(cfg); err != nil {
		return 0, err
	}
	// host.json is written right after the lock is taken.
	info, ok := readHostInfo(cfg)
	if !ok || info.PID <= 1 {
		return 0, errors.New("the running coder host cannot be read")
	}
	if !info.DesktopKeeper {
		return 0, errors.New("the running coder host is older than this program: run `monoagentcli coder host stop`")
	}
	return info.PID, nil
}

// OnTurnProcess calls fn for every turn process the host starts, once it is
// recorded. It changes nothing about the start.
func OnTurnProcess(h *coderhost.Host, fn func(profileID, conversationID string, pid int)) {
	g, ok := h.L.(*gatedLauncher)
	if !ok {
		return
	}
	for _, l := range []coderhost.Launcher{g.inner, g.bound} {
		if e, ok := l.(*execLauncher); ok {
			prev := e.onProcess
			e.onProcess = func(p, c, turn string, pid int, stamp string, bound bool) error {
				if prev != nil {
					if err := prev(p, c, turn, pid, stamp, bound); err != nil {
						return err
					}
				}
				fn(p, c, pid)
				return nil
			}
		}
	}
}
