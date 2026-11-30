package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

func TestBrowserSelectAndScroll(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	bt.fake.On("select_option", func(c *extension.Command) (any, error) { return map[string]any{"selected": []string{"Germany"}}, nil })
	selector := map[string]any{"found": true}
	bt.fake.On("eval_cdp", func(*extension.Command) (any, error) { return map[string]any{"result": selector}, nil })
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
	for _, refused := range []map[string]any{{"badSelector": "a [value] one"}, {"found": false}} {
		selector = refused
		if _, err := bt.run("select", "#c", "de"); err == nil || len(paramsOf(bt, "select_option")) != 1 {
			t.Fatalf("select with a refused selector: %v", err)
		}
		if _, err := bt.run("scroll", "#c"); err == nil || len(paramsOf(bt, extension.CmdScroll)) != 0 {
			t.Fatalf("scroll with a refused selector: %v", err)
		}
	}
	selector = map[string]any{"found": true}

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

func TestBrowserHoverMovesTheRealPointer(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	at := map[string]any{"found": true, "x": 40, "y": 50}
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) { return map[string]any{"result": at}, nil })
	moves := func() (n int) {
		for _, c := range bt.fake.Calls() {
			if c.Params["method"] == "Input.dispatchMouseEvent" {
				if ev := c.Params["params"].(map[string]any); ev["type"] != "mouseMoved" || ev["x"] != 40 || ev["button"] != "none" {
					t.Fatalf("mouse event = %v", ev)
				}
				n++
			}
		}
		return
	}
	if res := bt.runJSON("hover", "#menu"); res["hovered"] != "#menu" || moves() != 1 {
		t.Fatalf("hover = %v, %d moves", res, moves())
	}
	for _, refused := range []map[string]any{{"found": false}, {"found": true, "covered": true}} {
		at = refused
		if _, err := bt.run("hover", "#menu"); err == nil || moves() != 1 {
			t.Fatalf("hover on %v: %v", refused, err)
		}
	}
}

// Back and forward check the page they would go to before going there.
func TestBrowserBackAndForward(t *testing.T) {
	bt := newBrowserTest(t, true)
	tab := bt.fake.AddTab("http://localhost:3000/two", "Coder · Agent", true)
	entries := []any{
		map[string]any{"id": 1.0, "url": "https://bank.example/"},
		map[string]any{"id": 2.0, "url": "http://localhost:3000/one"},
		map[string]any{"id": 3.0, "url": "http://localhost:3000/two"},
	}
	index, went := 2, []int{}
	bt.fake.On(extension.CmdCdp, func(c *extension.Command) (any, error) {
		switch c.Params["method"] {
		case "Page.getNavigationHistory":
			return map[string]any{"result": map[string]any{"currentIndex": float64(index), "entries": entries}}, nil
		case "Page.navigateToHistoryEntry":
			id := c.Params["params"].(map[string]any)["entryId"].(int)
			went = append(went, id)
			index = id - 1
			bt.fake.SetURL(tab, entries[index].(map[string]any)["url"].(string))
		}
		return map[string]any{"result": map[string]any{}}, nil
	})
	if res := bt.runJSON("back"); res["url"] != "http://localhost:3000/one" || len(went) != 1 || went[0] != 2 {
		t.Fatalf("back = %v, went %v", res, went)
	}
	if _, err := bt.run("back"); jsonCode(err) != "origin_not_allowed" || len(went) != 1 {
		t.Fatalf("back to a site that is not allowed: %v, went %v", err, went)
	}
	if res := bt.runJSON("forward"); res["url"] != "http://localhost:3000/two" {
		t.Fatalf("forward = %v", res)
	}
	if _, err := bt.run("forward"); exitCodeFor(err) != 2 {
		t.Fatalf("forward at the end: %v", err)
	}
}

func TestBrowserOpenInTheBackground(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.runJSON("open", "http://localhost:3000/")
	bt.runJSON("open", "http://localhost:3000/", "--background")
	got := paramsOf(bt, extension.CmdCreateTab)
	if _, set := got[0]["active"]; set || got[1]["active"] != false {
		t.Fatalf("create_tab params = %v", got)
	}
}

func TestBrowserWaitEndsAtOnceOnADialog(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	bt.fake.On("eval_cdp", func(*extension.Command) (any, error) {
		return nil, errors.New("dialog_open: a confirm dialog is open on tab 101")
	})
	start := time.Now()
	if _, err := bt.run("wait", "--text", "Done", "--timeout", "30s"); jsonCode(err) != "dialog_open" || time.Since(start) > 10*time.Second {
		t.Fatalf("wait on a stopped page: %v after %s", err, time.Since(start))
	}
}
