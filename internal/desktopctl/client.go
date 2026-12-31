package desktopctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"time"
)

// Client talks to the helper.
type Client struct {
	Socket string
	// Start launches the helper when nothing answers; nil never starts it.
	Start   func() error
	Session string
	// Verify, when set, checks who is on the other end before anything is sent.
	Verify func(net.Conn) error
}

// SessionID separates one agent's observations and lease from another's. It is
// a label, not a credential.
func SessionID() string {
	if t := os.Getenv("MONOAGENT_SESSION_TOKEN"); t != "" {
		s := sha256.Sum256([]byte(t))
		return "s-" + hex.EncodeToString(s[:8])
	}
	return "local"
}

func (c Client) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err == nil || c.Start == nil {
		return conn, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	for range 40 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if conn, err = d.DialContext(ctx, "unix", c.Socket); err == nil {
			break
		}
	}
	return conn, err
}

// Call sends one request. A refusal comes back as *Error.
func (c Client) Call(ctx context.Context, req Request) (Response, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return Response{}, Errorf(CodeUnavailable, "the desktop helper does not answer (run `monoagentcli desktop doctor`): %v", err)
	}
	defer conn.Close()
	if c.Verify != nil {
		if err := c.Verify(conn); err != nil {
			return Response{}, Errorf(CodeUnavailable, "what answers on the helper socket is not the installed helper, so nothing was sent to it: %v", err)
		}
	}
	// A dialog can stay open for two minutes.
	deadline := time.Now().Add(3 * time.Minute)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	req.Version, req.Session = protocolVersion, c.Session
	var res Response
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return res, Errorf(CodeUnavailable, "sending to the helper: %v", err)
	}
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		return res, Errorf(CodeUnavailable, "the helper's answer was lost; if this was an action, look before doing anything again: %v", err)
	}
	if res.Error != nil {
		return res, res.Error
	}
	return res, nil
}
