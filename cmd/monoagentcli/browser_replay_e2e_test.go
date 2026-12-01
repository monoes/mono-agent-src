package main

// What a held form submit does once approved, against a real page with the
// extension's real page guard in it. Opt-in, in a real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
)

const replayPage = `<!doctype html><meta charset="utf-8"><input id="other">
<form id="empty" method="post" action="/send"><input name="q" required><button id="emptybtn">Send</button></form>
<form id="prevent" method="post" action="/send"><input name="q" value="1"></form>
<form id="again" method="post" action="/send"><input name="q" value="1"><button id="againbtn">Send</button></form>
<form id="inline" method="post" action="/send" onsubmit="this.submit(); return false"><input name="q" value="1"></form>
<form id="blank" method="post" action="/send" target="_blank"><input name="q" value="1"></form>
<form id="auto" method="post" action="/send"><input name="q" id="autoq"></form>
<form id="second" method="post" action="/send"><input name="b" value="2"></form>
<script>
const el = (id) => document.getElementById(id);
el("prevent").addEventListener("submit", (e) => e.preventDefault());
el("again").addEventListener("submit", (e) => { e.preventDefault(); el("again").submit(); });
for (const t of ["input", "change"]) el("autoq").addEventListener(t, () => el("auto").submit());
</script>`

type replayTest struct {
	*browserTest
	page *browserctltest.RealPage
}

// newReplayTest opens replayPage with its submit guard armed.
func newReplayTest(t *testing.T) replayTest {
	t.Helper()
	bt := newBrowserTest(t, true)
	page := browserctltest.NewRealPage(t, replayPage)
	page.GuardSubmits()
	old := browserBridge
	browserBridge = func() (browserctl.Sender, error) { return page.Fake, nil }
	t.Cleanup(func() { browserBridge = old })
	if err := browserctl.SaveAllowlist(bt.db().DB, []string{page.Origin}); err != nil {
		t.Fatal(err)
	}
	rt := replayTest{bt, page}
	if out, err := rt.type_("armed"); err != nil {
		t.Fatalf("arming: %v %s", err, out)
	}
	return rt
}

// type_ is an ordinary command, which reports what the guard blocked before it.
func (rt replayTest) type_(text string) (string, error) {
	return rt.run("type", "#other", text, "--tab", itoa(rt.page.TabID))
}

// blocked is the approvals the next command reports, after the page's script.
func (rt replayTest) blocked(script string) []string {
	rt.t.Helper()
	rt.page.Eval(script)
	time.Sleep(100 * time.Millisecond)
	out, err := rt.type_("x")
	return rt.awaiting(out, err)
}

// awaiting reads the ids of an awaiting_approval answer.
func (rt replayTest) awaiting(out string, err error) []string {
	rt.t.Helper()
	var a struct {
		Status string   `json:"status"`
		ID     string   `json:"hil_id"`
		IDs    []string `json:"hil_ids"`
	}
	_ = json.Unmarshal([]byte(out), &a)
	if exitCodeFor(err) != 3 || a.Status != "awaiting_approval" || a.ID == "" || rt.page.Sends() != 0 {
		rt.t.Fatalf("no approval asked for: %v %s (sends %d)", err, out, rt.page.Sends())
	}
	if len(a.IDs) == 0 {
		return []string{a.ID}
	}
	return a.IDs
}

func (rt replayTest) status(id string) string {
	rt.t.Helper()
	it, err := browserctl.GetSubmitItem(rt.t.Context(), rt.db().DB, "default", id)
	if err != nil {
		rt.t.Fatal(err)
	}
	return it.Status
}

func (rt replayTest) submit(id string) (string, error) { return rt.run("submit", "--hil", id) }

// sentOnce: the approved submit reaches the server, once, and uses the approval.
func (rt replayTest) sentOnce(id string) {
	rt.t.Helper()
	approve(rt.t, rt.browserTest, id)
	out, err := rt.submit(id)
	if err != nil || !sent(rt.page, 0) {
		rt.t.Fatalf("the approved submit was not sent: %v %s", err, out)
	}
	time.Sleep(300 * time.Millisecond)
	if n := rt.page.Sends(); n != 1 || rt.status(id) != "consumed" {
		rt.t.Errorf("sends %d, approval %s: %s", n, rt.status(id), out)
	}
}

