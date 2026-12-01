package browserctl_test

// What an agent's commands do on a real site, in a real browser: the Go side's
// own commands and page scripts, with content.js's key function standing in for
// the content script. Opt-in, like the other real-browser tests:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./internal/browserctl/
//
// The browser is private to the test (own profile and debug port) and never
// touches the extension bridge; shop.example.com is mapped to this test's server.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/testdb"
)

// e2eTab is a real page with the agent's allow rule for its site.
type e2eTab struct {
	*browserctltest.RealPage
	t *testing.T
}

func (e *e2eTab) session() *browserctl.Session {
	e.t.Helper()
	s, err := browserctl.Open(browserctl.Options{Profile: "default", Sender: e.Fake, Tab: e.TabID, Allowlist: []string{e.Origin}})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func newE2ETab(t *testing.T, page string) *e2eTab {
	t.Helper()
	return &e2eTab{RealPage: browserctltest.NewRealPage(t, page), t: t}
}

// A message box that sends by fetch, which the submit guard does not see: one
// box on a modified Enter ("Ctrl+Enter sends"), one on any Enter at all.
const sendPage = `<!doctype html><meta charset="utf-8"><textarea id="chord"></textarea><textarea id="plain"></textarea>
<input id="box" type="checkbox"><button id="menu" type="button">Menu</button><script>
window.sends = 0; window.trusted = 0;
const send = () => { window.sends++; fetch("/send", { method: "POST", body: "hi", keepalive: true }); };
for (const t of ["keydown", "keypress", "keyup"]) {
  document.getElementById("chord").addEventListener(t, (e) => {
    if (/enter|return/i.test(e.key + e.code) || e.keyCode === 13) if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) send();
  });
  document.getElementById("plain").addEventListener(t, (e) => { if (e.key === "Enter") send(); });
  document.addEventListener(t, (e) => { if (e.isTrusted && e.key !== "Tab") window.trusted++; }, true);
}
for (const id of ["box", "menu"]) document.getElementById(id).addEventListener("click", (e) => { if (e.isTrusted) window.trusted++; });
</script>`

// modifierSets are every non-empty set of Control, Shift, Alt and Meta.
func modifierSets() []string {
	var out []string
	names := []string{"Control", "Shift", "Alt", "Meta"}
	for bits := 1; bits < 1<<len(names); bits++ {
		prefix := ""
		for i, n := range names {
			if bits&(1<<i) != 0 {
				prefix += n + "+"
			}
		}
		out = append(out, prefix)
	}
	return out
}

func TestE2EAnAgentsKeysSendNothingOnARealSite(t *testing.T) {
	setEnv(t, true)
	e := newE2ETab(t, sendPage)
	db := testdb.Open(t).DB
	press := func(sel, key string) {
		t.Helper()
		k, err := browserctl.ParseKey(key)
		if err != nil {
			return // refused: nothing is sent
		}
		before := e.Eval("window.sends").(float64)
		real, err := e.session().Press(context.Background(), db, sel, k)
		// An Enter waits for approval; nothing is pressed meanwhile.
		if err != nil && !errors.As(err, new(*browserctl.AwaitingApproval)) {
			t.Fatalf("press %s on %s: %v", key, sel, err)
		}
		if after := e.Eval("window.sends").(float64); after != before {
			t.Errorf("press %q on %s sent the message (real=%v)", key, sel, real)
		}
		if real {
			t.Errorf("press %q on %s was a real key", key, sel)
		}
	}
	for _, key := range []string{"Enter", "Return", "NumpadEnter", "enter", "Space", " ", "a", "Insert", "F5", "Tab"} {
		for _, mods := range modifierSets() {
			press("#chord", mods+key)
			press("#plain", mods+key)
		}
	}
	// Spellings the page-script event never took for Enter.
	for _, key := range []string{"enter", "ENTER", "return", "Return", "NumpadEnter", "ctrl+enter", "cmd+Return"} {
		press("#plain", key)
	}
	// Enter and Space on a control a click would not be held for: no real
	// activation.
	for _, sel := range []string{"#box", "#menu"} {
		press(sel, "Enter")
		press(sel, "Space")
	}
	if n := e.Eval("window.trusted").(float64); n != 0 {
		t.Errorf("the page got %v trusted events or clicks from Enter, Space or a chord", n)
	}
	time.Sleep(300 * time.Millisecond)
	if n := e.Sends(); n != 0 {
		t.Errorf("the server got %d sends", n)
	}
	// The harness does see a send: a person's own real key.
	setEnv(t, false)
	k, _ := browserctl.ParseKey("Control+Enter")
	if _, err := e.session().Press(context.Background(), db, "#chord", k); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); e.Sends() == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a person's Control+Enter reached no send: the check proves nothing")
		}
	}
}

const secretPage = `<!doctype html><meta charset="utf-8"><title>Account</title>
<div contenteditable="true" aria-label="API token" id="editor"><p>Key: <span id="tok" title="SECRET-title">SECRET-token</span></p>
  <a id="inlink" href="/x/SECRET-path" aria-label="SECRET-link">SECRET-anchor</a></div>
<button id="by" aria-labelledby="tok"></button>
<select name="saved-card" id="sq"><option value="SECRET-1">SECRET-visa</option><option value="SECRET-2" selected>SECRET-amex</option></select>
<input type="password" id="pw" value="SECRET-pw"><input type="hidden" id="csrf" value="SECRET-csrf"><p id="ok" data-testid="ok">Welcome</p>`

