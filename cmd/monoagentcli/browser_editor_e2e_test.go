package main

// A held send beside a rich-text editor that rearranges its own furniture
// when it loses the focus, as ProseMirror does. Opt-in, in a real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
)

// Each editor is focused with its widgets in when the send is asked for, and
// loses them (or changes) when the press takes the focus.
const editorPage = `<!doctype html><meta charset="utf-8">
<div id="box"><div id="ed" contenteditable="true"><p>the draft</p></div>
<button id="send" type="button" onclick="send()">Send</button></div>
<form method="post" action="/send"><div id="fed" contenteditable="true"><p>the draft</p></div><button id="fsend">Send</button></form>
<div><div id="ted" contenteditable="true"><p>the draft</p></div>
<button id="tsend" type="button" style="display:none" onmousedown="event.preventDefault()" onclick="send()">Send</button></div>
<script>
const send = () => fetch("/send", { method: "POST", body: "x", keepalive: true });
window.watch = (id, onFocus, onBlur) => {
  const ed = document.getElementById(id), p = ed.querySelector("p");
  ed.addEventListener("focus", () => onFocus(ed, p));
  ed.addEventListener("blur", () => onBlur(ed, p));
};
const el = (html) => { const t = document.createElement("template"); t.innerHTML = html; return t.content; };
// The widgets: what an editor puts in around the caret, none of it content.
window.furnish = (ed, p) => p.append(el('<img alt="" class="ProseMirror-separator" data-w>' +
  '<span class="caret-widget" data-w></span>' + String.fromCodePoint(0x200b) + '<img data-w><br class="ProseMirror-trailingBreak" data-w>'));
window.strip = (ed, p) => { p.querySelectorAll("[data-w]").forEach((n) => n.remove()); p.normalize();
  p.lastChild.nodeValue = p.lastChild.nodeValue.replace(String.fromCodePoint(0x200b), ""); };
</script>`

func newEditorPage(t *testing.T) (*browserTest, *browserctltest.RealPage) {
	t.Helper()
	bt := newBrowserTest(t, true)
	page := browserctltest.NewRealPage(t, editorPage)
	page.GuardSubmits()
	old := browserBridge
	browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
	t.Cleanup(func() { browserBridge = old })
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
		t.Fatal(err)
	}
	return bt, page
}

func newEditorTest(t *testing.T, button, editor, onBlur string) (*browserTest, *browserctltest.RealPage, string) {
	t.Helper()
	bt, page := newEditorPage(t)
	page.Eval(`watch("` + editor + `", furnish, ` + onBlur + `); document.getElementById("` + editor + `").focus()`)
	if page.Eval(`document.querySelectorAll("[data-w]").length`) == float64(0) {
		t.Fatal("the editor has no widgets: the check would prove nothing")
	}
	return bt, page, held(t, bt, page, "click", "#"+button)
}

func TestE2EAnEditorsWidgetsDoNotChangeWhatWasApproved(t *testing.T) {
	for name, where := range map[string][2]string{"beside the editor": {"send", "ed"}, "in a form": {"fsend", "fed"}} {
		t.Run(name, func(t *testing.T) {
			bt, page, id := newEditorTest(t, where[0], where[1], "strip")
			if id == "" {
				return
			}
			approve(t, bt, id)
			out, err := bt.run("submit", "--hil", id)
			if err != nil || !sent(page, 0) {
				t.Fatalf("the approved send was not made: %v %s", err, out)
			}
			time.Sleep(200 * time.Millisecond)
			if n := page.Sends(); n != 1 {
				t.Errorf("sends %d: %s", n, out)
			}
		})
	}
}

// Taking the focus is the page's code running: whatever it changes then, the
// approval is used, and running it again sends nothing more.
func TestE2EAChangeAsTheFocusLeavesUsesTheApproval(t *testing.T) {
	for name, tc := range map[string]struct {
		onBlur string
		sends  int
	}{
		"a draft rewritten":       {`(ed, p) => p.prepend("rewritten: ")`, 0},
		"sent, cleared, restored": {`(ed, p) => { send(); const was = p.textContent; p.textContent = ""; setTimeout(() => { p.textContent = was; }, 100); }`, 1},
	} {
		for where, ids := range map[string][2]string{"beside the editor": {"send", "ed"}, "in a form": {"fsend", "fed"}} {
			t.Run(name+" "+where, func(t *testing.T) {
				bt, page, id := newEditorTest(t, ids[0], ids[1], tc.onBlur)
				if id == "" {
					return
				}
				approve(t, bt, id)
				_, first := bt.run("submit", "--hil", id)
				time.Sleep(300 * time.Millisecond)
				page.Eval(`document.getElementById("` + ids[1] + `").focus()`)
				_, second := bt.run("submit", "--hil", id)
				time.Sleep(300 * time.Millisecond)
				it, _ := browserctl.GetSubmitItem(t.Context(), bt.db().DB, "default", id)
				if jsonCode(first) != "submit_may_have_been_sent" || jsonCode(second) != "submit_consumed" ||
					page.Sends() != tc.sends || it.Status != "consumed" {
					t.Errorf("sends %d (want %d), approval %s: %v; %v", page.Sends(), tc.sends, it.Status, first, second)
				}
			})
		}
	}
}

// A button whose press keeps the focus in the editor takes it from nothing:
// what the editor would do on losing it does not happen, and the send is made.
func TestE2EAPressThatKeepsTheFocusIsMade(t *testing.T) {
	bt, page := newEditorPage(t)
	page.Eval(`watch("ed", () => {}, (ed, p) => p.prepend("rewritten: ")); document.getElementById("ed").focus();
		document.getElementById("send").addEventListener("mousedown", (e) => e.preventDefault())`)
	id := held(t, bt, page, "click", "#send")
	if id == "" {
		return
	}
	approve(t, bt, id)
	out, err := bt.run("submit", "--hil", id)
	if err != nil || !sent(page, 0) {
		t.Fatalf("the approved send was not made: %v %s", err, out)
	}
	time.Sleep(200 * time.Millisecond)
	if n := page.Sends(); n != 1 {
		t.Errorf("sends %d: %s", n, out)
	}
}

// A send button shown only while its editor has the focus, which its own press
// keeps, is still pressed once.
func TestE2EASendShownOnlyWithTheEditorFocusedIsPressed(t *testing.T) {
	bt, page := newSendOnFocusTest(t)
	id := held(t, bt, page, "click", "#tsend")
	if id == "" {
		return
	}
	approve(t, bt, id)
	out, err := bt.run("submit", "--hil", id)
	if err != nil || !sent(page, 0) {
		t.Fatalf("the approved send was not made: %v %s", err, out)
	}
	time.Sleep(200 * time.Millisecond)
	if n := page.Sends(); n != 1 {
		t.Errorf("sends %d: %s", n, out)
	}
}

func newSendOnFocusTest(t *testing.T) (*browserTest, *browserctltest.RealPage) {
	t.Helper()
	bt, page := newEditorPage(t)
	page.Eval(`watch("ted", () => { tsend.style.display = ""; }, () => { tsend.style.display = "none"; }); document.getElementById("ted").focus()`)
	return bt, page
}
