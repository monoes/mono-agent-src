package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPJSONRPCInvalidRequestForNonObjects(t *testing.T) {
	s := newTestServer(t)
	resps := serveLines(t, s, `[]`, `123`)
	if len(resps) != 2 {
		t.Fatalf("got %d responses, want 2", len(resps))
	}
	for i, resp := range resps {
		var errObj rpcError
		if err := json.Unmarshal(resp["error"], &errObj); err != nil {
			t.Fatalf("resp[%d]: decode error: %v", i, err)
		}
		if errObj.Code != -32600 {
			t.Errorf("resp[%d]: error code = %d, want -32600 (msg=%q)", i, errObj.Code, errObj.Message)
		}
	}
}

func TestWorkflowValidateRejectsMultipleSources(t *testing.T) {
	s := newTestServer(t)
	ctx := withProfile(context.Background(), "default")
	_, err := toolWorkflowValidate(ctx, s, json.RawMessage(`{"id":"wf1","workflow":{"name":"x"}}`))
	if err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("expected error requiring exactly one source, got %v", err)
	}
}

func TestWorkflowExecutionsRejectsNegativeLimit(t *testing.T) {
	s := newTestServer(t)
	ctx := withProfile(context.Background(), "default")
	if _, err := toolWorkflowExecutions(ctx, s, json.RawMessage(`{"limit":-1}`)); err == nil {
		t.Fatal("toolWorkflowExecutions accepted negative limit")
	}
}

func TestTrimUTF8PrefixDoesNotSplitMultiByteRune(t *testing.T) {
	s := "aé🎉b"
	for i := 0; i <= len(s); i++ {
		cut := trimUTF8Prefix(s, i)
		if cut > i || cut < 0 {
			t.Fatalf("i=%d: bad cut %d", i, cut)
		}
		if !json.Valid([]byte(`"` + s[:cut] + `"`)) {
			t.Fatalf("i=%d: split rune produced invalid UTF-8 prefix %q", i, s[:cut])
		}
	}
}
