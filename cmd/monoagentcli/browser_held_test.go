package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
)

// heldPage answers the target script with a textarea, or a dropdown whose
// choice is label.
func heldPage(bt *browserTest, kind, label string) {
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		expr, _ := c.Params["expression"].(string)
		if !strings.HasPrefix(expr, "/*mono:target*/") {
			return map[string]any{"result": map[string]any{"found": true}}, nil
		}
		res := map[string]any{"found": true, "selector": "#e", "kind": kind, "label": "Message", "value": "draft", "digest": "d"}
		if kind == "select" {
			res["choices"] = []any{map[string]any{"wanted": label, "label": label, "value": label}}
		}
		return map[string]any{"result": res}, nil
	})
}

func typedOrChosen(bt *browserTest) int {
	return len(paramsOf(bt, extension.CmdInput)) + len(paramsOf(bt, "select_option"))
}

// Only an agent on a site whose submits are gated is held.
func TestTypeAndSelectAreHeldOnlyWhereSubmitsAre(t *testing.T) {
	for _, tc := range []struct {
		name  string
		url   string
		agent bool
		level string
		held  bool
	}{
		{"an agent on a real site", "https://example.com/", true, "", true},
		{"an agent on a local page", "http://localhost:3000/", true, "", false},
		{"an agent at full-no-approvals", "https://example.com/", true, browserctl.LevelFullNoApprovals, false},
		{"a person", "https://example.com/", false, "", false},
	} {
		for _, args := range [][]string{{"type", "#e", "a\nb"}, {"select", "#e", "Publish"}, {"type", "#e", "Publish"}} {
			bt := newBrowserTest(t, tc.agent)
			bt.fake.AddTab(tc.url, "Coder · Agent", true)
			allowExample(t, bt)
			if tc.level != "" {
				setLevels(t, bt, map[string]string{browserctl.KindOther: tc.level})
			}
			kind := "textarea"
			if args[0] == "select" || args[2] == "Publish" {
				kind = "select"
			}
			heldPage(bt, kind, "Publish")
			if args[0] == "select" {
				bt.fake.On("select_option", func(*extension.Command) (any, error) { return map[string]any{"selected": []string{"Publish"}}, nil })
			}
			out, err := bt.run(args...)
			if tc.held != (exitCodeFor(err) == 3 && strings.Contains(out, "awaiting_approval")) || tc.held != (typedOrChosen(bt) == 0) {
				t.Errorf("%s, %q: %v %s (sent %d), want held=%v", tc.name, args, err, out, typedOrChosen(bt), tc.held)
			}
		}
	}
}

// --hil takes nothing else, and only an item of its own kind.
func TestHILOfAHeldActionTakesNothingElse(t *testing.T) {
	bt := newBrowserTest(t, true)
	for _, args := range [][]string{
		{"press", "Enter", "--hil", "x"}, {"press", "--hil", "x", "--selector", "#a"}, {"type", "#a", "t", "--hil", "x"},
		{"type", "--hil", "x", "--append"}, {"select", "#a", "v", "--hil", "x"}, {"press"}, {"type", "#a"}, {"select", "#a"},
	} {
		if _, err := bt.run(args...); err == nil || len(bt.fake.Calls()) != 0 {
			t.Errorf("%q was taken: %v", args, err)
		}
	}
	bt.fake.AddTab("https://example.com/", "Coder · Agent", true)
	allowExample(t, bt)
	heldPage(bt, "textarea", "")
	out, err := bt.run("type", "#e", "a\nb")
	if exitCodeFor(err) != 3 {
		t.Fatalf("type: %v %s", err, out)
	}
	id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
	approve(t, bt, id)
	for _, verb := range []string{"press", "select"} {
		if _, err := bt.run(verb, "--hil", id); err == nil || !strings.Contains(err.Error(), "browser type --hil") || typedOrChosen(bt) != 0 {
			t.Errorf("%s took a held type: %v", verb, err)
		}
	}
	// The refusals handed the approval back.
	if res := bt.runJSON("type", "--hil", id); res["status"] != "done" {
		t.Fatalf("approved type = %v", res)
	}
	if in := paramsOf(bt, extension.CmdInput); len(in) != 1 || in[0]["text"] != "a\nb" || in[0]["clearFirst"] != true {
		t.Fatalf("input = %v", in)
	}
}

// A fill on a real site is the guarded one, which an older extension cannot do:
// it is refused before anyone is asked, and an approval is not used up.
func TestAGatedFillNeedsAnExtensionThatGuardsIt(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("https://example.com/apply", "Coder · Agent", true)
	allowExample(t, bt)
	answerFormRun(bt)
	bt.fake.Version = "1.13.0"
	if _, err := bt.run("fill"); jsonCode(err) != "extension_outdated" {
		t.Fatalf("fill through an older extension: %v", err)
	}
	if n := len(formRunCalls(bt)); n != 0 {
		t.Fatalf("form_run sent %d times", n)
	}
	bt.fake.Version = ""
	out, err := bt.run("fill")
	if exitCodeFor(err) != 3 || !strings.Contains(out, "awaiting_approval") {
		t.Fatalf("fill: %v %s", err, out)
	}
	id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
	approve(t, bt, id)
	bt.fake.Version = "1.13.0"
	if _, err := bt.run("fill", "--hil", id); err == nil || len(formRunCalls(bt)) != 0 {
		t.Fatalf("approved fill through an older extension: %v", err)
	}
	bt.fake.Version = ""
	if _, err := bt.run("fill", "--hil", id); err != nil {
		t.Fatalf("approved fill: %v", err)
	}
	if calls := formRunCalls(bt); len(calls) != 1 || calls[0].Params["guarded"] != true {
		t.Fatalf("form_run = %v", calls)
	}
}

// An approved action lets no form submit through: one it sets off is held for
// its own approval, with the form shown.
func TestAnApprovedActionAllowsNoSubmit(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("https://example.com/", "Coder · Agent", true)
	allowExample(t, bt)
	heldPage(bt, "textarea", "")
	out, err := bt.run("type", "#e", "a\nb")
	if exitCodeFor(err) != 3 {
		t.Fatalf("type: %v %s", err, out)
	}
	id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
	approve(t, bt, id)
	bt.runJSON("type", "--hil", id)
	armed := 0
	for _, p := range paramsOf(bt, extension.CmdSubmitGuard) {
		switch p["action"] {
		case extension.SubmitGuardAllowOnce:
			t.Fatalf("a submit was allowed: %v", p)
		case extension.SubmitGuardArm:
			armed++
		}
	}
	if armed == 0 {
		t.Fatal("the guard was not armed")
	}
}
