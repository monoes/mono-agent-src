package main

// An agent's commands on a real site, against a page whose own scripts send by
// fetch (which the submit guard does not see): on a line break typed or
// pasted, on any Enter, and when an auto-saving dropdown changes. Opt-in, in a
// real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
)

const autoSendPage = `<!doctype html><meta charset="utf-8">
<textarea id="box"></textarea><input id="line"><div id="rich" contenteditable="true"></div>
<div id="widget" role="combobox" tabindex="0">pick one</div>
<form id="f" onsubmit="return false"><textarea id="infield"></textarea><input id="a"><input id="b"></form>
<a id="link" href="#x">Docs</a><button id="more" type="button">More</button>
<button id="pub" type="button" onclick="send()">sendNow</button>
<select id="state"><option value="draft" selected>Draft</option><option value="v2">Publish</option>
<option value="publish">Go live</option><option value="arch">Archive</option></select>
<select id="forms"><option value="none" selected>None</option><option value="p2">Published</option><option value="send_now">Queue</option>
<option value="publish_now">Right away</option><option value="x1">sendNow</option><option value="x2">Posting</option></select>
<select id="aud"><option value="none" selected>None</option><option value="v">Publish draft</option></select>
<script>
window.sends = 0;
const send = () => { window.sends++; fetch("/send", { method: "POST", body: "x", keepalive: true }); };
const breaks = (s) => /[\r\n\u2028\u2029\v\f\u0085]/.test(String(s || ""));
for (const t of ["keydown", "keypress", "keyup"]) document.addEventListener(t, (e) => { if (e.key === "Enter" || e.keyCode === 13) send(); }, true);
document.addEventListener("input", (e) => { if (breaks(e.data) || /insert(LineBreak|Paragraph)/.test(e.inputType || "")) send(); }, true);
document.addEventListener("paste", (e) => { if (breaks(e.clipboardData.getData("text/plain"))) send(); }, true);
document.addEventListener("change", (e) => {
  if (e.target.id === "state" && ["v2", "publish"].includes(e.target.value)) send();
  if ((e.target.id === "forms" || e.target.id === "aud") && e.target.value !== "none") send();
}, true);
</script>`

func newSendTest(t *testing.T) (*browserTest, *browserctltest.RealPage) {
	t.Helper()
	bt := newBrowserTest(t, true)
	page := browserctltest.NewRealPage(t, autoSendPage)
	old := browserBridge
	browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
	t.Cleanup(func() { browserBridge = old })
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
		t.Fatal(err)
	}
	if page.Eval("typeof window.sends") != "number" {
		t.Fatal("the page's script did not run: the check would prove nothing")
	}
	return bt, page
}

// held runs an agent's command and reports the approval it waits for; a send
// before any approval, or no approval asked for, fails the test.
func held(t *testing.T, bt *browserTest, page *browserctltest.RealPage, args ...string) string {
	t.Helper()
	before := page.Sends()
	out, err := bt.run(append(args, "--tab", itoa(page.TabID))...)
	time.Sleep(100 * time.Millisecond)
	if n := page.Sends() - before; n != 0 {
		t.Errorf("%q sent %d time(s) without approval", args, n)
	}
	if exitCodeFor(err) != 3 || !strings.Contains(out, `"awaiting_approval"`) {
		t.Errorf("%q did not wait for approval: %v %s", args, err, out)
		return ""
	}
	return strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
}

func approve(t *testing.T, bt *browserTest, id string) {
	t.Helper()
	t.Setenv("CLAUDECODE", "")
	if _, err := runHIL(t, bt.cfg, "approve", id); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
}

func sent(page *browserctltest.RealPage, before int) bool {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if page.Sends() > before {
			return true
		}
	}
	return false
}

func TestE2EAnAgentsEnterIsNeverSentWithoutApproval(t *testing.T) {
	bt, page := newSendTest(t)
	for _, sel := range []string{"#box", "#line", "#rich", "#widget", "#infield", "#a", "#link", "#more"} {
		held(t, bt, page, "press", "Enter", "--selector", sel)
	}
	for _, key := range []string{"enter", "Return", "Control+Enter", "Meta+Enter", "Shift+Enter", "Alt+Enter"} {
		held(t, bt, page, "press", key, "--selector", "#box")
	}
	// With no --selector, in whatever has the focus.
	page.Eval(`document.getElementById("rich").focus()`)
	held(t, bt, page, "press", "Enter")
	// With nothing to show a person, it is refused, not sent.
	page.Eval(`document.activeElement.blur()`)
	if out, err := bt.run("press", "Enter", "--tab", itoa(page.TabID)); err == nil || page.Sends() != 0 {
		t.Errorf("Enter with nothing focused: %v %s (sends %d)", err, out, page.Sends())
	}
}

