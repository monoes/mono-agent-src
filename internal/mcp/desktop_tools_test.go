package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

func desktopServer(t *testing.T) (*Server, *desktoptest.Driver) {
	t.Helper()
	b, drv, _ := desktoptest.Broker(t)
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := desktopctl.Listen(sock)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	go b.Serve(context.Background(), l)
	return NewServer(Options{AllowMutations: true, DesktopClient: func(bool) (desktopctl.Client, error) {
		return desktopctl.Client{Socket: sock, Session: "local"}, nil
	}}), drv
}

func TestDesktopSeeReturnsAnImageBlock(t *testing.T) {
	s, _ := desktopServer(t)
	ctx, sink := withImageSink(context.Background())
	out, _, err := callToolResult(ctx, s, "desktop_see", json.RawMessage(`{"app":"Notes","screenshot":true}`))
	if err != nil || !strings.Contains(out, "New Note") {
		t.Fatal(out, err)
	}
	if len(sink.blocks) != 1 {
		t.Fatal("no image block")
	}
	b, err := json.Marshal(sink.blocks[0])
	if err != nil || !strings.Contains(string(b), `"mimeType":"image/png"`) || strings.Contains(string(b), `"text"`) {
		t.Fatal(string(b), err)
	}
}

func TestDesktopActNeedsMutationsAndStopDoesNot(t *testing.T) {
	s, drv := desktopServer(t)
	s.opts.AllowMutations = false
	_, err := callTool(context.Background(), s, "desktop_act", json.RawMessage(`{"action":"press","key":"tab"}`))
	if err == nil || len(drv.Acted) != 0 {
		t.Fatal("acted without --allow-mutations")
	}
	if _, err := callTool(context.Background(), s, "desktop_stop", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := callTool(context.Background(), s, "desktop_see", json.RawMessage(`{"app":"Notes"}`)); err == nil {
		t.Fatal("seen after stop")
	}
}
