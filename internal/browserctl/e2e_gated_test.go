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
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
)

// e2eTab is one page of a private browser behind a fake bridge.
type e2eTab struct {
	t       *testing.T
	fake    *browserctltest.Fake
	cdp     func(method string, params map[string]interface{}) (map[string]interface{}, error)
	origin  string
	id      int
	posts   *atomic.Int32
	contain string // content.js's key functions
}

func (e *e2eTab) eval(js string) interface{} {
	e.t.Helper()
	res, err := e.cdp("Runtime.evaluate", map[string]interface{}{"expression": js, "returnByValue": true, "awaitPromise": true})
	if err != nil || res["exceptionDetails"] != nil {
		e.t.Fatalf("evaluate %.80s: %v %v", js, err, res["exceptionDetails"])
	}
	v, _ := res["result"].(map[string]interface{})
	return v["value"]
}

func (e *e2eTab) session() *browserctl.Session {
	e.t.Helper()
	s, err := browserctl.Open(browserctl.Options{Profile: "p1", Sender: e.fake, Tab: e.id, Allowlist: []string{e.origin}})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func newE2ETab(t *testing.T, page string) *e2eTab {
	t.Helper()
	bin := os.Getenv("MONOAGENT_E2E_BROWSER")
	if bin == "" {
		t.Skip("set MONOAGENT_E2E_BROWSER to run against a real browser")
	}
	posts := &atomic.Int32{}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/send" {
			posts.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	t.Cleanup(site.Close)
	_, port, _ := net.SplitHostPort(site.Listener.Addr().String())
	origin := "http://shop.example.com:" + port

	dir, err := os.MkdirTemp("", "browserctl-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	args := []string{"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir, "--no-first-run",
		"--no-default-browser-check", "--disable-gpu", "--host-resolver-rules=MAP shop.example.com 127.0.0.1"}
	if os.Getenv("MONO_CHROME_NO_SANDBOX") == "1" {
		args = append(args, "--no-sandbox")
	}
	cmd := exec.Command(bin, append(args, "about:blank")...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var wsURL string
	for end := time.Now().Add(20 * time.Second); wsURL == "" && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		raw, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
		if lines := strings.Split(string(raw), "\n"); err == nil && len(lines) >= 2 {
			wsURL = "ws://127.0.0.1:" + strings.TrimSpace(lines[0]) + strings.TrimSpace(lines[1])
		}
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("no browser: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var mu sync.Mutex
	next := 0
	// One command at a time: events are skipped while its answer is read.
	send := func(method string, params map[string]interface{}, session string) (map[string]interface{}, error) {
		mu.Lock()
		defer mu.Unlock()
		next++
		msg := map[string]interface{}{"id": next, "method": method, "params": params}
		if session != "" {
			msg["sessionId"] = session
		}
		if err := conn.WriteJSON(msg); err != nil {
			return nil, err
		}
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		for {
			var got map[string]interface{}
			if err := conn.ReadJSON(&got); err != nil {
				return nil, err
			}
			if id, ok := got["id"].(float64); !ok || int(id) != next {
				continue
			}
			if e, ok := got["error"]; ok {
				return nil, fmt.Errorf("%s: %v", method, e)
			}
			r, _ := got["result"].(map[string]interface{})
			return r, nil
		}
	}
	target, err := send("Target.createTarget", map[string]interface{}{"url": "about:blank"}, "")
	if err != nil {
		t.Fatal(err)
	}
	att, err := send("Target.attachToTarget", map[string]interface{}{"targetId": target["targetId"], "flatten": true}, "")
	if err != nil {
		t.Fatal(err)
	}
	session, _ := att["sessionId"].(string)
	e := &e2eTab{t: t, origin: origin, posts: posts, fake: browserctltest.New()}
	e.cdp = func(method string, params map[string]interface{}) (map[string]interface{}, error) {
		return send(method, params, session)
	}
	if _, err := e.cdp("Page.navigate", map[string]interface{}{"url": origin + "/"}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); e.eval("document.readyState + location.href") != "complete"+origin+"/"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the page did not load")
		}
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "chrome-extension", "content.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keyboardPress", "keyNameToCode", "keyNameToKeyCode"} {
		i := strings.Index(string(src), "function "+name+"(")
		j := strings.Index(string(src)[i:], "\n}\n")
		e.contain += string(src)[i:i+j+3] + "\n"
	}
	e.id = e.fake.AddTab(origin+"/", "Coder · Agent", true)
	e.fake.On(extension.CmdCdp, func(c *extension.Command) (any, error) {
		method, _ := c.Params["method"].(string)
		params, _ := c.Params["params"].(map[string]interface{})
		res, err := e.cdp(method, params)
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": res}, nil
	})
	e.fake.On(extension.CmdFocus, func(c *extension.Command) (any, error) {
		sel, _ := json.Marshal(c.Params["selector"])
		e.eval(fmt.Sprintf("document.querySelector(%s).focus()", sel))
		return map[string]any{"focused": true}, nil
	})
	e.fake.On(extension.CmdKeyboardPress, func(c *extension.Command) (any, error) {
		p, _ := json.Marshal(c.Params)
		e.eval(fmt.Sprintf("(() => { const resolveElement = ({selector}) => document.querySelector(selector); %s; return keyboardPress(%s) })()", e.contain, p))
		return map[string]any{"pressed": true}, nil
	})
	return e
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
	press := func(sel, key string) {
		t.Helper()
		k, err := browserctl.ParseKey(key)
		if err != nil {
			return // refused: nothing is sent
		}
		before := e.eval("window.sends").(float64)
		real, err := e.session().Press(context.Background(), nil, sel, k)
		if err != nil {
			t.Fatalf("press %s on %s: %v", key, sel, err)
		}
		if after := e.eval("window.sends").(float64); after != before {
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
	if n := e.eval("window.trusted").(float64); n != 0 {
		t.Errorf("the page got %v trusted events or clicks from Enter, Space or a chord", n)
	}
	time.Sleep(300 * time.Millisecond)
	if n := e.posts.Load(); n != 0 {
		t.Errorf("the server got %d sends", n)
	}
	// The harness does see a send: a person's own real key.
	setEnv(t, false)
	k, _ := browserctl.ParseKey("Control+Enter")
	if _, err := e.session().Press(context.Background(), nil, "#chord", k); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); e.posts.Load() == 0; time.Sleep(50 * time.Millisecond) {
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
