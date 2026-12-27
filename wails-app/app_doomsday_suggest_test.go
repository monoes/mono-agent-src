package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/account/accounttest"
	"github.com/monoes/mono-agent/internal/cli/doomsday"
)

type suggestCriteriaResponse struct {
	Criteria      []doomsday.Criterion `json:"criteria"`
	Source        string               `json:"source"`
	Error         string               `json:"error"`
	LoginRequired bool                 `json:"login_required"`
}

func withSuggestSeams(
	t *testing.T,
	runFn func(context.Context, *App, suggestCriteriaRequest) (string, error),
	scanFn func(context.Context, *App) (string, error),
) {
	t.Helper()
	origRun := suggestCriteriaRun
	origScan := suggestCriteriaScan
	if runFn != nil {
		suggestCriteriaRun = runFn
	}
	if scanFn != nil {
		suggestCriteriaScan = scanFn
	}
	t.Cleanup(func() {
		suggestCriteriaRun = origRun
		suggestCriteriaScan = origScan
	})
}

func assertCriteriaPassCharterValidation(t *testing.T, goal string, criteria []doomsday.Criterion) {
	t.Helper()
	c := doomsday.Charter{
		Goal:     goal,
		Criteria: criteria,
	}
	if err := doomsday.ValidateCharterTexts(c); err != nil {
		t.Fatalf("suggested criteria failed ValidateCharterTexts: %v", err)
	}
}

func TestDoomsdaySuggestCriteriaSignedOut(t *testing.T) {
	accounttest.Install(t, accounttest.LockedNoLogin)
	a := newTestApp(t)
	called := false
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		called = true
		return "", nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("Ship v2 release", "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if !resp.LoginRequired {
		t.Fatalf("expected login_required=true, got %+v", resp)
	}
	if called {
		t.Fatal("suggestCriteriaRun should not be called when signed out")
	}
}

func TestDoomsdaySuggestCriteriaEmptyGoal(t *testing.T) {
	a := newTestApp(t)
	called := false
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		called = true
		return "", nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("   \t\n  ", "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Error == "" {
		t.Fatalf("expected error for empty goal, got %+v", resp)
	}
	if called {
		t.Fatal("suggestCriteriaRun should not be called for empty goal")
	}
}

func TestDoomsdaySuggestCriteriaAIPlainJSON(t *testing.T) {
	a := newTestApp(t)
	var gotReq suggestCriteriaRequest
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		gotReq = req
		return `[
			{"kind":"command","command":"go test ./...","expected":"all packages pass with exit code 0"},
			{"kind":"rubric","text":"README documents the new flag and its default value."},
			{"kind":"rubric","text":"Third criterion kept."},
			{"kind":"rubric","text":"Fourth criterion should be capped."}
		]`, nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("Add --json flag to export command", "codex", "gpt-5")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "ai" {
		t.Fatalf("source = %q, want ai", resp.Source)
	}
	if len(resp.Criteria) != 3 {
		t.Fatalf("len(criteria) = %d, want 3 (capped)", len(resp.Criteria))
	}
	if resp.Criteria[0].Kind != "command" || resp.Criteria[0].Command != "go test ./..." || resp.Criteria[0].Expected == "" {
		t.Fatalf("unexpected first criterion: %+v", resp.Criteria[0])
	}
	if resp.Criteria[1].Kind != "rubric" || !strings.Contains(resp.Criteria[1].Text, "README") {
		t.Fatalf("unexpected second criterion: %+v", resp.Criteria[1])
	}
	if gotReq.Runtime != "codex" || gotReq.Model != "gpt-5" || !strings.Contains(gotReq.Prompt, "Add --json flag to export command") {
		t.Fatalf("unexpected request: runtime=%q model=%q", gotReq.Runtime, gotReq.Model)
	}
	assertCriteriaPassCharterValidation(t, "Add --json flag to export command", resp.Criteria)
}

func TestDoomsdaySuggestCriteriaAIFencedJSONAndSanitization(t *testing.T) {
	a := newTestApp(t)
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		return "Here are the criteria:\n```json\n" +
			`[{"kind":"rubric","text":"Report\u200b covers\u00a0all\u202e Q3 metrics\u0007 clearly."},` +
			`{"kind":"command","command":"npm test","expected":""},` +
			`{"kind":"unknown","text":"ignored"}]` +
			"\n```\nHope this helps!", nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("Write Q3 metrics report", "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "ai" {
		t.Fatalf("source = %q, want ai (raw=%s)", resp.Source, raw)
	}
	if len(resp.Criteria) != 1 {
		t.Fatalf("len(criteria) = %d, want 1 (invalid command & unknown kind dropped)", len(resp.Criteria))
	}
	if resp.Criteria[0].Text != "Report covers all Q3 metrics clearly." {
		t.Fatalf("sanitized text = %q", resp.Criteria[0].Text)
	}
	assertCriteriaPassCharterValidation(t, "Write Q3 metrics report", resp.Criteria)
}