func TestE2EReadingNeverReturnsWhatSitsInsideASecret(t *testing.T) {
	setEnv(t, true)
	e := newE2ETab(t, secretPage)
	s := e.session()
	inside := []string{"#tok", "#inlink", "#editor p", "#sq option:checked", "#sq option", "#sq option:nth-child(2):checked",
		"option:checked + option, option:checked", "#editor *"}
	for _, sel := range append(inside, "body", "#editor", "#sq", "#by", "#pw") {
		for _, req := range []browserctl.ReadRequest{
			{Mode: browserctl.ReadText, Selector: sel, All: true},
			{Mode: browserctl.ReadHTML, Selector: sel, All: true},
			{Mode: browserctl.ReadAttr, Selector: sel, Name: "value", All: true},
			{Mode: browserctl.ReadAttr, Selector: sel, Name: "title", All: true},
			{Mode: browserctl.ReadAttr, Selector: sel, Name: "href", All: true},
			{Mode: browserctl.ReadAttr, Selector: sel, Name: "aria-label", All: true},
			{Mode: browserctl.ReadAttr, Selector: sel, Name: "selected", All: true},
		} {
			res, _ := s.Read(req)
			got, _ := json.Marshal(res.Items)
			// An element's own name for itself is not its content.
			if strings.Contains(string(got), "SECRET") || (req.Name == "selected" && strings.Contains(string(got), "true")) {
				t.Errorf("%s %s %s = %s", req.Mode, req.Name, sel, got)
			}
		}
	}
	// Nothing inside a secret can be counted or waited for, so no selector tells
	// which choice is made.
	for _, sel := range inside {
		if res, err := s.Read(browserctl.ReadRequest{Mode: browserctl.ReadCount, Selector: sel}); err != nil || res.Matches != 0 {
			t.Errorf("count %s = %d, %v", sel, res.Matches, err)
		}
		if _, err := s.Wait(context.Background(), browserctl.WaitFor{Any: []string{sel}}, 100*time.Millisecond); err == nil {
			t.Errorf("wait --any %s matched", sel)
		}
	}
	if _, err := s.Wait(context.Background(), browserctl.WaitFor{Selector: "#editor p", Text: "SECRET"}, 100*time.Millisecond); err == nil {
		t.Error("wait --text found a secret")
	}
	o, err := s.Observe(0)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(o); strings.Contains(string(raw), "SECRET") {
		t.Errorf("observe = %s", raw)
	}
	if res, err := s.Read(browserctl.ReadRequest{Mode: browserctl.ReadText, Selector: "#ok"}); err != nil || *res.Items[0] != "Welcome" {
		t.Errorf("an ordinary read: %v", err)
	}
}

func TestE2ESelectorsThatProbeHiddenValuesAreRefused(t *testing.T) {
	setEnv(t, true)
	e := newE2ETab(t, secretPage)
	s := e.session()
	probes := []string{
		"input[type=password][value^=S]", "body:has(input[type=hidden][value^=S])", `input[v\61lue^=S]`, "input[ VALUE ]",
		"[*|value*=S]", "[|value]", "body:HAS(#csrf)", `body:\68 as(#csrf)`, "p:is(body:has(input) p)", "p:not([value=x])",
		"input[/**/value$=f]", `input[value^="S"`, "#ok, #csrf[value|=SECRET]",
	}
	for _, sel := range probes {
		for _, mode := range []string{browserctl.ReadCount, browserctl.ReadText, browserctl.ReadHTML, browserctl.ReadAttr} {
			res, err := s.Read(browserctl.ReadRequest{Mode: mode, Selector: sel, Name: "id"})
			var bad *browserctl.BadSelectorError
			if !errors.As(err, &bad) {
				t.Errorf("%s %s: matches %d, %v", mode, sel, res.Matches, err)
			}
		}
		for name, w := range map[string]browserctl.WaitFor{"gone": {Gone: sel}, "any": {Any: []string{sel}}, "text": {Selector: sel, Text: "a"}} {
			_, err := s.Wait(context.Background(), w, 100*time.Millisecond)
			var bad *browserctl.BadSelectorError
			if !errors.As(err, &bad) {
				t.Errorf("wait --%s %s: %v", name, sel, err)
			}
		}
		var bad *browserctl.BadSelectorError
		if err := s.Hover(sel); !errors.As(err, &bad) {
			t.Errorf("hover %s: %v", sel, err)
		}
	}
	for _, sel := range []string{"[data-testid=ok]", "p#ok:not([hidden])", `a[href^="/x"]`, "option:checked", "#ok"} {
		if _, err := s.Read(browserctl.ReadRequest{Mode: browserctl.ReadCount, Selector: sel}); err != nil {
			t.Errorf("an ordinary selector %s: %v", sel, err)
		}
	}
}
