package httpnodes

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestHTTPRequestErrorScrubsQueryAPIKey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	secret := "sk-query-secret+val/123"
	node := &RequestNode{}
	outs, err := node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
		"url":                "http://" + addr + "/v1/items",
		"method":             "GET",
		"auth_type":          "api_key",
		"auth_api_key_in":    "query",
		"auth_api_key_name":  "api_key",
		"auth_api_key_value": secret,
	})
	if err != nil {
		t.Fatalf("unexpected top-level error: %v", err)
	}
	if len(outs) != 1 || outs[0].Handle != "error" || len(outs[0].Items) != 1 {
		t.Fatalf("expected 1 error item, got %+v", outs)
	}
	errMsg, _ := outs[0].Items[0].JSON["error"].(string)
	if errMsg == "" {
		t.Fatal("expected non-empty error message")
	}
	for _, needle := range []string{secret, url.QueryEscape(secret), url.PathEscape(secret), "api_key="} {
		if strings.Contains(errMsg, needle) {
			t.Errorf("error message leaked %q: %s", needle, errMsg)
		}
	}
	if !strings.Contains(errMsg, "http://"+addr) {
		t.Errorf("expected scheme://host to be preserved in error, got: %s", errMsg)
	}
}

func TestSanitizeSendErrorPreservesUnderlyingSentinel(t *testing.T) {
	sentinel := context.DeadlineExceeded
	rawErr := &url.Error{
		Op:  "Get",
		URL: "https://api.example.com/v1/data?api_key=secret-123",
		Err: sentinel,
	}
	got := sanitizeSendError(rawErr, authPlan{qName: "api_key", qVal: "secret-123"})
	if !errors.Is(got, sentinel) {
		t.Errorf("expected errors.Is(got, DeadlineExceeded) to be true; got %v", got)
	}
	if strings.Contains(got.Error(), "secret-123") || strings.Contains(got.Error(), "/v1/data") {
		t.Errorf("expected URL path/query to be stripped, got: %s", got.Error())
	}
}