func TestDoomsdaySuggestCriteriaFallbackOnError(t *testing.T) {
	a := newTestApp(t)
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		return "", errors.New("provider timed out")
	}, nil)

	longGoal := "Build a reliable backup script\u200b " + strings.Repeat("x", 2500)
	raw := a.DoomsdaySuggestCriteria(longGoal, "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "fallback" {
		t.Fatalf("source = %q, want fallback", resp.Source)
	}
	if len(resp.Criteria) != 1 || resp.Criteria[0].Kind != "rubric" {
		t.Fatalf("unexpected fallback criteria: %+v", resp.Criteria)
	}
	if !strings.HasPrefix(resp.Criteria[0].Text, "The goal is completely achieved and verified: ") {
		t.Fatalf("unexpected fallback prefix: %q", resp.Criteria[0].Text)
	}
	if utf8.RuneCountInString(resp.Criteria[0].Text) > doomsday.MaxDisplayRunes {
		t.Fatalf("fallback text exceeds MaxDisplayRunes: %d", utf8.RuneCountInString(resp.Criteria[0].Text))
	}
	assertCriteriaPassCharterValidation(t, "short goal", resp.Criteria)
}

func TestDoomsdaySuggestCriteriaFallbackOnUnparseable(t *testing.T) {
	a := newTestApp(t)
	withSuggestSeams(t, func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
		return "Sorry, I cannot produce JSON right now.", nil
	}, nil)

	raw := a.DoomsdaySuggestCriteria("Organize invoices for tax season", "claude", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "fallback" {
		t.Fatalf("source = %q, want fallback", resp.Source)
	}
	if len(resp.Criteria) != 1 || resp.Criteria[0].Kind != "rubric" {
		t.Fatalf("unexpected fallback criteria: %+v", resp.Criteria)
	}
	if resp.Criteria[0].Text != "The goal is completely achieved and verified: Organize invoices for tax season" {
		t.Fatalf("unexpected fallback text: %q", resp.Criteria[0].Text)
	}
	assertCriteriaPassCharterValidation(t, "Organize invoices for tax season", resp.Criteria)
}

func TestDoomsdaySuggestCriteriaDefaultRuntime(t *testing.T) {
	a := newTestApp(t)
	var seenRuntime string
	withSuggestSeams(t,
		func(ctx context.Context, _ *App, req suggestCriteriaRequest) (string, error) {
			seenRuntime = req.Runtime
			return `[{"kind":"rubric","text":"All items are processed."}]`, nil
		},
		func(ctx context.Context, _ *App) (string, error) {
			return "gemini", nil
		},
	)

	raw := a.DoomsdaySuggestCriteria("Process items", "", "")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "ai" {
		t.Fatalf("source = %q, want ai", resp.Source)
	}
	if seenRuntime != "gemini" {
		t.Fatalf("runtime = %q, want gemini from scan", seenRuntime)
	}
}

func TestDoomsdaySuggestCriteriaViaCLISubprocess(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	stdinLog := filepath.Join(dir, "stdin.log")
	script := `for a in "$@"; do printf '%s|' "$a"; done >> '` + argsLog + `'
echo >> '` + argsLog + `'
case "$*" in
  *"agent scan"*)
    echo '{"v":1,"agents":[{"id":"gemini","installed":true}]}'
    ;;
  *"chat"*)
    cat > '` + stdinLog + `'
    echo '{"v":1,"type":"start","runtime":"gemini"}'
    echo '{"v":1,"type":"result","text":"[{\"kind\":\"rubric\",\"text\":\"All tests pass cleanly.\"}]"}'
    ;;
esac
`
	t.Setenv("MONOAGENTCLI_BIN", fakeCLI(t, script))
	a := newTaskTestApp(t)

	raw := a.DoomsdaySuggestCriteria("Verify release readiness", "", "gemini-2.5-pro")
	var resp suggestCriteriaResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response %q: %v", raw, err)
	}
	if resp.Source != "ai" || len(resp.Criteria) != 1 || resp.Criteria[0].Text != "All tests pass cleanly." {
		t.Fatalf("unexpected CLI response: %+v", resp)
	}
	lines := loggedArgs(t, argsLog)
	if len(lines) != 2 {
		t.Fatalf("expected 2 CLI calls (scan + chat), got %d: %q", len(lines), lines)
	}
	if lines[0] != "--json|agent|scan|--installed|" {
		t.Fatalf("scan argv = %q", lines[0])
	}
	if !strings.Contains(lines[1], "--profile|work|--json|chat|--no-history|--prompt-stdin|--runtime=gemini|") ||
		!strings.Contains(lines[1], "|--model=gemini-2.5-pro|") {
		t.Fatalf("chat argv = %q", lines[1])
	}
	stdinBytes, err := os.ReadFile(stdinLog)
	if err != nil || !strings.Contains(string(stdinBytes), "Verify release readiness") {
		t.Fatalf("prompt stdin = %q, err=%v", string(stdinBytes), err)
	}
}
