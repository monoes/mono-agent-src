package workflow

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/secrets"
)

func TestWebhookAuthTokenAndSecretResolution(t *testing.T) {
	keyring.MockInit()
	db, store := approvalsTestDB(t)
	ctx := context.Background()

	if _, err := secrets.Add(ctx, db.DB, "default", "secret", "hook_token", map[string]string{"secret": "real-token-value"}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Add(ctx, db.DB, "default", "secret", "hook_hmac", map[string]string{"secret": "real-hmac-secret"}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	ws := NewWebhookServer("127.0.0.1:0", zerolog.Nop())
	var fired int
	tm := NewTriggerManager(store, ws, nil, func(string, string, []Item) { fired++ }, zerolog.Nop())

	// 1. Imported n8n headerAuth shape (auth_token set without auth_header): activation refused.
	wfMissingHeader := &Workflow{
		ID:        "wf-no-header",
		ProfileID: "default",
		Nodes: []WorkflowNode{{
			ID:   "w1",
			Type: "trigger.webhook",
			Config: map[string]interface{}{
				"path":        "no-header",
				"method":      "POST",
				"auth_header": "",
				"auth_token":  "@secret:hook_token",
			},
		}},
	}
	if err := tm.ActivateWorkflow(ctx, wfMissingHeader); err == nil || !strings.Contains(err.Error(), "auth_token is set without auth_header") {
		t.Fatalf("expected activation refusal when auth_header is empty, got: %v", err)
	}

	// 2. Unresolvable @secret in auth_token: activation refused.
	wfMissingSecret := &Workflow{
		ID:        "wf-missing-secret",
		ProfileID: "default",
		Nodes: []WorkflowNode{{
			ID:   "w2",
			Type: "trigger.webhook",
			Config: map[string]interface{}{
				"path":        "missing-secret",
				"method":      "POST",
				"auth_header": "X-API-Key",
				"auth_token":  "@secret:does_not_exist",
			},
		}},
	}
	if err := tm.ActivateWorkflow(ctx, wfMissingSecret); err == nil || !strings.Contains(err.Error(), "does_not_exist") {
		t.Fatalf("expected activation refusal for missing auth_token secret, got: %v", err)
	}

	// 3. Unresolvable @secret in hmac_secret: activation refused.
	wfMissingHMAC := &Workflow{
		ID:        "wf-missing-hmac",
		ProfileID: "default",
		Nodes: []WorkflowNode{{
			ID:   "w3",
			Type: "trigger.webhook",
			Config: map[string]interface{}{
				"path":        "missing-hmac",
				"method":      "POST",
				"hmac_secret": "@secret:missing_hmac",
			},
		}},
	}
	if err := tm.ActivateWorkflow(ctx, wfMissingHMAC); err == nil || !strings.Contains(err.Error(), "missing_hmac") {
		t.Fatalf("expected activation refusal for missing hmac_secret, got: %v", err)
	}

	// 4. Valid @secret in auth_token: literal "@secret:hook_token" gets 401, real secret gets 200.
	wfResolved := &Workflow{
		ID:        "wf-resolved",
		ProfileID: "default",
		Nodes: []WorkflowNode{{
			ID:   "w4",
			Type: "trigger.webhook",
			Config: map[string]interface{}{
				"path":        "resolved-token",
				"method":      "POST",
				"auth_header": "X-API-Key",
				"auth_token":  "@secret:hook_token",
			},
		}},
	}
	if err := tm.ActivateWorkflow(ctx, wfResolved); err != nil {
		t.Fatalf("activate resolved auth_token webhook: %v", err)
	}

	reqLiteral := httptest.NewRequest(http.MethodPost, "/webhook/resolved-token", bytes.NewBufferString(`{"ok":true}`))
	reqLiteral.Header.Set("X-API-Key", "@secret:hook_token")
	rec := httptest.NewRecorder()
	ws.ServeHTTP(rec, reqLiteral)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("literal @secret header: status = %d, want 401", rec.Code)
	}
	if fired != 0 {
		t.Fatalf("literal @secret header should not fire trigger, fired = %d", fired)
	}

	reqReal := httptest.NewRequest(http.MethodPost, "/webhook/resolved-token", bytes.NewBufferString(`{"ok":true}`))
	reqReal.Header.Set("X-API-Key", "real-token-value")
	rec = httptest.NewRecorder()
	ws.ServeHTTP(rec, reqReal)
	if rec.Code != http.StatusOK {
		t.Fatalf("real secret header: status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if fired != 1 {
		t.Fatalf("real secret header: fired = %d, want 1", fired)
	}

	// 5. Valid @secret in hmac_secret: HMAC computed with real secret succeeds, literal fails.
	wfHMAC := &Workflow{
		ID:        "wf-hmac",
		ProfileID: "default",
		Nodes: []WorkflowNode{{
			ID:   "w5",
			Type: "trigger.webhook",
			Config: map[string]interface{}{
				"path":        "resolved-hmac",
				"method":      "POST",
				"hmac_secret": "@secret:hook_hmac",
			},
		}},
	}
	if err := tm.ActivateWorkflow(ctx, wfHMAC); err != nil {
		t.Fatalf("activate resolved hmac_secret webhook: %v", err)
	}
	body := []byte(`{"event":"ping"}`)
	sign := func(secret string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	reqBadHMAC := httptest.NewRequest(http.MethodPost, "/webhook/resolved-hmac", bytes.NewReader(body))
	reqBadHMAC.Header.Set("X-Hub-Signature-256", sign("@secret:hook_hmac"))
	rec = httptest.NewRecorder()
	ws.ServeHTTP(rec, reqBadHMAC)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("literal @secret HMAC: status = %d, want 401", rec.Code)
	}

	reqGoodHMAC := httptest.NewRequest(http.MethodPost, "/webhook/resolved-hmac", bytes.NewReader(body))
	reqGoodHMAC.Header.Set("X-Hub-Signature-256", sign("real-hmac-secret"))
	rec = httptest.NewRecorder()
	ws.ServeHTTP(rec, reqGoodHMAC)
	if rec.Code != http.StatusOK {
		t.Fatalf("real secret HMAC: status = %d, want 200", rec.Code)
	}
	if fired != 2 {
		t.Fatalf("real secret HMAC: fired = %d, want 2", fired)
	}

	// 6. WebhookServer.Register defense-in-depth checks.
	if err := ws.Register(&WebhookRegistration{Path: "direct-bad-1", Method: "POST", AuthToken: "tok", TriggerFn: func([]Item) {}}); err == nil {
		t.Fatal("Register accepted AuthToken without AuthHeader")
	}
	if err := ws.Register(&WebhookRegistration{Path: "direct-bad-2", Method: "POST", AuthHeader: "X-Key", AuthToken: "@secret:foo", TriggerFn: func([]Item) {}}); err == nil {
		t.Fatal("Register accepted unresolved @secret in AuthToken")
	}
	if err := ws.Register(&WebhookRegistration{Path: "direct-bad-3", Method: "POST", HMACSecret: "@secret:foo", TriggerFn: func([]Item) {}}); err == nil {
		t.Fatal("Register accepted unresolved @secret in HMACSecret")
	}
}
