package main

import (
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

func TestBrowserSelectAndScroll(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	bt.fake.On("select_option", func(c *extension.Command) (any, error) { return map[string]any{"selected": []string{"Germany"}}, nil })
	if res := bt.runJSON("select", "#c", "de"); res["selector"] != "#c" || len(res["selected"].([]any)) != 1 {
		t.Fatalf("select = %v", res)
	}
	sent := paramsOf(bt, "select_option")[0]
	if sent["selector"] != "#c" || sent["values"].([]string)[0] != "de" || sent["append"] != false {
		t.Fatalf("select_option params = %v", sent)
	}
	if _, err := bt.run("select", "#c"); err == nil {
		t.Fatal("select with no option")
	}

	bt.fake.On(extension.CmdScroll, func(c *extension.Command) (any, error) {
		within, _ := c.Params["within"].(bool)
		return map[string]any{"scrolled": true, "within": within, "scrollY": 600, "height": 2000}, nil
	})
	if res := bt.runJSON("scroll"); res["scrollY"] != float64(600) || res["height"] != float64(2000) {
		t.Fatalf("scroll = %v", res)
	}
	bt.runJSON("scroll", "--by", "-200")
	bt.runJSON("scroll", "#list")
	bt.runJSON("scroll", "#list", "--to", "bottom")
	got := paramsOf(bt, extension.CmdScroll)
	if got[0]["y"] != 600 || got[1]["y"] != -200 || got[2]["selector"] != "#list" || got[2]["within"] != false ||
		got[3]["within"] != true || got[3]["y"].(int) < 100000 {
		t.Fatalf("scroll params = %v", got)
	}
	for _, bad := range [][]string{{"scroll", "--to", "middle"}, {"scroll", "--to", "top", "--by", "5"}} {
		if _, err := bt.run(bad...); exitCodeFor(err) != 3 {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

// waitLooks answers the wait script: not yet for the first looks, then yes.
func waitLooks(bt *browserTest, after int) *int {
	looks := new(int)
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		expr, _ := c.Params["expression"].(string)
		if !strings.HasPrefix(expr, "/*mono:wait*/") {
			return nil, nil
		}
		*looks++
		return map[string]any{"result": map[string]any{"ok": *looks > after, "which": "#done", "quiet": 800}}, nil
	})
	return looks
}

func TestBrowserWaitLooksUntilTheConditionHolds(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/start", "Coder · Agent", true)
	for _, args := range [][]string{
		{"wait", "--text", "Done"}, {"wait", "--gone", ".spinner"}, {"wait", "--any", "#a", "--any", "#done"}, {"wait", "--idle", "500ms"},
	} {
		looks := waitLooks(bt, 2)
		res := bt.runJSON(args...)
		if *looks != 3 || res["found"] == "" {
			t.Fatalf("%v: %d looks, %v", args, *looks, res)
		}
	}
	// The address, as a part and as a pattern.
	for _, url := range []string{"/start", "http://localhost:*/st*"} {
		if res := bt.runJSON("wait", "--url", url); res["found"] != "http://localhost:3000/start" {
			t.Fatalf("wait --url %s: %v", url, res)
		}
	}
	// A quiet time longer than the page has been quiet is not reached.
	waitLooks(bt, 0)
	start := time.Now()
	if _, err := bt.run("wait", "--idle", "2s", "--timeout", "600ms"); exitCodeFor(err) != 2 || time.Since(start) > 10*time.Second {
		t.Fatalf("wait --idle 2s: %v", err)
	}
	waitLooks(bt, 1000)
	if _, err := bt.run("wait", "--text", "never", "--timeout", "400ms"); exitCodeFor(err) != 2 || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("a timeout: %v", err)
	}
	// The plain form is the extension's own wait, as before.
	bt.runJSON("wait", "#x")
	if len(paramsOf(bt, extension.CmdWaitElement)) != 1 {
		t.Fatal("wait <selector> no longer uses wait_element")
	}
	for _, bad := range [][]string{{"wait"}, {"wait", "--text", "a", "--load"}, {"wait", "#x", "--load"}, {"wait", "--idle", "0s"}} {
		if _, err := bt.run(bad...); exitCodeFor(err) != 3 {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

// A tab that leaves the allowed pages while it is waited on ends the wait, and
// the new page is not looked at.
func TestBrowserWaitStopsWhenTheTabLeavesTheAllowedPages(t *testing.T) {
	bt := newBrowserTest(t, true)
	tab := bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	looks := 0
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		if expr, _ := c.Params["expression"].(string); strings.HasPrefix(expr, "/*mono:wait*/") {
			looks++
			bt.fake.SetURL(tab, "https://bank.example/")
		}
		return map[string]any{"result": map[string]any{"ok": false}}, nil
	})
	_, err := bt.run("wait", "--text", "balance", "--timeout", "5s")
	if jsonCode(err) != "origin_not_allowed" || looks != 1 {
		t.Fatalf("wait after leaving: %d looks, %v", looks, err)
	}
}
