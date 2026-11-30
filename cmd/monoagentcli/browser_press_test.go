package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
)

// pressPage answers the focus script with focus and the submit gate's scripts
// with a one-form page.
type pressPage struct {
	focus map[string]any
	form  *browserctltest.FormPage
}

func newPressTest(t *testing.T, url string, agent bool) (*browserTest, *pressPage) {
	t.Helper()
	bt := newBrowserTest(t, agent)
	bt.fake.AddTab(url, "Coder · Agent", true)
	pp := &pressPage{form: &browserctltest.FormPage{Action: url + "/post", Method: "post", Selector: "#f", Submit: true,
		Fields: []browserctl.FormField{{Name: "q", Type: "text", Value: "hi"}}}}
	gate := pp.form.Handler()
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		if expr, _ := c.Params["expression"].(string); strings.HasPrefix(expr, "/*mono:focus*/") {
			return map[string]any{"result": pp.focus}, nil
		}
		return gate(c)
	})
	return bt, pp
}

// keysSent counts the real key events and the page-script ones.
func keysSent(bt *browserTest) (real, synthetic int) {
	for _, c := range bt.fake.Calls() {
		if c.Type == extension.CmdCdp && c.Params["method"] == "Input.dispatchKeyEvent" {
			real++
		}
		if c.Type == extension.CmdKeyboardPress {
			synthetic++
		}
	}
	return
}

func allowExample(t *testing.T, bt *browserTest) {
	t.Helper()
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{"https://example.com"}); err != nil {
		t.Fatal(err)
	}
}

func TestPressIsARealKeyOnALocalPage(t *testing.T) {
	bt, _ := newPressTest(t, "http://localhost:3000", true)
	res := bt.runJSON("press", "Enter")
	if real, synthetic := keysSent(bt); real != 2 || synthetic != 0 || res["real"] != true {
		t.Fatalf("real %d synthetic %d: %v", real, synthetic, res)
	}
	var down map[string]any
	for _, c := range bt.fake.Calls() {
		if c.Params["method"] == "Input.dispatchKeyEvent" && down == nil {
			down = c.Params["params"].(map[string]any)
		}
	}
	// The text is what makes the browser run Enter's own action.
	if down["type"] != "keyDown" || down["text"] != "\r" || down["windowsVirtualKeyCode"] != 13 {
		t.Fatalf("keyDown = %v", down)
	}
}

func TestPressEnterThatWouldSubmitARealSiteWaitsForApproval(t *testing.T) {
	for name, focus := range map[string]map[string]any{
		"enter in a field of a form": {"kind": "field", "editable": true, "onTarget": true, "path": "#q", "implicit": true,
			"form": map[string]any{"selector": "#f", "submitter": "#send", "action": "https://example.com/post", "method": "post", "fields": []any{}}},
		"enter on a submit button": {"kind": "control", "onTarget": true, "path": "#send"},
	} {
		t.Run(name, func(t *testing.T) {
			bt, pp := newPressTest(t, "https://example.com", true)
			allowExample(t, bt)
			pp.focus = focus
			out, err := bt.run("press", "Enter")
			if exitCodeFor(err) != 3 || !strings.Contains(out, "awaiting_approval") {
				t.Fatalf("press: exit %d, %v: %s", exitCodeFor(err), err, out)
			}
			if real, synthetic := keysSent(bt); real != 0 || synthetic != 0 {
				t.Fatalf("a held press still sent keys: real %d synthetic %d", real, synthetic)
			}
			id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
			it, err := browserctl.GetSubmitItem(t.Context(), bt.db().DB, "default", id)
			if err != nil || it.Via != browserctl.ViaPress || it.Form.Submitter != "#send" {
				t.Fatalf("item = %+v, %v", it, err)
			}
			t.Setenv("CLAUDECODE", "")
			if _, err := runHIL(t, bt.cfg, "approve", id); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CLAUDECODE", "1")
			if res := bt.runJSON("submit", "--hil", id); res["status"] != "submitted" || pp.form.Triggered != 1 {
				t.Fatalf("approved submit: %v, triggered %d", res, pp.form.Triggered)
			}
		})
	}
}

