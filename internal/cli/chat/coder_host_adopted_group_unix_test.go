//go:build !windows

package chat

import (
	"os/exec"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"testing"
	"time"
)

// recordingPin passes everything to the real pin and records each signal sent through it.
type recordingPin struct {
	pinnedProcess
	pid int
	rec func(pid int, sig signalNumber)
}

func (p *recordingPin) signal(sig signalNumber) error {
	p.rec(p.pid, sig)
	return p.pinnedProcess.signal(sig)
}

// issue 1888 on a real process table: the adopted turn's leader exits on SIGTERM and leaves a child in its group that
// ignores it. After the grace the child is killed through its pin. Nothing else is signalled: not a process in a group
// of its own, and not a child of the turn that left the group (setsid) before the stop.
func TestAdoptedTurnStopKillsAChildThatIgnoredTerm(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the group is held through pidfds and listed from /proc")
	}
	left := "" // a child of the turn that leaves the group, where setsid(1) exists
	if _, err := exec.LookPath("setsid"); err == nil {
		left = "setsid sleep 60 & "
	}
	leader := exec.Command("sh", "-c", `trap 'exit 0' TERM; (trap '' TERM; exec sleep 60) & `+left+` wait`)
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := make(chan struct{})
	go func() { leader.Wait(); close(reaped) }()
	lpid := leader.Process.Pid
	var kid, gone int
	t.Cleanup(func() {
		syscall.Kill(-lpid, syscall.SIGKILL)
		if gone > 0 {
			syscall.Kill(gone, syscall.SIGKILL)
		}
		<-reaped
	})
	decoy := exec.Command("sleep", "60")
	decoy.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := decoy.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { decoy.Process.Kill(); decoy.Wait() })

	// Look until the shell's children have settled: one in its group and, with setsid, one that left it.
	for i := 0; i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
		var in, out []int
		for _, c := range childrenOf(lpid) {
			if v, ok := procViewOS(c); ok && v.pgrp == lpid {
				in = append(in, c)
			} else if ok {
				out = append(out, c)
			}
		}
		if len(in) == 1 && (left == "" || len(out) == 1) {
			kid = in[0]
			if len(out) == 1 {
				gone = out[0]
			}
			break
		}
	}
	if kid == 0 {
		t.Fatal("the leader's children did not settle")
	}
	// Give the shell time to install its trap, then adopt it the way a restarted host would.
	time.Sleep(200 * time.Millisecond)
	stamp := stampOf(lpid)
	if stamp == "" {
		t.Skip("no process start times here")
	}
	var mu sync.Mutex
	signalled := map[int][]signalNumber{}
	oldPin, oldGrace := pinProcess, hostTurnGrace
	pinProcess = func(pid int) (pinnedProcess, error) {
		h, err := oldPin(pid)
		if err != nil {
			return nil, err
		}
		return &recordingPin{h, pid, func(pid int, sig signalNumber) {
			mu.Lock()
			signalled[pid] = append(signalled[pid], sig)
			mu.Unlock()
		}}, nil
	}
	hostTurnGrace = 300 * time.Millisecond
	t.Cleanup(func() { pinProcess, hostTurnGrace = oldPin, oldGrace })
	turn := &adoptedTurn{pid: lpid, stamp: stamp}
	turn.Stop()
	turn.bg.Wait()

	waitUntil(t, "the child that ignored SIGTERM to be killed", func() bool { return !processAliveNotZombie(kid) })
	if !processAliveNotZombie(decoy.Process.Pid) {
		t.Error("a process in a group of its own was killed")
	}
	if gone > 0 && !processAliveNotZombie(gone) {
		t.Error("a child that left the group before the stop was killed")
	}
	mu.Lock()
	defer mu.Unlock()
	var pids []int
	for pid := range signalled {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	want := []int{lpid, kid}
	sort.Ints(want)
	if len(pids) != 2 || pids[0] != want[0] || pids[1] != want[1] {
		t.Errorf("signalled %v (%v), want only the leader %d and its child %d", pids, signalled, lpid, kid)
	}
	if s := signalled[kid]; len(s) != 2 || s[1] != syscall.SIGKILL {
		t.Errorf("the child got %v, want SIGTERM then SIGKILL", s)
	}
}

// processAliveNotZombie says the process runs: a zombie waiting to be reaped has ended.
func processAliveNotZombie(pid int) bool { return processAlive(pid) && procStateLetter(pid) != 'Z' }
