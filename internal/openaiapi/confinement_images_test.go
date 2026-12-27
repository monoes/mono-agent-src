package openaiapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

// readOnlyAgyScan returns a Scan func whose antigravity entry matches monomind
// 2.36.0: non-rule-based read-only sandbox (no workspace-write).
func readOnlyAgyScan(includeCodex bool) func(context.Context) (*monomind.ScanResult, error) {
	return func(context.Context) (*monomind.ScanResult, error) {
		agents := []monomind.ScanEntry{
			{
				ID:           "antigravity",
				Installed:    true,
				SandboxModes: []string{monomind.SandboxReadOnly, "restricted", monomind.SandboxFull},
				SandboxModeReports: map[string]monomind.SandboxReport{
					monomind.SandboxReadOnly: {NativeSandbox: monomind.SandboxReadOnly, Approvals: "off"},
				},
			},
		}
		if includeCodex {
			agents = append(agents, monomind.ScanEntry{
				ID:           "codex",
				Installed:    true,
				SandboxModes: []string{monomind.SandboxWorkspaceWrite, monomind.SandboxReadOnly, monomind.SandboxFull},
				SandboxModeReports: map[string]monomind.SandboxReport{
					monomind.SandboxWorkspaceWrite: {NativeSandbox: monomind.SandboxWorkspaceWrite, Approvals: "off"},
				},
			})
		}
		return &monomind.ScanResult{Agents: agents}, nil
	}
}

// http-api-1: antigravity in read-only sandbox cannot open attached image files,
// so POST /v1/chat/completions with an image must be refused with 400 before
// starting a turn.
func TestChatRejectsImagesForReadOnlyAntigravity(t *testing.T) {
	var calls int
	exec := func(_ context.Context, _ monomind.ExecOptions, _ func(monomind.Event)) (*monomind.TurnResult, error) {
		calls++
		return &monomind.TurnResult{ResultText: "ok"}, nil
	}
	h := newHarness(t, exec, func(d *Deps, _ *Config) {
		d.Catalog.Scan = readOnlyAgyScan(true)
	})
	secret := h.key(t, "default", "app", false)

	// Minimal valid PNG header + body.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	body, _ := json.Marshal(map[string]any{
		"model": "antigravity/default",
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": "describe"},
				{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
			},
		}},
	})

	rr := h.serve(anyPolicy, http.MethodPost, "/v1/chat/completions", secret, string(body))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("antigravity read-only chat with image: status = %d, want 400: %s", rr.Code, rr.Body.String())
	}
	if calls != 0 {
		t.Fatalf("Exec called %d times, want 0", calls)
	}
}

// http-api-2: under --confinement sandboxed, antigravity (read-only only, no
// workspace-write) must not advertise image capability and must be refused up
// front with 403 before starting any process.
func TestSandboxedPolicyRefusesReadOnlyAntigravityForImages(t *testing.T) {
	var calls int
	exec := func(_ context.Context, _ monomind.ExecOptions, _ func(monomind.Event)) (*monomind.TurnResult, error) {
		calls++
		return &monomind.TurnResult{ResultText: "ok"}, nil
	}
	h := newHarness(t, exec, func(d *Deps, _ *Config) {
		d.Catalog.Scan = readOnlyAgyScan(false)
	})
	secret := h.key(t, "default", "app", false)
	sandboxed := Policy{Max: Sandboxed, AutoMax: Sandboxed}

	// 1. GET /v1/models and GET /v1/models/antigravity/default must omit "image".
	list := decodeModelList(t, h.serve(sandboxed, http.MethodGet, "/v1/models", secret, ""))
	var found bool
	for _, m := range list.Data {
		if m.ID == "antigravity/default" {
			found = true
			if slices.Contains(m.Monoagent.Capabilities, capImage) {
				t.Errorf("GET /v1/models under sandboxed advertised image for read-only antigravity: %v", m.Monoagent.Capabilities)
			}
		}
	}
	if !found {
		t.Fatal("antigravity/default missing from GET /v1/models under sandboxed")
	}
	var one modelObject
	decodeInto(t, h.serve(sandboxed, http.MethodGet, "/v1/models/antigravity/default", secret, ""), &one)
	if slices.Contains(one.Monoagent.Capabilities, capImage) {
		t.Errorf("GET /v1/models/antigravity/default under sandboxed advertised image: %v", one.Monoagent.Capabilities)
	}

	// 2. Named model POST /v1/images/generations refused with 403 before Exec.
	rr := h.serve(sandboxed, http.MethodPost, "/v1/images/generations", secret, `{"model":"antigravity/default","prompt":"a cat"}`)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("named antigravity image under sandboxed: status = %d, want 403: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "--confinement") || !strings.Contains(rr.Body.String(), "unconfined") {
		t.Errorf("403 body should name --confinement and unconfined: %s", rr.Body.String())
	}

	// 3. Default model POST /v1/images/generations refused with 403 before Exec.
	rr = h.serve(sandboxed, http.MethodPost, "/v1/images/generations", secret, `{"prompt":"a cat"}`)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("default image under sandboxed (only read-only agy): status = %d, want 403: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "--confinement any") {
		t.Errorf("403 body should name --confinement any: %s", rr.Body.String())
	}

	// 4. autoCandidatesFor excludes read-only antigravity under sandboxed.
	h.g.deps.Auto = AutoFuncs{
		Status: func(context.Context, string) AutoStatus { return AutoStatus{Available: true} },
		Choose: func(context.Context, string, string, map[string]string) (string, float64, float64, error) {
			return "", 0, 0, nil
		},
	}
	cands, apiErr := h.g.autoCandidatesFor(context.Background(), Principal{ProfileID: "default"}, sandboxed, capImage)
	if apiErr == nil || len(cands) != 0 {
		t.Fatalf("autoCandidatesFor(capImage) under sandboxed = %v, %v; want refusal", cands, apiErr)
	}

	if calls != 0 {
		t.Fatalf("Exec called %d times, want 0", calls)
	}

	// 5. Under --confinement any, GET /v1/models DOES advertise "image" for antigravity.
	var anyOne modelObject
	decodeInto(t, h.serve(anyPolicy, http.MethodGet, "/v1/models/antigravity/default", secret, ""), &anyOne)
	if !slices.Contains(anyOne.Monoagent.Capabilities, capImage) {
		t.Errorf("GET /v1/models/antigravity/default under any policy missing image capability: %v", anyOne.Monoagent.Capabilities)
	}
}
