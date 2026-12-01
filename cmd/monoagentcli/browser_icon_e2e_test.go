package main

// A control that says send only in an attribute (an icon button) is a send
// control. Opt-in, in a real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
)

const iconPage = `<!doctype html><meta charset="utf-8">
<style>.icon { display: inline-block; width: 16px; height: 16px; background: #333 }</style>
<button id="titled" type="button" title="Send" onclick="send()"><svg width="16" height="16"><path d="M0 0L16 8L0 16z"/></svg></button>
<div id="wrapped" title="Send" onclick="send()"><span id="inner" class="icon"></span></div>
<div id="clickdiv" title="Publish now" onclick="send()" class="icon"></div>
<a id="imaged" href="#x" onclick="send()"><img alt="Send" width="16" height="16"></a>
<button id="titledimg" type="button" onclick="send()"><img title="Send message" class="icon"></button>
<button id="drawn" type="button" onclick="send()"><svg width="16" height="16"><title>Send</title><rect width="16" height="16"/></svg></button>
<button id="both" type="button" aria-label="Paper plane" title="Send" onclick="send()"><span class="icon"></span></button>
<span id="named">Post reply</span><button id="by" type="button" aria-labelledby="named" onclick="send()"><span class="icon"></span></button>
<button id="plain" type="button" title="Show details"><span class="icon"></span></button>
<script>const send = () => fetch("/send", { method: "POST", body: "x", keepalive: true });</script>`

func TestE2EAnIconSendControlWaitsForApproval(t *testing.T) {
	bt := newBrowserTest(t, true)
	page := browserctltest.NewRealPage(t, iconPage)
	page.GuardSubmits()
	old := browserBridge
	browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
	t.Cleanup(func() { browserBridge = old })
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"titled", "wrapped", "inner", "clickdiv", "imaged", "titledimg", "drawn", "both", "by"} {
		t.Run(id, func(t *testing.T) { held(t, bt, page, "click", "#"+id) })
	}
	if out, err := bt.run("click", "#plain", "--tab", itoa(page.TabID)); err != nil {
		t.Errorf("an ordinary icon button: %v %s", err, out)
	}
}
