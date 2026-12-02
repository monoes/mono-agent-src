package main

// What an agent's `crawl <url>` carries of a real page's secrets. Opt-in, in a
// real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
)

const secretPage = `<!doctype html><meta charset="utf-8"><title>Billing 4242 4242 4242 4242</title>
<meta name="csrf-token" content="META-TOKEN">
<h1 id="head">Account settings</h1><p class="plan">Your card 4111 1111 1111 1111 pays the yearly plan.</p>
<div contenteditable="true" aria-label="API key">sk-live-EDITOR</div>
<form action="/send?session=SESSION-IN-URL" method="post" data-state="DATA-STATE">
<input type="password" value="PW-VALUE"><input type="hidden" name="csrf" value="HIDDEN-VALUE">
<input name="api_token" value="FIELD-TOKEN"><input name="card" value="5555 5555 5555 4444"><input name="city" value="Zurich">
<textarea name="secret_note">TEXTAREA-SECRET</textarea><button>Save</button></form>
<a href="/reset?token=HREF-TOKEN">Reset</a><p style="display:none">HIDDEN-TEXT</p><!-- COMMENT-SECRET -->
<script>window.key = "SCRIPT-SECRET";</script>`

func TestE2EAnAgentsCrawlMasksSecretsAsItsReadsDo(t *testing.T) {
	bt := newBrowserTest(t, true)
	page := browserctltest.NewRealPage(t, secretPage)
	old := browserBridge
	browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
	t.Cleanup(func() { browserBridge = old })
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
		t.Fatal(err)
	}
	// content.js's eval, as the extension answers it.
	page.Fake.On("eval_cdp", func(c *extension.Command) (any, error) {
		expr, _ := c.Params["expression"].(string)
		return map[string]any{"result": page.Eval(expr)}, nil
	})
	html, err := renderHTML(bt.cfg)(t.Context(), page.Origin+"/", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"4242 4242", "4111 1111", "META-TOKEN", "sk-live-EDITOR", "SESSION-IN-URL",
		"DATA-STATE", "PW-VALUE", "HIDDEN-VALUE", "FIELD-TOKEN", "5555 5555", "TEXTAREA-SECRET", "HREF-TOKEN", "HIDDEN-TEXT",
		"COMMENT-SECRET", "SCRIPT-SECRET"} {
		if strings.Contains(html, secret) {
			t.Errorf("the agent's crawl carries %q", secret)
		}
	}
	for _, kept := range []string{"<title>Billing", `id="head"`, "Account settings", `class="plan"`, `value="Zurich"`, `name="api_token"`, "<form", "Reset"} {
		if !strings.Contains(html, kept) {
			t.Errorf("the page's structure lost %q:\n%s", kept, html)
		}
	}
}
