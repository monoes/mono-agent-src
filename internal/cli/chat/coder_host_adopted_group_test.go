package chat

import (
	"fmt"
	"syscall"
	"testing"
	"time"
)

// Signals are recorded by number: 15 is SIGTERM, 9 is SIGKILL.

// groupTable is a fake process table for the pinned group stop: each pid names one process now, a pin holds the
// process (not the number), and every signal sent through a pin is recorded with the process it reached.
type groupTable struct {
	procs     map[int]*tableProc
	sent      []string
	beforePin func(pid int) // runs as a pid is pinned (a pid reused between the listing and the pin)
}

type tableProc struct {
	name     string
	pgrp     int
	start    uint64
	stamp    string
	gone     bool
	onSignal func(sig signalNumber)
}

type tablePin struct {
	tab *groupTable
	p   *tableProc
}

func (h *tablePin) alive() bool   { return !h.p.gone }
func (h *tablePin) pinsPid() bool { return true }
func (h *tablePin) close()        {}
func (h *tablePin) signal(sig signalNumber) error {
	if h.p.gone {
		return syscall.ESRCH
	}
	h.tab.sent = append(h.tab.sent, fmt.Sprintf("%s:%d", h.p.name, int(sig)))
	if h.p.onSignal != nil {
		h.p.onSignal(sig)
	}
	return nil
}

func (tab *groupTable) live(pid int) *tableProc {
	if p := tab.procs[pid]; p != nil && !p.gone {
		return p
	}
	return nil
}

// install points the seams of the pinned stop at the table for the test.
func (tab *groupTable) install(t *testing.T) {
	t.Helper()
	oldPin, oldView, oldList, oldStamp := pinProcess, procViewOf, groupCandidates, stampOf
	oldGrace, oldInterval := hostTurnGrace, signalRetryInterval
	t.Cleanup(func() {
		pinProcess, procViewOf, groupCandidates, stampOf = oldPin, oldView, oldList, oldStamp
		hostTurnGrace, signalRetryInterval = oldGrace, oldInterval
	})
	hostTurnGrace, signalRetryInterval = time.Millisecond, time.Millisecond
	pinProcess = func(pid int) (pinnedProcess, error) {
		if tab.beforePin != nil {
			tab.beforePin(pid)
		}
		p := tab.live(pid)
		if p == nil {
			return nil, errNoProcess
		}
		return &tablePin{tab, p}, nil
	}
	procViewOf = func(pid int) (procView, bool) {
		if p := tab.live(pid); p != nil {
			return procView{pgrp: p.pgrp, start: p.start}, true
		}
		return procView{}, false
	}
	groupCandidates = func(pgid int) []int {
		var out []int
		for pid, p := range tab.procs {
			if !p.gone && p.pgrp == pgid && pid != pgid {
				out = append(out, pid)
			}
		}
		return out
	}
	stampOf = func(pid int) string {
		if p := tab.live(pid); p != nil {
			return p.stamp
		}
		return ""
	}
}

func (tab *groupTable) got(t *testing.T, want ...string) {
	t.Helper()
	if fmt.Sprint(tab.sent) != fmt.Sprint(want) {
		t.Errorf("signals sent through pins: %v, want %v", tab.sent, want)
	}
}

// numberPin holds only a number, as a pin does where the kernel has no handle for a process.
type numberPin struct{}

func (numberPin) alive() bool               { return true }
func (numberPin) signal(signalNumber) error { return nil }
func (numberPin) pinsPid() bool             { return false }
func (numberPin) close()                    {}

