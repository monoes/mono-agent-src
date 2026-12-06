package chat

import (
	"errors"
	"syscall"
	"time"
)

// An adopted turn (one a previous host started) is not this process's child, so its process group cannot be held the
// way a child's can. Where a process can be pinned by the kernel (a pidfd on Linux), the group is stopped through pins
// instead of by number: the leader is pinned and checked to be the turn's through its pin, and every other process of
// the group is pinned first and only then checked, through its pin, to be in the group. Every signal goes through a pin,
// so a pid reused meanwhile is never signalled, a member that has left the group is not signalled again, and a child
// that ignored SIGTERM is still killed after a leader that exited on it.

// procView is what /proc says of a process now: its process group and its start time (clock ticks since boot).
type procView struct {
	pgrp  int
	start uint64
}

// procViewOf and groupCandidates are seams for tests. groupCandidates lists the pids whose process group reads as pgid
// (other than pgid itself); a candidate is only a lead, checked again through its pin.
var (
	procViewOf      = procViewOS
	groupCandidates = groupCandidatesOS
)

// adoptedGroup is an adopted turn's process group, held through pins.
type adoptedGroup struct {
	pgid    int
	start   uint64 // the leader's start time: a process that started before it is not one of the turn's
	leader  pinnedProcess
	members map[int]pinnedProcess
}

// pinAdoptedGroup pins the turn's leader and checks through the pin that it is the turn's process (its start time reads
// as stamp) and that it leads its own process group. pinned is false where the group cannot be held this way: pinning
// is not available or holds only the number (not Linux, or a kernel without pidfd), the turn is not the leader of its
// own group, or its start time could not be read; the caller then stops the turn as it always did. A nil group with
// pinned true means the pid no longer names the turn: there is nothing to stop.
func pinAdoptedGroup(pid int, stamp string) (g *adoptedGroup, pinned bool) {
	if pid <= 1 || stamp == "" {
		return nil, true
	}
	h, err := pinProcess(pid)
	if errors.Is(err, errNoProcess) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	if !h.pinsPid() {
		h.close()
		return nil, false
	}
	for i := 0; i < signalRetries; i++ {
		now := stampOf(pid)
		v, ok := procViewOf(pid)
		alive := h.alive() // after the reads, so they belong to the pinned process
		switch {
		case !alive || (now != "" && now != stamp):
			h.close()
			return nil, true
		case now == stamp && ok && v.pgrp == pid:
			return &adoptedGroup{pgid: pid, start: v.start, leader: h, members: map[int]pinnedProcess{}}, true
		case now == stamp:
			// not the leader of a group of its own (or its group cannot be read): its group may hold other turns
			h.close()
			return nil, false
		}
		time.Sleep(signalRetryInterval)
	}
	h.close()
	return nil, false
}

// inGroup says the pinned process h, at pid, is in the turn's group now and started no earlier than the turn's leader;
// the read comes before the pin's liveness, so it belongs to the pinned process.
func (g *adoptedGroup) inGroup(pid int, h pinnedProcess) bool {
	v, ok := procViewOf(pid)
	return ok && v.pgrp == g.pgid && v.start >= g.start && h.alive()
}

// anchored says the group's id still names the turn's group: the pinned leader still exists (a pid that names a process,
// a zombie included, is not given to another), or a pinned member is still in the group.
func (g *adoptedGroup) anchored() bool {
	if g.leader.alive() {
		return true
	}
	for pid, h := range g.members {
		if g.inGroup(pid, h) {
			return true
		}
	}
	return false
}

// refresh pins the processes that joined the group since the last look (a child forked meanwhile). What a listing
// found is kept only if the group was still the turn's after it.
func (g *adoptedGroup) refresh() {
	if !g.anchored() {
		return
	}
	found := map[int]pinnedProcess{}
	for _, pid := range groupCandidates(g.pgid) {
		if pid <= 1 || pid == g.pgid || found[pid] != nil {
			continue
		}
		if old := g.members[pid]; old != nil && old.alive() {
			continue
		}
		h, err := pinProcess(pid)
		if err != nil {
			continue
		}
		if !h.pinsPid() || !g.inGroup(pid, h) {
			h.close()
			continue
		}
		found[pid] = h
	}
	if !g.anchored() {
		for _, h := range found {
			h.close()
		}
		return
	}
	for pid, h := range found {
		if old := g.members[pid]; old != nil {
			old.close()
		}
		g.members[pid] = h
	}
}

// signal sends sig through the pins to the leader and to every member still in the group.
func (g *adoptedGroup) signal(sig signalNumber) {
	g.refresh()
	if g.leader.alive() {
		logSignalErr("signal", g.pgid, g.leader.signal(sig))
	}
	for pid, h := range g.members {
		if g.inGroup(pid, h) {
			_ = h.signal(sig)
		}
	}
}

func (g *adoptedGroup) close() {
	g.leader.close()
	for _, h := range g.members {
		h.close()
	}
}

// stopPinned stops the turn's group through pins: SIGTERM, then SIGKILL after the grace. false when the group cannot
// be held that way here (pinAdoptedGroup), and nothing was signalled.
func (t *adoptedTurn) stopPinned() bool {
	g, pinned := pinAdoptedGroup(t.pid, t.stamp)
	if !pinned {
		return false
	}
	if g == nil {
		return true
	}
	defer g.close()
	g.signal(syscall.SIGTERM)
	time.Sleep(hostTurnGrace)
	g.signal(syscall.SIGKILL)
	return true
}
