package browserjev

// A control that says send, outside any form, clicked by a run an AI started,
// against a real page. Opt-in, in a real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./internal/nodes/browserjev/

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/jev"
	"github.com/monoes/mono-agent/internal/jev/jevtest"
	"github.com/monoes/mono-agent/internal/jevpick"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

const sendClickPage = `<!doctype html><meta charset="utf-8"><title>Chat</title>
<button id="more" type="button">Show details</button>
<div><textarea aria-label="Message">hi team</textarea>
<button id="send" type="button">Send</button></div>
<style>__HOVER__</style>
<p id="state">draft</p>
<script>
document.getElementById("more").addEventListener("click", () => { document.getElementById("state").textContent = "details shown"; });
document.getElementById("send").addEventListener("click", () => {
  fetch("/send", { method: "POST", body: "x", keepalive: true });
  document.getElementById("state").textContent = "message delivered";
});
</script>`

// clickThrough answers like a Jev told to show the details, then send.
func clickThrough(t *testing.T) {
	t.Helper()
	jevtest.NewServer(t, func(req jev.Request) map[string]string {
		var state struct {
			Page     struct{ Text string }
			Elements []element
		}
		raw, _ := json.Marshal(req.State)
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Error(err)
		}
		want := "Send"
		switch {
		case strings.Contains(state.Page.Text, "delivered"):
			return map[string]string{"operation": "DONE"}
		case strings.Contains(state.Page.Text, "draft"):
			want = "Show details"
		}
		for _, e := range state.Elements {
			if strings.HasPrefix(e.Label, want) {
				return map[string]string{"operation": "CLICK", "click_target": e.Index}
			}
		}
		return map[string]string{"operation": "BLOCKED"}
	})
}

// sendRun runs the goal on page in ctx.
func sendRun(t *testing.T, ctx context.Context, page *browserctltest.RealPage, timeout float64) map[string]interface{} {
	t.Helper()
	n := &Node{writer: zurich, open: func(context.Context, string) (driver, func(), error) {
		s, err := browserctl.Open(browserctl.Options{Profile: "p1", Sender: page.Fake, Tab: page.TabID, Allowlist: []string{page.Origin}})
		if err != nil {
			return nil, nil, err
		}
		p := s.Page()
		return extDriver{jevpick.NewBrowser(p), p}, func() {}, nil
	}}
	out, err := n.Execute(ctx, workflow.NodeInput{}, map[string]interface{}{"url": page.Origin + "/", "goal": "Send the message", "api_key": "k", "timeout": timeout})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	return out[0].Items[0].JSON
}

func newSendClick(t *testing.T) (context.Context, *browserctltest.RealPage) {
	t.Helper()
	return newStyledSendClick(t, "", "")
}

// newStyledSendClick is the page with css, and hidden added inside the button.
func newStyledSendClick(t *testing.T, css, hidden string) (context.Context, *browserctltest.RealPage) {
	t.Helper()
	html := strings.Replace(sendClickPage, "__HOVER__", css, 1)
	page := browserctltest.NewRealPage(t, strings.Replace(html, ">Send</button>", ">Send"+hidden+"</button>", 1))
	page.GuardSubmits()
	clickThrough(t)
	old := guardSettle
	guardSettle = 300 * time.Millisecond
	t.Cleanup(func() { guardSettle = old })
	return permissionsDB(t, browserctl.KindOther, browserctl.LevelDev, page.Origin+"=allow"), page
}

func TestE2EAnAIRunsSendClickWaitsForApproval(t *testing.T) {
	ctx, page := newSendClick(t)
	t.Setenv("CLAUDECODE", "1")
	res := sendRun(t, ctx, page, 8)
	if page.Sends() != 0 || res["status"] != "awaiting_approval" || res["hil_id"] == "" || res["tab_id"] == nil {
		t.Fatalf("sends %d: %v %v", page.Sends(), res["status"], res["reason"])
	}
	if got := page.Eval(`document.getElementById("state").textContent`); got != "details shown" {
		t.Errorf("the other button was not clicked freely: %v", got)
	}
}

func TestE2EAnApprovedSendClickHappensOnce(t *testing.T) {
	for name, style := range map[string]struct{ css, hidden string }{
		"plain":          {},
		"a hover hint":   {`.hint { display: none } #send:hover .hint { display: inline }`, `<span class="hint"> now</span>`},
		"hover capitals": {`#send:hover { text-transform: uppercase }`, ""},
		"a hover arrow":  {`.arrow { display: none } #send:hover .arrow, #send:active .arrow { display: inline }`, `<span class="arrow"> &rarr;</span>`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, page := newStyledSendClick(t, style.css, style.hidden)
			approvedSendHappensOnce(t, ctx, page)
		})
	}
}

func approvedSendHappensOnce(t *testing.T, ctx context.Context, page *browserctltest.RealPage) {
	t.Helper()
	t.Setenv("CLAUDECODE", "1")
	db := vault.DBFromContext(ctx)
	approved := make(chan string, 1)
	go func() {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			var id string
			if db.QueryRow(`SELECT id FROM hil_pending WHERE status = 'pending' AND profile_id = 'p1'`).Scan(&id) == nil {
				if page.Sends() != 0 {
					return
				}
				if _, err := browserctl.DecideSubmitItem(context.Background(), db, "p1", id, true); err == nil {
					approved <- id
				}
				return
			}
		}
	}()
	res := sendRun(t, ctx, page, 25)
	var id string
	select {
	case id = <-approved:
	default:
		t.Fatalf("nothing waited for approval (sends %d): %v %v", page.Sends(), res["status"], res["reason"])
	}
	time.Sleep(300 * time.Millisecond)
	it, err := browserctl.GetSubmitItem(context.Background(), db, "p1", id)
	if err != nil || it.Status != "consumed" || page.Sends() != 1 || res["status"] != "done" {
		t.Fatalf("sends %d, approval %s: %v %v %v", page.Sends(), it.Status, res["status"], res["reason"], err)
	}
}

// An icon button named only by its title is a send control too.
func TestE2EAnAIRunsTitledIconSendWaitsForApproval(t *testing.T) {
	ctx, page := newSendClick(t)
	t.Setenv("CLAUDECODE", "1")
	page.Eval(`const b = document.getElementById("send"); b.title = "Send";
		b.innerHTML = '<svg width="16" height="16"><path d="M0 0L16 8L0 16z"/></svg>'`)
	res := sendRun(t, ctx, page, 8)
	if page.Sends() != 0 || res["status"] != "awaiting_approval" {
		t.Fatalf("sends %d: %v %v", page.Sends(), res["status"], res["reason"])
	}
}

// The person's own run clicks as before.
func TestE2EAUsersSendClickIsNotHeld(t *testing.T) {
	ctx, page := newSendClick(t)
	res := sendRun(t, ctx, page, 20)
	time.Sleep(300 * time.Millisecond)
	if page.Sends() != 1 || res["status"] != "done" {
		t.Fatalf("sends %d: %v %v", page.Sends(), res["status"], res["reason"])
	}
}
