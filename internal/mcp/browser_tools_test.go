package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/orgsign"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/testhome"
)

func newBrowserTestServer(t *testing.T, allowMutations bool, sender browserctl.Sender) (*Server, *runtime) {
	t.Helper()
	testhome.SetHome(t, t.TempDir())
	for _, m := range orgsign.AgentContextMarkers() {
		t.Setenv(m, "")
	}
	t.Setenv(browserctl.EnvAgentKind, "")
	t.Setenv(browserctl.EnvAICaller, "")

	s := NewServer(Options{
		DBPath:         testdb.Path(t),
		WorkflowsDir:   filepath.Join(t.TempDir(), "workflows"),
		Version:        "test",
		AllowMutations: allowMutations,
		BrowserBridge: func() (browserctl.Sender, error) {
			return sender, nil
		},
	})
	t.Cleanup(func() { s.rt.Close() })
	rt, err := s.runtime()
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	return s, rt
}

func TestDocsBrowserTopicAndInstructions(t *testing.T) {
	s := newTestServer(t)

	// docs("browser") returns concise browser reference.
	raw, err := callTool(context.Background(), s, "docs", json.RawMessage(`{"topic":"browser"}`))
	if err != nil {
		t.Fatalf("docs(browser): %v", err)
	}
	var doc struct {
		Topic   string `json:"topic"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("parse docs(browser): %v", err)
	}
	if doc.Topic != "browser" {
		t.Fatalf("topic = %q, want browser", doc.Topic)
	}
	for _, want := range []string{
		"browser_browsers", "browser_tabs", "browser_open", "browser_a11y",
		"browser_click", "browser_type", "browser_screenshot",
		"monoagentcli --profile", "hil_list", "browser submit", "off", "dev", "ask", "full",
	} {
		if !strings.Contains(doc.Content, want) {
			t.Errorf("docs(browser) missing %q", want)
		}
	}

	// docs() index includes "browser".
	idxRaw, err := callTool(context.Background(), s, "docs", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("docs index: %v", err)
	}
	if !strings.Contains(idxRaw, `"browser"`) {
		t.Errorf("docs index missing browser topic: %s", idxRaw)
	}

	// docs tool description lists browser.
	var docsDesc string
	for _, def := range toolDefinitions(false) {
		if def["name"] == "docs" {
			docsDesc, _ = def["description"].(string)
		}
	}
	if !strings.Contains(docsDesc, "browser") {
		t.Errorf("docs tool description does not mention browser: %q", docsDesc)
	}

	// instructions() mentions browser_* tools and monoagentcli --profile,
	// and preserves the required task board suffix.
	inst := NewServer(Options{}).instructions()
	for _, want := range []string{"browser_*", "monoagentcli --profile", `docs("browser")`} {
		if !strings.Contains(inst, want) {
			t.Errorf("instructions() missing %q: %q", want, inst)
		}
	}
	const wantSuffix = " The user's task board: task_next shows what is ready to work on."
	if !strings.HasSuffix(inst, wantSuffix) {
		t.Errorf("instructions() suffix mismatch: %q", inst)
	}
}

func TestBrowserToolsRequireProfile(t *testing.T) {
	fake := browserctltest.New()
	s, _ := newBrowserTestServer(t, true, fake)

	browserToolNames := []string{
		"browser_browsers", "browser_tabs", "browser_open", "browser_a11y",
		"browser_click", "browser_type", "browser_screenshot",
	}
	defs := toolDefs(t, s)
	for _, name := range browserToolNames {
		def, ok := defs[name]
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		if !hasString(requiredOf(def), profileArg) {
			t.Errorf("%s: profile not required in schema: %v", name, requiredOf(def))
		}
		if _, err := callTool(context.Background(), s, name, json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), `"profile"`) {
			t.Errorf("%s without profile: err = %v, want missing profile error", name, err)
		}
	}

	// Read-only tools are listed when AllowMutations=false; mutating ones are omitted.
	roDefs := map[string]bool{}
	for _, def := range toolDefinitions(false) {
		roDefs[def["name"].(string)] = true
	}
	for _, ro := range []string{"browser_browsers", "browser_tabs", "browser_a11y", "browser_screenshot"} {
		if !roDefs[ro] {
			t.Errorf("read-only tool %s omitted when AllowMutations=false", ro)
		}
	}
	for _, mut := range []string{"browser_open", "browser_click", "browser_type"} {
		if roDefs[mut] {
			t.Errorf("mutating tool %s listed when AllowMutations=false", mut)
		}
	}
}

// multiBrowserSender wraps a Fake to report two browsers bound to different profiles.
type multiBrowserSender struct {
	*browserctltest.Fake
	list []extension.ConnInfo
}

func (m *multiBrowserSender) Browsers() ([]extension.ConnInfo, error) {
	return m.list, nil
}

func (m *multiBrowserSender) ResolveTarget(t extension.Target) (extension.ConnInfo, error) {
	for _, b := range m.list {
		if t.Instance != "" && b.Instance == t.Instance {
			return b, nil
		}
		if t.Instance == "" && t.Profile != "" && b.Profile == t.Profile {
			return b, nil
		}
	}
	if len(m.list) > 0 && t.Instance == "" {
		return m.list[0], nil
	}
	return extension.ConnInfo{}, extension.ErrBrowserGone
}

func TestBrowserBrowsersPermissionsAndProfileMatch(t *testing.T) {
	sender := &multiBrowserSender{
		Fake: browserctltest.New(),
		list: []extension.ConnInfo{
			{Instance: "inst-default", Label: "Personal Chrome", Profile: "default", Version: browserctl.MaskedCaptureExtension, ConnectedAt: time.Unix(1700000000, 0)},
			{Instance: "inst-work", Label: "Work Edge", Profile: "prof-work", Version: browserctl.MaskedCaptureExtension, ConnectedAt: time.Unix(1700000100, 0)},
		},
	}
	s, rt := newBrowserTestServer(t, false, sender)
	if _, err := rt.db.DB.Exec(`INSERT INTO profiles (id, name, created_at) VALUES ('prof-work', 'Work', '2026-01-01')`); err != nil {
		t.Fatal(err)
	}

	// Allowed by default (other = dev): lists both and marks Work Edge as matched for prof-work.
	raw, err := callToolIn(context.Background(), s, "Work", "browser_browsers", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("browser_browsers: %v", err)
	}
	var out struct {
		Profile         string `json:"profile"`
		MatchedInstance string `json:"matched_instance"`
		Browsers        []struct {
			Instance string `json:"instance"`
			Matched  bool   `json:"matched"`
		} `json:"browsers"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Profile != "prof-work" || out.MatchedInstance != "inst-work" {
		t.Fatalf("profile/matched = %q/%q, want prof-work/inst-work", out.Profile, out.MatchedInstance)
	}
	if len(out.Browsers) != 2 || out.Browsers[0].Matched || !out.Browsers[1].Matched {
		t.Fatalf("unexpected browsers match flags: %+v", out.Browsers)
	}

	// When permission for other is off, browser_browsers refuses with BrowserOffError.
	if _, err := browserctl.UpdatePermissions(rt.db.DB, func(p *browserctl.Permissions) error {
		return p.SetLevel(browserctl.KindOther, browserctl.LevelOff)
	}); err != nil {
		t.Fatal(err)
	}
	_, err = callToolIn(context.Background(), s, "Work", "browser_browsers", json.RawMessage(`{}`))
	var offErr *browserctl.BrowserOffError
	if !errors.As(err, &offErr) {
		t.Fatalf("browser_browsers with level off: err = %v, want *browserctl.BrowserOffError", err)
	}
}

func TestBrowserTabsAndOpen(t *testing.T) {
	fake := browserctltest.New()
	fake.AddTab("http://localhost:3000/home", browserctl.GroupTitle(), true)
	s, _ := newBrowserTestServer(t, true, fake)

	// browser_tabs
	tabsRaw, err := callToolDefault(context.Background(), s, "browser_tabs", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("browser_tabs: %v", err)
	}
	var tabsRes struct {
		Browser string           `json:"browser"`
		Tabs    []browserctl.Tab `json:"tabs"`
	}
	if err := json.Unmarshal([]byte(tabsRaw), &tabsRes); err != nil {
		t.Fatalf("unmarshal tabs: %v", err)
	}
	if tabsRes.Browser != "inst-1" || len(tabsRes.Tabs) != 1 || tabsRes.Tabs[0].URL != "http://localhost:3000/home" {
		t.Fatalf("unexpected tabs response: %+v", tabsRes)
	}

	// browser_open
	openRaw, err := callToolDefault(context.Background(), s, "browser_open", json.RawMessage(`{"url":"http://localhost:5173/app","background":true}`))
	if err != nil {
		t.Fatalf("browser_open: %v", err)
	}
	var openRes struct {
		TabID   int    `json:"tabId"`
		URL     string `json:"url"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal([]byte(openRaw), &openRes); err != nil {
		t.Fatalf("unmarshal open: %v", err)
	}
	if openRes.TabID == 0 || openRes.URL != "http://localhost:5173/app" {
		t.Fatalf("unexpected open response: %+v", openRes)
	}
}

func TestBrowserA11y(t *testing.T) {
	fake := browserctltest.New()
	tabID := fake.AddTab("http://localhost:3000/dashboard", browserctl.GroupTitle(), true)
	var gotParams map[string]interface{}
	fake.On(extension.CmdA11yTree, func(cmd *extension.Command) (any, error) {
		gotParams = cmd.Params
		return map[string]any{
			"nodes": []map[string]any{
				{"role": "button", "name": "Save"},
			},
		}, nil
	})
	s, _ := newBrowserTestServer(t, false, fake)

	raw, err := callToolDefault(context.Background(), s, "browser_a11y",
		json.RawMessage(`{"tab":`+itoa(int64(tabID))+`,"selector":"main","depth":3}`))
	if err != nil {
		t.Fatalf("browser_a11y: %v", err)
	}
	if gotParams["selector"] != "main" || gotParams["depth"] != 3 {
		t.Errorf("a11y params = %v, want selector=main depth=3", gotParams)
	}
	if !strings.Contains(raw, `"Save"`) {
		t.Errorf("a11y output missing Save node: %s", raw)
	}
}

func TestBrowserClickLocalAndSubmitHILHold(t *testing.T) {
	fake := browserctltest.New()
	localTab := fake.AddTab("http://localhost:3000/form", browserctl.GroupTitle(), true)
	remoteTab := fake.AddTab("https://app.example.com/checkout", browserctl.GroupTitle(), false)

	s, rt := newBrowserTestServer(t, true, fake)
	// Allow https://app.example.com so other (level=dev) can reach it, gated.
	if _, err := browserctl.UpdatePermissions(rt.db.DB, func(p *browserctl.Permissions) error {
		_, _, err := p.SetSite("https://app.example.com", browserctl.RuleAllow)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Local page click succeeds directly.
	raw, err := callToolDefault(context.Background(), s, "browser_click",
		json.RawMessage(`{"tab":`+itoa(int64(localTab))+`,"selector":"button.save"}`))
	if err != nil {
		t.Fatalf("local browser_click: %v", err)
	}
	if !strings.Contains(raw, `"button.save"`) {
		t.Errorf("unexpected click output: %s", raw)
	}

	// 2. Non-local gated page: ProbeSubmit returns Submit:true -> held as HIL, no CmdClick sent!
	clickCountBefore := 0
	for _, c := range fake.Calls() {
		if c.Type == extension.CmdClick {
			clickCountBefore++
		}
	}
	fake.On("eval_cdp", func(cmd *extension.Command) (any, error) {
		return map[string]any{
			"result": map[string]any{
				"found":  true,
				"submit": true,
				"why":    "submit_button",
				"form": map[string]any{
					"action": "https://app.example.com/pay",
					"method": "POST",
					"fields": []map[string]any{{"name": "amount", "value": "10"}},
				},
			},
		}, nil
	})
	_, err = callToolDefault(context.Background(), s, "browser_click",
		json.RawMessage(`{"tab":`+itoa(int64(remoteTab))+`,"selector":"button[type=submit]"}`))
	var aw *browserctl.AwaitingApproval
	if !errors.As(err, &aw) {
		t.Fatalf("gated submit click: err = %v, want *browserctl.AwaitingApproval", err)
	}
	if aw.HILID == "" || aw.Origin != "https://app.example.com" {
		t.Errorf("unexpected AwaitingApproval: %+v", aw)
	}
	clickCountAfter := 0
	for _, c := range fake.Calls() {
		if c.Type == extension.CmdClick {
			clickCountAfter++
		}
	}
	if clickCountAfter != clickCountBefore {
		t.Errorf("CmdClick was sent despite submit hold! before=%d after=%d", clickCountBefore, clickCountAfter)
	}
	// Verify pending HIL item was created in DB.
	var status string
	if err := rt.db.DB.QueryRow(`SELECT status FROM hil_pending WHERE id = ? AND profile_id = 'default'`, aw.HILID).Scan(&status); err != nil {
		t.Fatalf("HIL item %s not found in DB: %v", aw.HILID, err)
	}
	if status != "pending" {
		t.Errorf("HIL status = %q, want pending", status)
	}
}

func TestBrowserType(t *testing.T) {
	fake := browserctltest.New()
	tabID := fake.AddTab("http://localhost:3000/edit", browserctl.GroupTitle(), true)
	var lastInput map[string]interface{}
	fake.On(extension.CmdInput, func(cmd *extension.Command) (any, error) {
		lastInput = cmd.Params
		if cmd.Params["selector"] == "select#role" {
			return map[string]any{"selected": []string{"Admin"}}, nil
		}
		return map[string]any{"ok": true}, nil
	})
	s, _ := newBrowserTestServer(t, true, fake)

	// Normal replace typing.
	raw, err := callToolDefault(context.Background(), s, "browser_type",
		json.RawMessage(`{"tab":`+itoa(int64(tabID))+`,"selector":"input[name=q]","text":"hello"}`))
	if err != nil {
		t.Fatalf("browser_type: %v", err)
	}
	if lastInput["clearFirst"] != true || lastInput["text"] != "hello" {
		t.Errorf("input params = %v, want clearFirst=true text=hello", lastInput)
	}
	if !strings.Contains(raw, `"typed": 5`) {
		t.Errorf("unexpected type output: %s", raw)
	}

	// Append typing.
	_, err = callToolDefault(context.Background(), s, "browser_type",
		json.RawMessage(`{"tab":`+itoa(int64(tabID))+`,"selector":"input[name=q]","text":" world","append":true}`))
	if err != nil {
		t.Fatalf("browser_type append: %v", err)
	}
	if lastInput["clearFirst"] != false {
		t.Errorf("append input clearFirst = %v, want false", lastInput["clearFirst"])
	}

	// Select dropdown response.
	selRaw, err := callToolDefault(context.Background(), s, "browser_type",
		json.RawMessage(`{"tab":`+itoa(int64(tabID))+`,"selector":"select#role","text":"Admin"}`))
	if err != nil {
		t.Fatalf("browser_type select: %v", err)
	}
	if !strings.Contains(selRaw, `"selected"`) || !strings.Contains(selRaw, `"Admin"`) {
		t.Errorf("unexpected select output: %s", selRaw)
	}
}

func TestBrowserScreenshot(t *testing.T) {
	fake := browserctltest.New()
	tabID := fake.AddTab("http://localhost:3000/page", browserctl.GroupTitle(), true)
	fakePNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	var shotParams map[string]interface{}
	fake.On(extension.CmdScreenshot, func(cmd *extension.Command) (any, error) {
		shotParams = cmd.Params
		return map[string]any{
			"data":   base64.StdEncoding.EncodeToString(fakePNG),
			"mime":   "image/png",
			"width":  1280,
			"height": 720,
		}, nil
	})

	// Read-only server (AllowMutations: false) can still take screenshots.
	s, _ := newBrowserTestServer(t, false, fake)
	outPath := filepath.Join(t.TempDir(), "shot.png")
	raw, err := callToolDefault(context.Background(), s, "browser_screenshot",
		json.RawMessage(`{"tab":`+itoa(int64(tabID))+`,"full":true,"width":1280,"height":720,"media":"dark","out":`+mustJSON(outPath)+`}`))
	if err != nil {
		t.Fatalf("browser_screenshot: %v", err)
	}
	if shotParams["mode"] != "full" {
		t.Errorf("screenshot mode = %v, want full", shotParams["mode"])
	}
	var res struct {
		Path   string `json:"path"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("unmarshal screenshot: %v", err)
	}
	if res.Path != outPath || res.Width != 1280 || res.Height != 720 {
		t.Fatalf("unexpected screenshot result: %+v", res)
	}
	data, err := os.ReadFile(outPath)
	if err != nil || len(data) != len(fakePNG) {
		t.Fatalf("saved screenshot file: len=%d err=%v", len(data), err)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
