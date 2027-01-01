package vmbox

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

// fake is a scripted `container` command.
type fake struct {
	mu    sync.Mutex
	calls [][]string
	stdin []string
	// on answers a call; nil means success with no output.
	on func(args []string, out io.Writer) error
}

func (f *fake) Run(_ context.Context, c Cmd) error {
	in := ""
	// A VNC connection never ends on its own: leave it unread.
	if c.Stdin != nil && !strings.Contains(strings.Join(c.Args, " "), "x11vnc -inetd") {
		b, _ := io.ReadAll(c.Stdin)
		in = string(b)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c.Args)
	f.stdin = append(f.stdin, in)
	out := c.Stdout
	if out == nil {
		out = io.Discard
	}
	if f.on != nil {
		return f.on(c.Args, out)
	}
	return nil
}

func (f *fake) lines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func (f *fake) index(t *testing.T, prefix string) int {
	t.Helper()
	for i, l := range f.lines() {
		if strings.HasPrefix(l, prefix) {
			return i
		}
	}
	t.Fatalf("no call %q in:\n%s", prefix, strings.Join(f.lines(), "\n"))
	return -1
}

func has(lines []string, part string) bool {
	for _, l := range lines {
		if strings.Contains(l, part) {
			return true
		}
	}
	return false
}

var errBoom = errors.New("boom")

// healthy answers like a working `container` on an isolated network.
func healthy(args []string, out io.Writer) error {
	line := strings.Join(args, " ")
	switch {
	case strings.HasPrefix(line, "network inspect"):
		_, _ = io.WriteString(out, `[{"id":"n","status":{"ipv4Gateway":"127.0.0.1","ipv4Subnet":"127.0.0.0/8"}}]`)
	case strings.Contains(line, " vm-probe tcp 127.0.0.1 "):
		_, _ = io.WriteString(out, "reachable\n")
	case strings.Contains(line, " vm-probe "):
		_, _ = io.WriteString(out, "blocked\n")
	case strings.HasPrefix(line, "list "), strings.HasPrefix(line, "network list"):
		_, _ = io.WriteString(out, `[]`)
	}
	return nil
}
