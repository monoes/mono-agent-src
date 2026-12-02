package main

// An approval holds while the pointer is on the control: what a style shows on
// hover, focus or a press changes nothing it is bound to. Opt-in, in a real
// browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
)

const hoverPage = `<!doctype html><meta charset="utf-8">
<style>
.hint, .arrow { display: none }
#hinted:hover .hint, #hinted:focus .hint, #hinted:active .hint, #arrowed:hover .arrow { display: inline }
#shouting:hover { text-transform: uppercase }
#generated:hover::after, #generated:active::before { content: " now" }
#editing:hover [contenteditable] { text-transform: uppercase }
#editing:hover .hint { display: inline }
</style>
<div><textarea>hi</textarea><button id="hinted" type="button" onclick="send()">Send<span class="hint"> to everyone</span></button></div>
<div><textarea>hi</textarea><button id="shouting" type="button" onclick="send()">Send it</button></div>
<form method="post" action="/send"><input name="q" value="1"><button id="arrowed">Send<span class="arrow"> &rarr;</span></button></form>
<form method="post" action="/send"><input name="q" value="1"><button id="generated">Send</button></form>
<form id="editing" method="post" action="/send"><div contenteditable="true">a draft<span class="hint">seen on hover</span></div>
<button id="edited">Send</button></form>
<script>const send = () => fetch("/send", { method: "POST", body: "x", keepalive: true });</script>`

func TestE2EAnApprovalHoldsUnderThePointer(t *testing.T) {
	for _, id := range []string{"hinted", "shouting", "arrowed", "generated", "edited"} {
		t.Run(id, func(t *testing.T) {
			bt := newBrowserTest(t, true)
			page := browserctltest.NewRealPage(t, hoverPage)
			page.GuardSubmits()
			old := browserBridge
			browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
			t.Cleanup(func() { browserBridge = old })
			if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
				t.Fatal(err)
			}
			held := held(t, bt, page, "click", "#"+id)
			if held == "" {
				return
			}
			approve(t, bt, held)
			out, err := bt.run("submit", "--hil", held)
			if err != nil || !sent(page, 0) {
				t.Fatalf("the approved click was not made: %v %s", err, out)
			}
			time.Sleep(200 * time.Millisecond)
			if n := page.Sends(); n != 1 {
				t.Errorf("sends %d: %s", n, out)
			}
		})
	}
}

// A control or a draft changed in the document is still refused, whatever
// shows it.
func TestE2EAnApprovalRefusesARelabelledControl(t *testing.T) {
	for name, tc := range map[string]struct{ id, change string }{
		"a hidden span's text":       {"hinted", `document.querySelector("#hinted .hint").textContent = " and delete the account"`},
		"aria-label":                 {"shouting", `document.querySelector("#shouting").setAttribute("aria-label", "Delete everything")`},
		"the text":                   {"generated", `document.querySelector("#generated").textContent = "Delete"`},
		"a hidden part of the draft": {"edited", `document.querySelector("#editing .hint").textContent = "something else"`},
		"a line break in the draft":  {"edited", `document.querySelector("#editing [contenteditable]").prepend(document.createElement("br"))`},
	} {
		t.Run(name, func(t *testing.T) {
			bt := newBrowserTest(t, true)
			page := browserctltest.NewRealPage(t, hoverPage)
			page.GuardSubmits()
			old := browserBridge
			browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
			t.Cleanup(func() { browserBridge = old })
			if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
				t.Fatal(err)
			}
			held := held(t, bt, page, "click", "#"+tc.id)
			if held == "" {
				return
			}
			approve(t, bt, held)
			page.Eval(tc.change)
			_, err := bt.run("submit", "--hil", held)
			time.Sleep(200 * time.Millisecond)
			if jsonCode(err) != "submit_changed" || page.Sends() != 0 {
				t.Errorf("the changed control: %v (sends %d)", err, page.Sends())
			}
		})
	}
}