// The case of issue 1888: the leader exits on SIGTERM, a child in its group ignores it. After the grace the child is
// killed through its pin; a process in another group is never signalled.
func TestPinnedAdoptedStopKillsAChildThatOutlivedItsLeader(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	leader := &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	leader.onSignal = func(signalNumber) { leader.gone = true }
	tab.procs[500] = leader
	tab.procs[501] = &tableProc{name: "child", pgrp: 500, start: 11}
	tab.procs[600] = &tableProc{name: "stranger", pgrp: 600, start: 12}
	tab.install(t)

	if !(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned() {
		t.Fatal("the pinned stop did not take the turn")
	}
	tab.got(t, "leader:15", "child:15", "child:9")
}

// A pid listed in the group but reused by another process before it is pinned: the pin holds the new process, whose
// group (read through the pin) is not the turn's, so it is never signalled.
func TestPinnedAdoptedStopSkipsAPidReusedBeforeItsPin(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	tab.procs[500] = &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	tab.procs[501] = &tableProc{name: "member", pgrp: 500, start: 11}
	tab.beforePin = func(pid int) {
		if pid == 501 && tab.procs[501].name == "member" {
			tab.procs[501].gone = true
			tab.procs[501] = &tableProc{name: "reused", pgrp: 777, start: 20}
		}
	}
	tab.install(t)

	if !(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned() {
		t.Fatal("the pinned stop did not take the turn")
	}
	tab.got(t, "leader:15", "leader:9")
}

// A process that reads as in the group but started before the turn's leader is not one of the turn's.
func TestPinnedAdoptedStopSkipsAProcessOlderThanTheLeader(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	tab.procs[500] = &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	tab.procs[501] = &tableProc{name: "older", pgrp: 500, start: 9}
	tab.install(t)

	(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned()
	tab.got(t, "leader:15", "leader:9")
}

// A member that leaves the group after the SIGTERM is not killed after the grace.
func TestPinnedAdoptedStopSparesAMemberThatLeftTheGroup(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	tab.procs[500] = &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	left := &tableProc{name: "left", pgrp: 500, start: 11}
	left.onSignal = func(signalNumber) { left.pgrp = 900 }
	tab.procs[501] = left
	tab.install(t)

	(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned()
	tab.got(t, "leader:15", "left:15", "leader:9")
}

// A child forked into the group during the grace (the leader still runs) is killed with it, as the number-based kill
// of the group did.
func TestPinnedAdoptedStopKillsAChildForkedDuringTheGrace(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	leader := &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	leader.onSignal = func(sig signalNumber) {
		if sig == syscall.SIGTERM {
			tab.procs[502] = &tableProc{name: "late", pgrp: 500, start: 13}
		}
	}
	tab.procs[500] = leader
	tab.install(t)

	(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned()
	tab.got(t, "leader:15", "leader:9", "late:9")
}

// Once the leader is gone and no pinned member is left in the group, the group's id may name another group: what a
// later listing finds there is not signalled.
func TestPinnedAdoptedStopTrustsNoListingAfterTheGroupEnded(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	leader := &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
	leader.onSignal = func(signalNumber) {
		leader.gone = true
		tab.procs[503] = &tableProc{name: "newgroup", pgrp: 500, start: 30}
	}
	tab.procs[500] = leader
	tab.install(t)

	(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned()
	tab.got(t, "leader:15")
}

// A pid that names another process (a different start time) is not the turn: nothing is signalled, and the stop is
// not handed to the number-based path either.
func TestPinnedAdoptedStopLeavesAPidThatIsNoLongerTheTurn(t *testing.T) {
	tab := &groupTable{procs: map[int]*tableProc{}}
	tab.procs[500] = &tableProc{name: "other", pgrp: 500, start: 40, stamp: "start:40@b"}
	tab.install(t)

	if !(&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned() {
		t.Fatal("a pid that is no longer the turn went to the number-based stop")
	}
	tab.got(t)
}

// Where the group cannot be held through pins, the stop is left to the number-based path, unchanged: no pin at all,
// a pin that holds only the number, or a turn that does not lead a group of its own (its group may hold other turns).
func TestPinnedAdoptedStopFallsBackWhereTheGroupCannotBePinned(t *testing.T) {
	for name, setup := range map[string]func(tab *groupTable){
		"pinning unsupported": func(*groupTable) {
			pinProcess = func(int) (pinnedProcess, error) { return nil, errCannotPin }
		},
		"pin holds only the number": func(*groupTable) {
			pinProcess = func(int) (pinnedProcess, error) { return numberPin{}, nil }
		},
		"not the leader of its own group": func(tab *groupTable) {
			tab.procs[500].pgrp = 400
		},
	} {
		t.Run(name, func(t *testing.T) {
			tab := &groupTable{procs: map[int]*tableProc{}}
			tab.procs[500] = &tableProc{name: "leader", pgrp: 500, start: 10, stamp: "start:10@b"}
			tab.install(t)
			setup(tab)
			if (&adoptedTurn{pid: 500, stamp: "start:10@b"}).stopPinned() {
				t.Error("the pinned stop took a turn whose group it cannot hold")
			}
			tab.got(t)
		})
	}
}
