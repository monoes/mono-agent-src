//go:build !windows

package monomind

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestExecKillsProcessGroupAfterWait verifies issue #1968: when monomind exits
// on its own (e.g. timeout, error, or normal exit) or exits quickly on cancel
// before KillGrace elapses, leaving behind a descendant (such as agy) that
// ignores SIGTERM, Exec still kills the child's process group after cmd.Wait
// returns so no process in that group survives as an orphan.
func TestExecKillsProcessGroupAfterWait(t *testing.T) {
	readPID := func(t *testing.T, path string) int {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read grandchild pid file: %v", err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || pid <= 0 {
			t.Fatalf("invalid grandchild pid %q: %v", string(raw), err)
		}
		return pid
	}

	assertProcessGroupGone := func(t *testing.T, pgid, grandchildPID int) {
		t.Helper()
		assertGroupReaped(t, []int{grandchildPID})
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			err := syscall.Kill(-pgid, 0)
			if errors.Is(err, syscall.ESRCH) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		t.Fatalf("process group %d still has surviving members after Exec returned", pgid)
	}

	t.Run("child exits on timeout leaving SIGTERM-ignoring grandchild", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
		// Simulate monomind spawning an agy-like grandchild that ignores
		// SIGTERM and does not hold monomind's stdout pipe open, then timing
		// out: sending SIGTERM to the grandchild and exiting immediately.
		bin := writeInlineFakeBin(t, `
if [ "$1" != "agent" ]; then exit 0; fi
sh -c 'trap "" TERM; echo $$ > "$1"; exec sleep 60' _ "`+pidFile+`" </dev/null >/dev/null 2>&1 &
while [ ! -s "`+pidFile+`" ]; do sleep 0.02; done
kill -TERM "$(cat "`+pidFile+`")" 2>/dev/null || true
echo '{"v":1,"type":"error","code":"timeout","fatal":true,"message":"timed out"}'
echo '{"v":1,"type":"done","exit_code":124}'
exit 124
`)

		var pgid int
		res, err := Exec(context.Background(), ExecOptions{
			Bin:     bin,
			Runtime: "antigravity",
			Prompt:  "hello",
			Timeout: 200 * time.Millisecond,
			OnStart: func(pid int) { pgid = pid },
		}, nil)
		if err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if res == nil || res.ExitCode != 124 {
			t.Fatalf("TurnResult = %+v, want exit code 124", res)
		}
		if pgid <= 0 {
			t.Fatalf("OnStart did not record child pid (got %d)", pgid)
		}
		grandchildPID := readPID(t, pidFile)
		assertProcessGroupGone(t, pgid, grandchildPID)
	})

	t.Run("parent exits quickly on cancel before KillGrace leaving SIGTERM-ignoring grandchild", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
		started := make(chan struct{}, 1)
		// Simulate monomind receiving cancel/stdin EOF, sending SIGTERM to the
		// grandchild (which ignores it), and exiting immediately — well before
		// KillGrace would fire.
		bin := writeInlineFakeBin(t, `
if [ "$1" != "agent" ]; then exit 0; fi
sh -c 'trap "" TERM; echo $$ > "$1"; exec sleep 60' _ "`+pidFile+`" </dev/null >/dev/null 2>&1 &
while [ ! -s "`+pidFile+`" ]; do sleep 0.02; done
echo '{"v":1,"type":"start","runtime":"antigravity","cwd":"/tmp","pid":1}'
# Wait for cancel frame or stdin EOF, then SIGTERM grandchild and exit immediately.
read _line || true
kill -TERM "$(cat "`+pidFile+`")" 2>/dev/null || true
exit 130
`)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var pgid int
		res, err := Exec(ctx, ExecOptions{
			Bin:     bin,
			Runtime: "antigravity",
			Prompt:  "hello",
			OnStart: func(pid int) { pgid = pid },
		}, func(ev Event) {
			if ev.Type == EventStart {
				select {
				case started <- struct{}{}:
					cancel()
				default:
				}
			}
		})
		if err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if res == nil {
			t.Fatal("Exec returned nil TurnResult")
		}
		if pgid <= 0 {
			t.Fatalf("OnStart did not record child pid (got %d)", pgid)
		}
		grandchildPID := readPID(t, pidFile)
		assertProcessGroupGone(t, pgid, grandchildPID)
	})
}
