package chat

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/nodes/browserjev"
)

// runWaitWindow is how long run_workflow waits for the run it started before
// it answers that the run is still going; runReturnMargin is what it leaves
// of the tool call's own deadline to answer in.
const (
	runWaitWindow   = 90 * time.Second
	runReturnMargin = 10 * time.Second
	// runStopGrace is what a run whose turn was stopped gets to end itself
	// before it is killed.
	runStopGrace = 5 * time.Second
	// maxRunLogBytes bounds what is read of the run's output.
	maxRunLogBytes = 4 << 20
)

// chatCallerEnv is the environment of a run a chat tool call starts, marked as
// the chat's: browser.jev holds its form submits on real sites for the user's
// approval.
func chatCallerEnv() []string {
	return append(os.Environ(), browserjev.EnvAICaller+"=chat")
}

// runWindow is how long to wait for a run under ctx: runWaitWindow, less when
// the call's deadline is nearer.
func runWindow(ctx context.Context) time.Duration {
	window := runWaitWindow
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline) - runReturnMargin; left < window {
			window = max(left, time.Until(deadline)/2)
		}
	}
	return window
}

// runDetached starts bin in a session of its own and waits up to window for
// it. A command that ends in time returns its output with finished true and
// its exit error. One still running returns what it has printed with finished
// false, and goes on after this call and after this process. When ctx ends
// first (the turn was stopped) the command is stopped. A package var so tests
// can stub the process.
var runDetached = func(ctx context.Context, window time.Duration, bin string, args ...string) (out []byte, finished bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	log, err := os.CreateTemp("", "monoagent-chat-run-*.log")
	if err != nil {
		return nil, false, fmt.Errorf("run output file: %w", err)
	}
	// A running command keeps its own handle on the file. Where an open file
	// cannot be removed (Windows), it stays in the temp folder.
	defer func() {
		_ = log.Close()
		_ = os.Remove(log.Name())
	}()
	cmd := exec.Command(bin, args...)
	cmd.Env = chatCallerEnv()
	cmd.Stdout, cmd.Stderr = log, log
	if err := clicore.DetachStart(cmd); err != nil {
		return nil, false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// ReadAt leaves the offset the command writes at alone.
	read := func() []byte {
		b, _ := io.ReadAll(io.NewSectionReader(log, 0, maxRunLogBytes))
		return b
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case err := <-done:
		return read(), true, err
	case <-timer.C:
		return read(), false, nil
	case <-ctx.Done():
		stopRun(cmd.Process, done)
		return read(), false, ctx.Err()
	}
}

// stopRun asks the run to stop, so that it records itself as cancelled, and
// kills it if it has not ended within runStopGrace.
func stopRun(p *os.Process, done <-chan error) {
	// Windows cannot signal another process.
	if runtime.GOOS != "windows" && p.Signal(os.Interrupt) == nil {
		select {
		case <-done:
			return
		case <-time.After(runStopGrace):
		}
	}
	_ = p.Kill()
	<-done
}
