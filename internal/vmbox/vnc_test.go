package vmbox

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
)

func TestTunnelIsLoopbackPasswordedAndViewOnly(t *testing.T) {
	for _, view := range []bool{true, false} {
		f := &fake{on: func(a []string, out io.Writer) error {
			if strings.Contains(strings.Join(a, " "), "x11vnc -inetd") {
				_, _ = io.WriteString(out, "RFB")
			}
			return nil
		}}
		ctx, cancel := context.WithCancel(context.Background())
		tun, err := Watch(ctx, f, "vm", view)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tun.Addr, "127.0.0.1:") || len(tun.Password) != 8 {
			t.Fatal(tun.Addr, tun.Password)
		}
		i := f.index(t, "exec --interactive vm tee ")
		if strings.TrimSpace(f.stdin[i]) != tun.Password || has(f.lines(), tun.Password) {
			t.Fatal("the password goes on stdin only")
		}
		done := make(chan error, 1)
		go func() { done <- tun.Serve() }()
		c, err := net.Dial("tcp", tun.Addr)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(c)
		_ = c.Close()
		cancel()
		<-done
		line := f.lines()[f.index(t, "exec --interactive vm x11vnc -inetd")]
		if string(b) != "RFB" || strings.Contains(line, "-viewonly") != view {
			t.Fatal(string(b), line)
		}
	}
}
