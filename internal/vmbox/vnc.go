package vmbox

import (
	"context"
	"crypto/rand"
	"io"
	"math/big"
	"net"
	"strings"
)

// Tunnel is a loopback VNC port carried over `container exec`: the VM listens
// on nothing, and x11vnc itself enforces view-only and the password.
type Tunnel struct {
	Addr, Password string

	ctx      context.Context
	listener net.Listener
	runner   Runner
	args     []string
}

func password() (string, error) {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8) // VNC authentication uses 8 characters
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			return "", err
		}
		b[i] = chars[n.Int64()]
	}
	return string(b), nil
}

// Watch opens a tunnel; with viewOnly false the viewer controls the VM.
func Watch(ctx context.Context, r Runner, name string, viewOnly bool) (*Tunnel, error) {
	pw, err := password()
	if err != nil {
		return nil, err
	}
	file := "/tmp/vncpass-control"
	if viewOnly {
		file = "/tmp/vncpass-view"
	}
	if err := r.Run(ctx, Cmd{Args: execArgs(name, true, "tee", file), Stdin: strings.NewReader(pw + "\n"), Stdout: io.Discard}); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	argv := []string{"x11vnc", "-inetd", "-display", ":99", "-passwdfile", file, "-quiet", "-o", "/tmp/x11vnc.log"}
	if viewOnly {
		argv = append(argv, "-viewonly")
	}
	return &Tunnel{Addr: l.Addr().String(), Password: pw, ctx: ctx, listener: l, runner: r, args: execArgs(name, true, argv...)}, nil
}

// Serve carries one viewer at a time until ctx ends.
func (t *Tunnel) Serve() error {
	stop := context.AfterFunc(t.ctx, func() { _ = t.listener.Close() })
	defer stop()
	for {
		c, err := t.listener.Accept()
		if err != nil {
			if t.ctx.Err() != nil {
				return nil
			}
			return err
		}
		_ = t.runner.Run(t.ctx, Cmd{Args: t.args, Stdin: c, Stdout: c})
		_ = c.Close()
	}
}