func TestE2EAnAgentsLineBreakIsNeverTypedWithoutApproval(t *testing.T) {
	bt, page := newSendTest(t)
	for _, text := range []string{"hi\nthere", "hi\n", "hi\r", "hi\u2028there", "hi\u2029", "a\vb", "a\fb", "a\u0085b"} {
		for _, sel := range []string{"#box", "#line", "#rich", "#infield"} {
			held(t, bt, page, "type", sel, text)
		}
	}
	held(t, bt, page, "type", "#box", "more\n", "--append")
	// Text with no line break is typed as before.
	for _, sel := range []string{"#box", "#line", "#rich"} {
		if out, err := bt.run("type", sel, "hello there", "--tab", itoa(page.TabID)); err != nil || page.Sends() != 0 {
			t.Errorf("type %s: %v %s (sends %d)", sel, err, out, page.Sends())
		}
	}
}

func TestE2EAnAgentsPublishingChoiceWaitsForApproval(t *testing.T) {
	bt, page := newSendTest(t)
	for _, args := range [][]string{
		{"select", "#state", "Publish"}, {"select", "#state", "v2"}, {"select", "#state", "publish"}, {"select", "#state", "Go live"},
		{"select", "#state", "  publish "}, {"type", "#state", "Publish"}, {"type", "#state", "Go live"},
	} {
		held(t, bt, page, args...)
	}
	if out, err := bt.run("select", "#state", "Archive", "--tab", itoa(page.TabID)); err != nil || page.Sends() != 0 {
		t.Errorf("an ordinary choice: %v %s", err, out)
	}
}

// What a person approved happens once, as long as the page still shows it.
func TestE2EAnApprovedEnterTextAndChoiceGoThroughOnce(t *testing.T) {
	bt, page := newSendTest(t)
	if _, err := bt.run("type", "#box", "ship it", "--tab", itoa(page.TabID)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		verb string
		args []string
	}{
		{"press", []string{"press", "Enter", "--selector", "#box"}},
		{"type", []string{"type", "#line", "two\nlines"}},
		{"select", []string{"select", "#state", "Publish"}},
	} {
		id := held(t, bt, page, tc.args...)
		if id == "" {
			continue
		}
		before := page.Sends()
		if _, err := bt.run(tc.verb, "--hil", id); jsonCode(err) != "submit_pending" || page.Sends() != before {
			t.Errorf("%s --hil before approval: %v", tc.verb, err)
		}
		approve(t, bt, id)
		if _, err := bt.run("submit", "--hil", id); err == nil || page.Sends() != before {
			t.Errorf("browser submit took a held %s: %v", tc.verb, err)
		}
		if out, err := bt.run(tc.verb, "--hil", id); err != nil {
			t.Errorf("approved %s: %v %s", tc.verb, err, out)
		}
		if !sent(page, before) {
			t.Errorf("the approved %s did not happen", tc.verb)
		}
		time.Sleep(200 * time.Millisecond)
		after := page.Sends()
		if _, err := bt.run(tc.verb, "--hil", id); jsonCode(err) != "submit_consumed" || page.Sends() != after {
			t.Errorf("%s used twice: %v", tc.verb, err)
		}
	}
	// A box changed after the approval was asked for is not sent.
	id := held(t, bt, page, "press", "Enter", "--selector", "#box")
	if id == "" {
		return
	}
	approve(t, bt, id)
	page.Eval(`document.getElementById("box").value = "something else entirely"`)
	before := page.Sends()
	if _, err := bt.run("press", "--hil", id); jsonCode(err) != "submit_changed" || page.Sends() != before {
		t.Errorf("a changed box: %v (sends %d -> %d)", err, before, page.Sends())
	}
}

// Every form of a held word, joined or in camel case, is the word.
func TestE2EAPublishingChoiceIsHeldInAnyFormOfTheWord(t *testing.T) {
	bt, page := newSendTest(t)
	for _, args := range [][]string{
		{"select", "#forms", "Published"}, {"select", "#forms", "send_now"}, {"type", "#forms", "publish_now"},
		{"select", "#forms", "sendNow"}, {"select", "#forms", "Posting"}, {"select", "#forms", "p2"}, {"select", "#forms", "Right away"},
		// A click on a control saying it in such a form, outside any form.
		{"click", "#pub"},
	} {
		held(t, bt, page, args...)
	}
}

// An approval is for the option the person saw: relabelled or revalued since,
// it is not chosen.
func TestE2EAnApprovalHoldsTheOptionItNamed(t *testing.T) {
	for name, change := range map[string]struct{ chosen, js string }{
		"relabelled": {"v", `document.querySelector("#aud option[value=v]").textContent = "Publish to ALL subscribers"`},
		"revalued":   {"Publish draft", `document.querySelector("#aud option[value=v]").value = "all_subscribers"`},
	} {
		t.Run(name, func(t *testing.T) {
			bt, page := newSendTest(t)
			id := held(t, bt, page, "select", "#aud", change.chosen)
			if id == "" {
				return
			}
			approve(t, bt, id)
			page.Eval(change.js)
			_, err := bt.run("select", "--hil", id)
			time.Sleep(200 * time.Millisecond)
			if jsonCode(err) != "submit_changed" || page.Sends() != 0 {
				t.Errorf("the changed option: %v (sends %d)", err, page.Sends())
			}
		})
	}
}
