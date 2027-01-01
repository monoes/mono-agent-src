package vmbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Cmd is one run of a program: arguments only, never a shell line.
type Cmd struct {
	Args           []string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Runner runs the `container` program (a fake in tests).
type Runner interface {
	Run(ctx context.Context, c Cmd) error
}

type execRunner struct{ bin string }

func (r execRunner) Run(ctx context.Context, c Cmd) error {
	cmd := exec.CommandContext(ctx, r.bin, c.Args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	var tail bytes.Buffer
	if c.Stderr == nil {
		cmd.Stderr = &head{&tail}
	}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(tail.String()))
	}
	return nil
}

// head keeps the start of an error stream and drops the rest.
type head struct{ b *bytes.Buffer }

func (h *head) Write(p []byte) (int, error) {
	h.b.Write(p[:min(len(p), max(0, 4096-h.b.Len()))])
	return len(p), nil
}

// InstallSteps is what a user does once; monoagent installs nothing itself.
const InstallSteps = `Apple's container tool is needed (Apple silicon; macOS 26 or later for isolated networks):
  1. Download the signed installer package from https://github.com/apple/container/releases and open it (asks for an admin password).
  2. container system start        (answer yes to install the Linux kernel on first run)
  3. monoagentcli desktop vm build (downloads Debian and packages; takes some minutes)
  4. monoagentcli desktop vm up    (add --allow example.com to let the VM reach a site)`

// NewRunner finds the installed `container` program.
func NewRunner() (Runner, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("the desktop VM only runs on macOS")
	}
	const installed = "/usr/local/bin/container" // where Apple's package puts it
	if _, err := os.Stat(installed); err != nil {
		return nil, errors.New("`container` is not installed.\n" + InstallSteps)
	}
	return execRunner{installed}, nil
}

// capped keeps at most left bytes and fails beyond that.
type capped struct {
	w    io.Writer
	left int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.left {
		c.over = true
		return 0, errors.New("output too large")
	}
	c.left -= len(p)
	return c.w.Write(p)
}

// output runs args and returns at most max bytes of stdout.
func output(ctx context.Context, r Runner, max int, stdin io.Reader, args ...string) ([]byte, error) {
	var buf bytes.Buffer
	w := &capped{w: &buf, left: max}
	err := r.Run(ctx, Cmd{Args: args, Stdin: stdin, Stdout: w})
	if w.over {
		err = errors.New("output too large")
	}
	return buf.Bytes(), err
}

// execArgs runs argv inside the VM.
func execArgs(name string, interactive bool, argv ...string) []string {
	args := []string{"exec"}
	if interactive {
		args = append(args, "--interactive")
	}
	return append(append(args, name), argv...)
}
