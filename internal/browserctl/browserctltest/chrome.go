package browserctltest

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/monoes/mono-agent/internal/extension"
)

// RealPage is one page of a private headless browser behind a Fake: the Go
// side's own commands and page scripts run in a real Chrome, with content.js's
// functions standing in for the content script. The page is served as
// http://shop.example.com (a site that is not local) and counts the POSTs to
// /send. It is opt-in: without MONOAGENT_E2E_BROWSER (a Chromium binary) the
// test is skipped. The browser has its own profile and debug port and never
// touches the extension bridge.
type RealPage struct {
	Fake   *Fake
	Origin string
	TabID  int

	t     testing.TB
	cdp   func(method string, params map[string]interface{}) (map[string]interface{}, error)
	posts atomic.Int32
}

// Sends is how many times the page's server was asked to send.
func (p *RealPage) Sends() int { return int(p.posts.Load()) }

// Eval runs js in the page and returns its value.
func (p *RealPage) Eval(js string) interface{} {
	p.t.Helper()
	res, err := p.cdp("Runtime.evaluate", map[string]interface{}{"expression": js, "returnByValue": true, "awaitPromise": true})
	if err != nil || res["exceptionDetails"] != nil {
		p.t.Fatalf("evaluate %.120s: %v %v", js, err, res["exceptionDetails"])
	}
	v, _ := res["result"].(map[string]interface{})
	return v["value"]
}

// extensionFile is the path of one of the extension's sources, from any
// package's tests.
func extensionFile(name string) string {
	_, here, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(here), "..", "..", "..", "chrome-extension", name)
}

// contentFunctions is the source of content.js's functions the page stands in
// with, read from the extension.
func contentFunctions(t testing.TB) string {
	src, err := os.ReadFile(extensionFile("content.js"))
	if err != nil {
		t.Fatal(err)
	}
	out := "const MAX_LISTED_LABEL = 60;\n"
	for _, head := range []string{"function keyboardPress(", "function keyNameToCode(", "function keyNameToKeyCode(",
		"async function inputElement(", "function selectOptions(", "function sleep("} {
		i := strings.Index(string(src), "\n"+head)
		if i < 0 {
			t.Fatalf("content.js has no %s", head)
		}
		j := strings.Index(string(src)[i+1:], "\n}\n")
		out += string(src)[i+1:i+1+j+3] + "\n"
	}
	return out
}

// NewRealPage opens html in a private browser.
func NewRealPage(t testing.TB, html string) *RealPage {
	t.Helper()
	bin := os.Getenv("MONOAGENT_E2E_BROWSER")
	if bin == "" {
		t.Skip("set MONOAGENT_E2E_BROWSER to run against a real browser")
	}
	p := &RealPage{t: t, Fake: New()}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/send" {
			p.posts.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	t.Cleanup(site.Close)
	_, port, _ := net.SplitHostPort(site.Listener.Addr().String())
	p.Origin = "http://shop.example.com:" + port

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
	p.cdp = func(method string, params map[string]interface{}) (map[string]interface{}, error) {
		return send(method, params, session)
	}
	if _, err := p.cdp("Page.navigate", map[string]interface{}{"url": p.Origin + "/"}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); p.Eval("document.readyState + location.href") != "complete"+p.Origin+"/"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the page did not load")
		}
	}
	p.TabID = p.Fake.AddTab(p.Origin+"/", "Coder · Agent", true)
	p.standIn(contentFunctions(t))
	return p
}

// standIn answers the bridge commands from the real page.
func (p *RealPage) standIn(content string) {
	p.Fake.On(extension.CmdCdp, func(c *extension.Command) (any, error) {
		method, _ := c.Params["method"].(string)
		params, _ := c.Params["params"].(map[string]interface{})
		res, err := p.cdp(method, params)
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": res}, nil
	})
	p.Fake.On(extension.CmdFocus, func(c *extension.Command) (any, error) {
		sel, _ := json.Marshal(c.Params["selector"])
		p.Eval(fmt.Sprintf("document.querySelector(%s).focus()", sel))
		return map[string]any{"focused": true}, nil
	})
	// The content script's own functions, called as its router calls them.
	for cmdType, fn := range map[string]string{extension.CmdKeyboardPress: "keyboardPress", extension.CmdInput: "inputElement",
		"select_option": "selectOptions"} {
		fn := fn
		p.Fake.On(cmdType, func(c *extension.Command) (any, error) {
			params, err := json.Marshal(c.Params)
			if err != nil {
				return nil, err
			}
			res, err := p.cdp("Runtime.evaluate", map[string]interface{}{"returnByValue": true, "awaitPromise": true,
				"expression": fmt.Sprintf("(async () => { const resolveElement = ({selector}) => { const e = document.querySelector(selector); "+
					"if (!e) throw new Error('Element not found for selector: ' + selector); return e; };\n%s\nreturn await %s(%s); })()", content, fn, params)})
			if err != nil {
				return nil, err
			}
			if ex, ok := res["exceptionDetails"].(map[string]interface{}); ok {
				e, _ := ex["exception"].(map[string]interface{})
				return nil, fmt.Errorf("%v", e["description"])
			}
			v, _ := res["result"].(map[string]interface{})
			return v["value"], nil
		})
	}
}