// A form the page sent with form.submit() is sent the same way: no
// validation, none of its submit handlers.
func TestE2EAnApprovedScriptSubmitIsSentAsThePageSentIt(t *testing.T) {
	for _, form := range []string{"empty", "prevent", "again", "inline", "blank"} {
		t.Run(form, func(t *testing.T) {
			rt := newReplayTest(t)
			ids := rt.blocked(`document.getElementById("` + form + `").submit()`)
			rt.sentOnce(ids[0])
		})
	}
}

// A replay that the page's handler stops to submit again sends nothing: the
// approval is kept and the new attempt waits for its own.
func TestE2EAReplayTheHandlerSubmitsAgainIsNotReportedSent(t *testing.T) {
	for name, ask := range map[string]func(replayTest) []string{
		"requestSubmit": func(rt replayTest) []string { return rt.blocked(`document.getElementById("again").requestSubmit()`) },
		"inline":        func(rt replayTest) []string { return rt.blocked(`document.getElementById("inline").requestSubmit()`) },
		"click": func(rt replayTest) []string {
			out, err := rt.run("click", "#againbtn", "--tab", itoa(rt.page.TabID))
			return rt.awaiting(out, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt := newReplayTest(t)
			first := ask(rt)[0]
			approve(t, rt.browserTest, first)
			out, err := rt.submit(first)
			next := rt.awaiting(out, err)[0]
			if next == first || rt.status(first) != "approved" || rt.status(next) != "pending" {
				t.Fatalf("approval %s is %s, the new one %s: %s", first, rt.status(first), next, out)
			}
			rt.sentOnce(next)
		})
	}
}

// A submit the browser would not make keeps its approval; one the page's
// handler only cancels is not reported as sent.
func TestE2EAReplayThatSendsNothingIsNotASuccess(t *testing.T) {
	t.Run("an empty required field", func(t *testing.T) {
		rt := newReplayTest(t)
		out, err := rt.run("click", "#emptybtn", "--tab", itoa(rt.page.TabID))
		id := rt.awaiting(out, err)[0]
		approve(t, rt.browserTest, id)
		out, err = rt.submit(id)
		if err == nil || rt.page.Sends() != 0 || rt.status(id) != "approved" {
			t.Errorf("%v %s (sends %d, approval %s)", err, out, rt.page.Sends(), rt.status(id))
		}
	})
	t.Run("a handler that cancels", func(t *testing.T) {
		rt := newReplayTest(t)
		id := rt.blocked(`document.getElementById("prevent").requestSubmit()`)[0]
		approve(t, rt.browserTest, id)
		out, err := rt.submit(id)
		var res struct{ Status string }
		_ = json.Unmarshal([]byte(out), &res)
		if res.Status == "submitted" || rt.page.Sends() != 0 {
			t.Errorf("reported %q, sends %d: %v %s", res.Status, rt.page.Sends(), err, out)
		}
	})
}

// A page that tries the same submit twice (input, then change) asks once; every
// different submit held is reported.
func TestE2ETheSameHeldSubmitAsksOnce(t *testing.T) {
	pending := func(rt replayTest) (n int) {
		if err := rt.db().DB.QueryRow(`SELECT count(*) FROM hil_pending WHERE status = 'pending'`).Scan(&n); err != nil {
			rt.t.Fatal(err)
		}
		return n
	}
	t.Run("input and change", func(t *testing.T) {
		rt := newReplayTest(t)
		out, err := rt.run("type", "#autoq", "hello", "--tab", itoa(rt.page.TabID))
		ids := rt.awaiting(out, err)
		if len(ids) != 1 || pending(rt) != 1 {
			t.Fatalf("ids %v, %d pending: %s", ids, pending(rt), out)
		}
		again := rt.blocked(`document.getElementById("auto").submit()`)
		if len(again) != 1 || again[0] != ids[0] || pending(rt) != 1 {
			t.Fatalf("the same submit later: %v, was %v, %d pending", again, ids, pending(rt))
		}
		rt.sentOnce(ids[0])
	})
	t.Run("different forms", func(t *testing.T) {
		rt := newReplayTest(t)
		ids := rt.blocked(`document.getElementById("prevent").submit(); document.getElementById("second").submit()`)
		if len(ids) != 2 || ids[0] == ids[1] || pending(rt) != 2 {
			t.Fatalf("ids %v, %d pending", ids, pending(rt))
		}
	})
}
