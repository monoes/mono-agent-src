package browserctltest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/extension"
)

// GuardSubmits stands in the extension's submit guard: its page half
// (agent_submit_page.js, read from the extension) runs in the real page, its
// worker half (arm, allow_once, the records) here. The tab's address follows
// the page's from now on.
func (p *RealPage) GuardSubmits() {
	p.t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "chrome-extension", "agent_submit_page.js"))
	if err != nil {
		p.t.Fatal(err)
	}
	install := "(() => { if (!window.__standIn) { " + string(src) + "\n" +
		`const records = [];
		document.addEventListener("standin-report", (e) => records.push(JSON.parse(e.detail)));
		window.__standIn = { records }; }
		return MonoAgentSubmitPage.installGuard("standin-ctl", "standin-report"); })()`
	eval := func(js string) (interface{}, error) {
		res, err := p.cdp("Runtime.evaluate", map[string]interface{}{"expression": js, "returnByValue": true})
		if err != nil {
			return nil, err
		}
		if ex := res["exceptionDetails"]; ex != nil {
			return nil, fmt.Errorf("the guard stand-in: %v", ex)
		}
		v, _ := res["result"].(map[string]interface{})
		return v["value"], nil
	}
	var blocked []map[string]any
	armed := false
	p.Fake.On(extension.CmdPageInfo, func(c *extension.Command) (any, error) {
		url, err := eval("location.href")
		if err != nil {
			return nil, err
		}
		return map[string]any{"tabId": p.TabID, "url": url, "title": "page", "status": "complete"}, nil
	})
	// The code under test sends one command at a time: no lock.
	p.Fake.On(extension.CmdSubmitGuard, func(c *extension.Command) (any, error) {
		action, _ := c.Params["action"].(string)
		switch action {
		case "arm":
			if _, err := eval(install); err != nil {
				return nil, err
			}
			armed = true
		case "disarm", "allow_once":
			name, _ := json.Marshal(action)
			ok, err := eval(fmt.Sprintf(`(() => { const box = { action: %s, result: false };
				document.dispatchEvent(new CustomEvent("standin-ctl", { detail: box })); return box.result === true; })()`, name))
			if err != nil {
				return nil, err
			}
			if action == "allow_once" && ok != true {
				return nil, fmt.Errorf("submit_guard: no guard to let a submit through")
			}
			armed = armed && action != "disarm"
		}
		got, err := eval("window.__standIn ? window.__standIn.records.splice(0) : []")
		if err != nil {
			return nil, err
		}
		list, _ := got.([]interface{})
		for _, r := range list {
			rec, _ := r.(map[string]interface{})
			blocked = append(blocked, map[string]any{"seq": len(blocked) + 1, "ts": 1, "url": rec["url"], "form": rec["form"], "frameId": 0})
		}
		return map[string]any{"armed": armed, "origin": p.Origin, "blocked": append([]map[string]any{}, blocked...)}, nil
	})
}
