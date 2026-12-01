package main

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
)

// observed is a page of one Send button and one field for the observe and
// resolve scripts; same is what the resolve script answers.
type observed struct{ same bool }

func newObserveTest(t *testing.T, url string) (*browserTest, *observed, *browserctltest.FormPage) {
	t.Helper()
	bt := newBrowserTest(t, true)
	bt.fake.AddTab(url, "Coder · Agent", true)
	ob := &observed{same: true}
	fp := &browserctltest.FormPage{Action: url + "post", Method: "post", Selector: "#f", Submit: true}
	gate := fp.Handler()
	bt.fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		expr, _ := c.Params["expression"].(string)
		switch {
		case strings.HasPrefix(expr, "/*mono:observe*/"):
			return map[string]any{"result": map[string]any{"url": url, "title": "T\u0007", "text": "Cart", "omitted": 0,
				"scroll": map[string]any{"y": 0, "height": 900}, "elements": []any{
					map[string]any{"kind": "click", "role": "button", "label": "Send", "selector": "#send", "sig": "a"},
					map[string]any{"kind": "fill", "role": "textbox", "label": "Name", "value": "Ann", "selector": "#name", "sig": "b",
						"href": "https://example.com/x?token=abc"},
				}}}, nil
		case strings.HasPrefix(expr, "/*mono:focus*/"):
			return map[string]any{"result": map[string]any{"kind": "field", "editable": true, "onTarget": true, "path": "#name"}}, nil
		case strings.HasPrefix(expr, "/*mono:resolve*/"):
			return map[string]any{"result": map[string]any{"found": ob.same, "same": ob.same}}, nil
		}
		return gate(c)
	})
	return bt, ob, fp
}

func refsOf(t *testing.T, res map[string]any) []string {
	t.Helper()
	var refs []string
	for _, e := range res["elements"].([]any) {
		refs = append(refs, e.(map[string]any)["ref"].(string))
	}
	return refs
}

func paramsOf(bt *browserTest, cmdType string) []map[string]any {
	var out []map[string]any
	for _, c := range bt.fake.Calls() {
		if c.Type == cmdType {
			out = append(out, c.Params)
		}
	}
	return out
}

func TestObserveNumbersElementsAndRefsActOnThem(t *testing.T) {
	bt, _, _ := newObserveTest(t, "http://localhost:3000/")
	res := bt.runJSON("observe")
	refs := refsOf(t, res)
	if len(refs) != 2 || !strings.HasSuffix(refs[0], "-1") || res["untrusted"] != true || res["title"] != "T" || res["text"] != "Cart" {
		t.Fatalf("observe = %v", res)
	}
	field := res["elements"].([]any)[1].(map[string]any)
	if field["value"] != "Ann" || field["href"] != "https://example.com/x?token=REDACTED" || field["selector"] != nil || field["sig"] != nil {
		t.Fatalf("element = %v", field)
	}
	if res := bt.runJSON("type", "--ref", refs[1], "Bo"); res["selector"] != "#name" {
		t.Fatalf("type --ref = %v", res)
	}
	if res := bt.runJSON("click", "--ref", refs[0]); res["clicked"] != "#send" {
		t.Fatalf("click --ref = %v", res)
	}
	bt.runJSON("press", "--ref", refs[1], "Tab")
	in, click := paramsOf(bt, extension.CmdInput), paramsOf(bt, extension.CmdClick)
	if len(in) != 1 || in[0]["selector"] != "#name" || in[0]["text"] != "Bo" || len(click) != 1 || click[0]["selector"] != "#send" {
		t.Fatalf("input %v click %v", in, click)
	}
	// A ref and a selector are not both taken.
	if _, err := bt.run("click", "#x", "--ref", refs[0]); err == nil {
		t.Fatal("click took a selector and a ref")
	}
}

func TestAStaleRefActsOnNothing(t *testing.T) {
	bt, ob, _ := newObserveTest(t, "http://localhost:3000/")
	if _, err := bt.run("click", "--ref", "r0000-1"); jsonCode(err) != "stale_ref" {
		t.Fatalf("with no observation: %v", err)
	}
	old := refsOf(t, bt.runJSON("observe"))
	refs := refsOf(t, bt.runJSON("observe"))
	for name, ref := range map[string]string{"an older observation": old[0], "no such element": strings.TrimSuffix(refs[0], "1") + "9", "not a ref": "send"} {
		if _, err := bt.run("click", "--ref", ref); exitCodeFor(err) != 3 || jsonCode(err) != "stale_ref" {
			t.Errorf("%s: %v", name, err)
		}
	}
	ob.same = false
	if _, err := bt.run("click", "--ref", refs[0]); jsonCode(err) != "stale_ref" {
		t.Fatalf("an element that changed: %v", err)
	}
	ob.same = true
	tab := bt.fake.Calls()[len(bt.fake.Calls())-1].TabID
	bt.fake.SetURL(tab, "http://localhost:3000/other")
	if _, err := bt.run("click", "--ref", refs[0]); jsonCode(err) != "stale_ref" {
		t.Fatalf("on another page: %v", err)
	}
	if n := len(paramsOf(bt, extension.CmdClick)); n != 0 {
		t.Fatalf("a stale ref clicked %d times", n)
	}
}

// A ref goes through the submit gate as its selector does.
func TestClickByRefIsHeldLikeASelector(t *testing.T) {
	bt, _, fp := newObserveTest(t, "https://example.com/")
	allowExample(t, bt)
	refs := refsOf(t, bt.runJSON("observe"))
	out, err := bt.run("click", "--ref", refs[0])
	if exitCodeFor(err) != 3 || !strings.Contains(out, "awaiting_approval") {
		t.Fatalf("click --ref on a submit: %v %s", err, out)
	}
	if len(paramsOf(bt, extension.CmdClick)) != 0 || fp.Triggered != 0 {
		t.Fatal("the held click went through")
	}
	id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
	it, err := browserctl.GetSubmitItem(t.Context(), bt.db().DB, "default", id)
	if err != nil || it.Form.Submitter != "#send" {
		t.Fatalf("item = %+v %v", it, err)
	}
}