func TestPressOnARealSiteSendsARealKeyOnlyWhereNothingCanBeSent(t *testing.T) {
	field := map[string]any{"kind": "field", "editable": true, "onTarget": true, "path": "#q"}
	message := map[string]any{"kind": "multiline", "editable": true, "onTarget": true, "path": "#msg"}
	body := map[string]any{"kind": "none", "onTarget": true}
	frame := map[string]any{"kind": "frame", "onTarget": true, "path": "#pay"}
	elsewhere := map[string]any{"kind": "control", "onTarget": false, "path": "#other"}
	for _, tc := range []struct {
		key   string
		focus map[string]any
		args  []string
		real  bool
	}{
		{"Tab", body, nil, true},
		{"Escape", message, nil, true},
		{"ArrowDown", field, nil, true},
		{"Enter", field, nil, false}, // no form: a script may send on it
		{"Enter", message, nil, false},
		{"Control+Enter", message, nil, false},
		{"Enter", body, nil, false},
		{"Enter", frame, nil, false},
		{"Tab", frame, nil, false},
		{"Space", field, nil, true},
		{"a", field, nil, true},
		{"Backspace", message, nil, true},
		{"Control+a", field, nil, true},
		{"l", body, nil, false}, // a site's shortcut, not typing
		{"Delete", body, nil, false},
		{"Control+s", field, nil, false},
		{"Control+v", field, nil, false},
		{"Enter", elsewhere, []string{"--selector", "#row"}, false}, // the target did not take the focus
	} {
		bt, pp := newPressTest(t, "https://example.com", true)
		allowExample(t, bt)
		pp.focus = tc.focus
		res := bt.runJSON(append([]string{"press", tc.key}, tc.args...)...)
		real, synthetic := keysSent(bt)
		if tc.real != (res["real"] == true) || tc.real != (real == 2) || tc.real == (synthetic == 1) {
			t.Errorf("%s on %v: real %d synthetic %d, answer %v, want real=%v", tc.key, tc.focus["kind"], real, synthetic, res["real"], tc.real)
		}
	}
}

// A person's terminal and an agent at full-no-approvals are not gated; an
// agent's clipboard shortcuts are never real, even on a local page.
func TestPressWhoGetsARealKey(t *testing.T) {
	bt, _ := newPressTest(t, "https://example.com", false)
	if res := bt.runJSON("press", "Enter"); res["real"] != true {
		t.Fatalf("a person's Enter: %v", res)
	}
	bt, _ = newPressTest(t, "https://example.com", true)
	setLevels(t, bt, map[string]string{browserctl.KindOther: browserctl.LevelFullNoApprovals})
	if res := bt.runJSON("press", "Enter"); res["real"] != true {
		t.Fatalf("Enter at full-no-approvals: %v", res)
	}
	for _, key := range []string{"Control+v", "Meta+c", "Shift+Insert"} {
		bt, _ = newPressTest(t, "http://localhost:3000", true)
		bt.runJSON("press", key)
		if real, synthetic := keysSent(bt); real != 0 || synthetic != 1 {
			t.Errorf("an agent's %s: real %d synthetic %d", key, real, synthetic)
		}
	}
	bt, _ = newPressTest(t, "http://localhost:3000", true)
	if _, err := bt.run("press", "Entr"); exitCodeFor(err) != 3 {
		t.Fatalf("an unknown key: %v", err)
	}
}

// A tab the extension cannot use is reported with its reason, never as a site
// grant to ask the user for (an older extension's wording included).
func TestAnUnusableTabIsReportedWithACodeAndNoSiteGrant(t *testing.T) {
	for said, code := range map[string]string{
		`tab_blank: "click" found no page in tab 101 yet`:                                                      "tab_blank",
		`page_not_drivable: "click" cannot run on tab 101: the extension may not drive this chrome: page`:      "page_not_drivable",
		`Site not authorized for "click" — grant access to this tab's site in the MonoAgent side panel first.`: "tab_blank",
	} {
		bt := newBrowserTest(t, false)
		bt.fake.AddTab("http://localhost:3000/", "", true)
		bt.fake.On(extension.CmdClick, func(*extension.Command) (any, error) { return nil, errors.New(said) })
		_, err := bt.run("click", "#go")
		if exitCodeFor(err) != 3 || jsonCode(err) != code || strings.Contains(err.Error(), "side panel") {
			t.Errorf("%q: exit %d code %q: %v", said, exitCodeFor(err), jsonCode(err), err)
		}
	}
}
