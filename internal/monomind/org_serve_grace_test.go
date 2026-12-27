//go:build !windows

package monomind

import (
	"os/exec"
	"testing"
	"time"
)

func TestGracefulStopProcessGroupAllowsSigtermExit(t *testing.T) {
	// Spawn a shell process that traps SIGTERM and exits with code 0 after 20ms.
	cmd := exec.Command("sh", "-c", "trap 'exit 0' TERM; while true; do sleep 0.05; done")
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	// Give sh a moment to install its trap.
	time.Sleep(50 * time.Millisecond)

	gracefulStopProcessGroup(cmd, done, 2*time.Second)
	if cmd.ProcessState == nil || !cmd.ProcessState.Exited() || cmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("expected clean exit code 0 via SIGTERM, got ProcessState=%v", cmd.ProcessState)
	}
}
