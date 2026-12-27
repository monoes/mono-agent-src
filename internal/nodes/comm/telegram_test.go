package comm

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// TestResolveTelegramChatID is a regression test: the schema's chat_id help
// text documents "@channel_username" as a valid value, but the code
// previously always tried to parse chat_id as a numeric string and rejected
// any "@username" value.
func TestResolveTelegramChatID(t *testing.T) {
	cases := []struct {
		name         string
		input        interface{}
		wantChatID   int64
		wantUsername string
		wantErr      bool
	}{
		{"numeric int64", int64(123), 123, "", false},
		{"numeric float64 (JSON)", float64(456), 456, "", false},
		{"numeric string", "789", 789, "", false},
		{"channel username", "@mychannel", 0, "@mychannel", false},
		{"invalid string", "not-a-number", 0, "", true},
		{"nil", nil, 0, "", true},
	}
	for _, tc := range cases {
		chatID, username, err := resolveTelegramChatID(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got nil", tc.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
			continue
		}
		if chatID != tc.wantChatID || username != tc.wantUsername {
			t.Errorf("%s: got (%d, %q), want (%d, %q)", tc.name, chatID, username, tc.wantChatID, tc.wantUsername)
		}
	}
}

func TestTelegramErrorScrubsBotToken(t *testing.T) {
	token := "123456789:AAH_secret_bot_token+test"

	t.Run("create bot connection refused", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		orig := telegramAPIEndpoint
		telegramAPIEndpoint = "http://" + addr + "/bot%s/%s"
		t.Cleanup(func() { telegramAPIEndpoint = orig })

		node := &TelegramNode{}
		_, err = node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
			"bot_token": token,
			"operation": "send_message",
			"chat_id":   "12345",
			"message":   "hello",
		})
		if err == nil {
			t.Fatal("expected error against closed port")
		}
		msg := err.Error()
		for _, secret := range []string{token, url.PathEscape(token), url.QueryEscape(token)} {
			if strings.Contains(msg, secret) {
				t.Errorf("error leaked bot token (%q): %s", secret, msg)
			}
		}
	})

	t.Run("send_message network failure after getMe succeeds", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/getMe") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Test","username":"testbot"}}`))
				return
			}
			// Drop connection on sendMessage to trigger a *url.Error.
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("ResponseWriter does not support Hijacker")
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}))
		defer srv.Close()

		orig := telegramAPIEndpoint
		telegramAPIEndpoint = srv.URL + "/bot%s/%s"
		t.Cleanup(func() { telegramAPIEndpoint = orig })

		node := &TelegramNode{}
		_, err := node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
			"bot_token": token,
			"operation": "send_message",
			"chat_id":   "12345",
			"message":   "hello",
		})
		if err == nil {
			t.Fatal("expected error when sendMessage connection is dropped")
		}
		msg := err.Error()
		for _, secret := range []string{token, url.PathEscape(token), url.QueryEscape(token)} {
			if strings.Contains(msg, secret) {
				t.Errorf("error leaked bot token (%q): %s", secret, msg)
			}
		}
	})
}
