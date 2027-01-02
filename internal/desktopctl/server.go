package desktopctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Listen opens the helper socket, private to the user. A socket somebody still
// answers on is left alone.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, errors.New("a helper is already running")
	}
	// Windows does not mark a socket file as one.
	if fi, err := os.Lstat(path); err == nil && (fi.Mode()&os.ModeSocket != 0 || runtime.GOOS == "windows") {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Serve answers requests on l until it is closed.
func (b *Broker) Serve(ctx context.Context, l net.Listener) error {
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go b.serveOne(ctx, conn)
	}
}

func (b *Broker) serveOne(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	c, err := peerOf(conn)
	if err != nil || c.UID != os.Getuid() {
		return
	}
	var req Request
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&req); err != nil {
		return
	}
	c.Session = req.Session
	// A caller that goes away takes its pending question and action with it.
	_ = conn.SetReadDeadline(time.Time{})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = conn.Read(make([]byte, 1))
		cancel()
	}()
	_ = json.NewEncoder(conn).Encode(b.Handle(ctx, c, req))
}

// Handle carries out one request for a caller the transport identified.
func (b *Broker) Handle(ctx context.Context, c Caller, req Request) (res Response) {
	c, op, err := b.vmCall(c, req.Op)
	switch {
	case err != nil && req.Version == protocolVersion:
	case req.Version != protocolVersion:
		err = Errorf(CodeInvalid, "this helper speaks protocol %d, the client %d: update both", protocolVersion, req.Version)
	case op == OpStatus:
		res.Status = b.Status(ctx, c)
	case op == OpApps:
		res.Apps, err = b.Apps(ctx, c)
	case op == OpRequest:
		res.Apps, err = b.Ask(ctx, c, req.Ask)
	case op == OpSee:
		res.View, err = b.See(ctx, c, req.See)
	case op == OpWatch:
		res.Watched, err = b.Watch(ctx, c, req.Watch)
	case op == OpAct:
		res.Result, err = b.Act(ctx, c, req.Act)
	case op == OpStop:
		err = b.Stop(c)
	case op == OpResume:
		err = b.Resume(ctx, c)
	case op == OpRestrict:
		err = b.Restrict(c, req.Limit)
	case op == OpRunGrant:
		res.Grant, err = b.runGrant(ctx, c, req.Grant)
	case op == OpHistory:
		if b.History == nil {
			err = Errorf(CodeInvalid, "this helper keeps no run history")
		} else {
			res.History = b.History(c)
		}
	case op == OpRegister:
		err = b.driver(c).RequestPermissions(ctx)
		if b.OnRegister != nil {
			b.OnRegister()
		}
	default:
		err = Errorf(CodeInvalid, "unknown operation %q", op)
	}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Code: CodeDriver, Msg: fmt.Sprint(err)}
		}
		return Response{Error: e}
	}
	res.OK = true
	return res
}
