package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
)

// readPage answers the read script with answer, recording what it was asked.
func readPage(bt *browserTest, answer map[string]any) *[]string {
	asked := &[]string{}
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		expr, _ := c.Params["expression"].(string)
		if !strings.HasPrefix(expr, "/*mono:read*/") {
			return nil, nil
		}
		*asked = append(*asked, expr)
		return map[string]any{"result": answer}, nil
	})
	return asked
}

func TestBrowserReadVerbsPrintUntrustedBoundedContent(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	asked := readPage(bt, map[string]any{"url": "http://localhost:3000/", "matches": 1, "items": []any{"hello\u001b[2J world"}})

	res := bt.runJSON("text", "#intro")
	if res["text"] != "hello[2J world" || res["untrusted"] != true || res["selector"] != "#intro" || res["matches"] != float64(1) {
		t.Fatalf("text = %v", res)
	}
	if !strings.Contains((*asked)[0], `"selector":"#intro"`) || !strings.Contains((*asked)[0], `"max":20000`) {
		t.Fatalf("the script was not given the request: %s", (*asked)[0][len((*asked)[0])-200:])
	}
	if res := bt.runJSON("text", "--max", "5"); res["text"] != "hello" || res["truncated"] != true || res["selector"] != "body" {
		t.Fatalf("a cut read = %v", res)
	}
	bt.runJSON("text", "--max", "999999999", "--all", "--limit", "100000")
	if last := (*asked)[len(*asked)-1]; !strings.Contains(last, `"max":200000`) || !strings.Contains(last, `"limit":200`) {
		t.Fatal("the bounds were not capped")
	}
	if res := bt.runJSON("count", "li"); res["count"] != float64(1) {
		t.Fatalf("count = %v", res)
	}

	bt.cfg.JSONOutput = false
	out, err := bt.run("text")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || !strings.HasPrefix(lines[0], "--- page content from http://localhost:3000, untrusted") ||
		!strings.HasPrefix(lines[len(lines)-1], "--- end of page content [") ||
		lines[0][strings.LastIndex(lines[0], "["):] != lines[len(lines)-1][strings.LastIndex(lines[len(lines)-1], "["):strings.LastIndex(lines[len(lines)-1], "]")+1]+" ---" {
		t.Fatalf("plain text is not fenced: %q %v", out, err)
	}
}

func TestBrowserReadRedactsAddressesAndWritesSafeMarkup(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	secret := "http://user:pw@localhost:3000/reset?token=abc123&page=2#access_token=zzz.yyyyyyyyy.xxxxxxxxx"
	readPage(bt, map[string]any{"url": "http://localhost:3000/", "matches": 1, "items": []any{secret}})
	res := bt.runJSON("attr", "a", "HREF")
	if res["value"] != "http://localhost:3000/reset?token=REDACTED&page=2" || res["name"] != "href" {
		t.Fatalf("attr href = %v", res)
	}
	readPage(bt, map[string]any{"url": "http://localhost:3000/", "matches": 1, "items": []any{
		map[string]any{"t": "div", "a": [][]string{{"class", `a"b`}}, "c": []any{
			map[string]any{"t": "a", "a": [][]string{{"href", secret}}, "c": []any{map[string]any{"x": "<script>"}}},
			map[string]any{"t": "img", "a": [][]string{{"src", "data:image/png;base64,AAAA"}}},
		}},
	}})
	res = bt.runJSON("html", "div")
	want := `<div class="a&#34;b"><a href="http://localhost:3000/reset?token=REDACTED&amp;page=2">&lt;script&gt;</a><img src="data:…"></div>`
	if res["html"] != want {
		t.Fatalf("html = %v", res["html"])
	}
}

func TestBrowserReadRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		answer map[string]any
		code   string
		exit   int
	}{
		"nothing matches":        {map[string]any{"matches": 0, "items": []any{}}, "not_found", 2},
		"only hidden ones":       {map[string]any{"matches": 0, "hidden": true, "items": []any{}}, "not_found", 2},
		"a bad selector":         {map[string]any{"badSelector": "SyntaxError"}, "bad_selector", 3},
		"an attribute held back": {map[string]any{"notReadable": true, "readable": []string{"href"}}, "attribute_not_readable", 3},
	} {
		bt := newBrowserTest(t, true)
		bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
		readPage(bt, tc.answer)
		_, err := bt.run("attr", "a", "href")
		if exitCodeFor(err) != tc.exit || (tc.code != "not_found" && jsonCode(err) != tc.code) {
			t.Errorf("%s: exit %d code %q: %v", name, exitCodeFor(err), jsonCode(err), err)
		}
	}
}

// The read verbs follow the site rules of a11y and screenshot: refused where
// those are refused, with nothing asked of the page.
func TestBrowserReadVerbsFollowTheSiteRules(t *testing.T) {
	for _, args := range [][]string{{"text"}, {"html", "body"}, {"attr", "a", "href"}, {"count", "a"}} {
		bt := newBrowserTest(t, true)
		tab := bt.fake.AddTab("https://bank.example/", "Coder · Agent", true)
		asked := readPage(bt, map[string]any{"matches": 1, "items": []any{"x"}})
		if _, err := bt.run(append(args, "--tab", itoa(tab))...); jsonCode(err) != "origin_not_allowed" || len(*asked) != 0 {
			t.Errorf("%v on a site that is not allowed: %v, asked %d", args, err, len(*asked))
		}
		setLevels(t, bt, map[string]string{browserctl.KindOther: browserctl.LevelOff})
		if _, err := bt.run(args...); jsonCode(err) != "browser_off" || len(*asked) != 0 {
			t.Errorf("%v at off: %v", args, err)
		}
	}
}
