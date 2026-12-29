package extension

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/monoes/mono-agent/internal/capture"
	"github.com/rs/zerolog"
)

func TestUnsolicitedCaptureSendsAckAndDeduplicates(t *testing.T) {
	srv := NewServer("127.0.0.1:0", zerolog.Nop())
	srv.SetCaptureInbox(t.TempDir())

	var writes atomic.Int32
	wroteCh := make(chan struct{}, 4)
	srv.OnCapture(func(res *capture.Result, err error) {
		if err == nil {
			writes.Add(1)
			wroteCh <- struct{}{}
		}
	})

	// Spin up a loopback websocket pair so extConn.writeJSON delivers real frames.
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverConnCh := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			serverConnCh <- c
		}
	}))
	t.Cleanup(ts.Close)

	clientWS, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = clientWS.Close() })
	serverWS := <-serverConnCh
	t.Cleanup(func() { _ = serverWS.Close() })

	ec := newExtConn(serverWS, authFrame{Instance: "inst-1"}, time.Now())

	// 1. Valid unsolicited capture → capture_ack success: true.
	validResp := &Response{
		ID:      "cap-1",
		Type:    CmdPageCapture,
		Success: true,
		Data: map[string]interface{}{
			"meta": map[string]interface{}{
				"url":   "https://example.com/a",
				"title": "Example A",
			},
			"artifacts": []interface{}{
				map[string]interface{}{
					"name":     "readable.md",
					"mime":     "text/markdown",
					"encoding": "utf8",
					"content":  "# Hello",
				},
			},
		},
	}
	srv.acceptUnsolicitedCapture(ec, validResp)

	_ = clientWS.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := clientWS.ReadMessage()
	if err != nil {
		t.Fatalf("read ack 1: %v", err)
	}
	var ack1 Response
	if err := json.Unmarshal(raw, &ack1); err != nil {
		t.Fatalf("unmarshal ack 1: %v", err)
	}
	if ack1.Type != captureAckType || ack1.ID != "cap-1" || !ack1.Success {
		t.Fatalf("unexpected ack 1: %+v", ack1)
	}
	select {
	case <-wroteCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OnCapture callback after ack 1")
	}

	// 2. Duplicate resend of cap-1 → dropped (no second write) and still acked.
	srv.acceptUnsolicitedCapture(ec, validResp)
	_ = clientWS.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw2, err := clientWS.ReadMessage()
	if err != nil {
		t.Fatalf("read ack 2: %v", err)
	}
	var ack2 Response
	if err := json.Unmarshal(raw2, &ack2); err != nil {
		t.Fatalf("unmarshal ack 2: %v", err)
	}
	if ack2.Type != captureAckType || ack2.ID != "cap-1" || !ack2.Success {
		t.Fatalf("unexpected ack 2: %+v", ack2)
	}
	if got := writes.Load(); got != 1 {
		t.Fatalf("expected duplicate capture to be written once, got %d", got)
	}

	// 3. Error frame → capture_ack success: false.
	srv.acceptUnsolicitedCapture(ec, &Response{
		ID:      "cap-err",
		Type:    CmdPageCapture,
		Success: false,
		Error:   "disk full",
	})
	_ = clientWS.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw3, err := clientWS.ReadMessage()
	if err != nil {
		t.Fatalf("read ack 3: %v", err)
	}
	var ack3 Response
	if err := json.Unmarshal(raw3, &ack3); err != nil {
		t.Fatalf("unmarshal ack 3: %v", err)
	}
	if ack3.Type != captureAckType || ack3.ID != "cap-err" || ack3.Success || !strings.Contains(ack3.Error, "disk full") {
		t.Fatalf("unexpected error ack: %+v", ack3)
	}
}
