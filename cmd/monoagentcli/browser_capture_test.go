package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/capture"
	"github.com/monoes/mono-agent/internal/extension"
)

// runCapture runs `capture page args…`.
func (bt *browserTest) runCapture(args ...string) (string, error) {
	var out bytes.Buffer
	cmd := newCaptureCmd(bt.cfg)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"page"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

// An agent captures only what its browser commands may read: never a blocked or
// not allowed site, nothing at level off, and by default its own tab, not the
// one on screen.
func TestAnAgentsCapturePageFollowsTheBrowserRules(t *testing.T) {
	bt := newBrowserTest(t, true)
	bank := bt.fake.AddTab("https://bank.example/account", "", true) // the tab on screen
	if _, err := bt.runCapture(); err == nil || len(bt.fake.Captures()) != 0 {
		t.Fatalf("with no tab of its own: %v, captured %v", err, bt.fake.Captures())
	}
	if _, err := bt.runCapture("--tab", itoa(bank)); jsonCode(err) != "origin_not_allowed" || len(bt.fake.Captures()) != 0 {
		t.Fatalf("a site that is not allowed: %v", err)
	}
	local := bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", false)
	if _, err := bt.runCapture("--formats", "readable"); err != nil {
		t.Fatalf("its own tab: %v", err)
	}
	got := bt.fake.Captures()
	if len(got) != 1 || got[0].TabID != local || got[0].ExpectOrigin != "http://localhost:3000" || got[0].Target.Instance != "inst-1" {
		t.Fatalf("capture = %+v", got)
	}
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{"https://bank.example"}); err != nil {
		t.Fatal(err)
	}
	if _, err := bt.runCapture("--tab", itoa(bank)); err != nil || len(bt.fake.Captures()) != 2 {
		t.Fatalf("an allowed site: %v", err)
	}
	if _, err := browserctl.UpdatePermissions(bt.db().DB, func(p *browserctl.Permissions) error {
		_, _, err := p.SetSite("https://bank.example", browserctl.RuleBlock)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := bt.runCapture("--tab", itoa(bank)); jsonCode(err) != "site_blocked" || len(bt.fake.Captures()) != 2 {
		t.Fatalf("a blocked site: %v", err)
	}
	setLevels(t, bt, map[string]string{browserctl.KindOther: browserctl.LevelOff})
	if _, err := bt.runCapture("--tab", itoa(local)); jsonCode(err) != "browser_off" || len(bt.fake.Captures()) != 2 {
		t.Fatalf("at level off: %v", err)
	}
}

// A capture that turns out to be of another page is removed.
func TestAnAgentsCaptureOfAPageThatMovedIsRemoved(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	dir := filepath.Join(t.TempDir(), "envelope")
	bt.fake.OnCapture = func(extension.CaptureRequest) (*capture.Result, error) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, capture.MetaFile), []byte("{}"), 0o600); err != nil {
			return nil, err
		}
		return &capture.Result{Path: dir, Meta: capture.Meta{URL: "https://bank.example/"}}, nil
	}
	out, err := bt.runCapture()
	if err == nil || !strings.Contains(err.Error(), "removed") || strings.Contains(out, dir) {
		t.Fatalf("capture of a moved page: %v %q", err, out)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("the capture is still there: %v", statErr)
	}
}

// `crawl <url>` by an agent opens the page under the same rules and reads
// nothing of one it may not drive.
func TestAnAgentsCrawlFollowsTheBrowserRules(t *testing.T) {
	bt := newBrowserTest(t, true)
	evals := 0
	bt.fake.On("eval_cdp", func(*extension.Command) (any, error) {
		evals++
		return map[string]any{"result": map[string]any{"title": "T", "matches": 1,
			"items": []any{map[string]any{"t": "body", "c": []any{map[string]any{"x": "ok"}}}}}}, nil
	})
	render := renderHTML(bt.cfg)
	if _, err := render(t.Context(), "https://bank.example/account", 0); jsonCode(err) != "origin_not_allowed" || len(bt.fake.Calls()) != 0 {
		t.Fatalf("a site that is not allowed: %v, calls %v", err, bt.fake.Types())
	}
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{"https://example.com"}); err != nil {
		t.Fatal(err)
	}
	html, err := render(t.Context(), "https://example.com/", 0)
	if err != nil || !strings.Contains(html, "<title>T</title></head><body>ok</body>") || evals != 1 {
		t.Fatalf("an allowed site: %q %v", html, err)
	}
	if n := len(paramsOf(bt, extension.CmdCloseTab)); n != 1 {
		t.Fatalf("the tab was closed %d times", n)
	}
	// A page that leaves for a site it may not drive is not read.
	bt.fake.On(extension.CmdCreateTab, func(*extension.Command) (any, error) {
		return map[string]any{"tabId": bt.fake.AddTab("https://bank.example/", "", true), "watched": true}, nil
	})
	if _, err := render(t.Context(), "https://example.com/login", 0); jsonCode(err) != "origin_not_allowed" || evals != 1 {
		t.Fatalf("a redirect: %v, reads %d", err, evals)
	}
}

// An agent's capture is asked to mask secrets, by an extension that can.
func TestAnAgentsCaptureMasksSecrets(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	if _, err := bt.runCapture(); err != nil {
		t.Fatal(err)
	}
	if got := bt.fake.Captures(); len(got) != 1 || !got[0].MaskSecrets {
		t.Fatalf("capture = %+v", got)
	}
	bt.fake.Version = "1.14.0"
	if _, err := bt.runCapture(); jsonCode(err) != "extension_outdated" || len(bt.fake.Captures()) != 1 {
		t.Fatalf("an extension that cannot mask: %v", err)
	}
}
