package main

// What a held form submit does once approved, against a real page with the
// extension's real page guard in it. Opt-in, in a real browser:
//
//	MONOAGENT_E2E_BROWSER=/usr/bin/chromium go test -count=1 -run E2E ./cmd/monoagentcli/

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
<form id="refetch" method="post" action="/never"><input name="q" value="1"><button id="refetchbtn">Send</button></form>
<form id="hand" method="post" action="/never"><input name="q" value="1"><button id="handbtn">Send</button></form>
<form id="decoy" method="post" action="/never"><input name="q" value="1"></form>
<form id="down" method="post" action="/never"><input name="q" id="downq" value="1"><button id="downbtn">Send</button></form>
<form id="hover" method="post" action="/send"><input name="q" value="1"><button id="hoverbtn">Send</button></form>
<form id="loop" method="post" action="/send"><input name="q" id="loopq"></form>
<form id="secret" method="post" action="/send"><input type="hidden" name="to" id="secretq"></form>
<script>
const el = (id) => document.getElementById(id);
el("prevent").addEventListener("submit", (e) => e.preventDefault());
el("again").addEventListener("submit", (e) => { e.preventDefault(); el("again").submit(); });
for (const t of ["input", "change"]) el("autoq").addEventListener(t, () => el("auto").submit());
// Handlers that send by fetch and then submit again, the same form or another.
const post = () => fetch("/send", { method: "POST", body: "x", keepalive: true });
for (const [id, again] of [["refetch", "refetch"], ["hand", "decoy"]])
  el(id).addEventListener("submit", (e) => { e.preventDefault(); post(); el(again).submit(); });
// Sends on the press itself and changes the form for a moment.
window.addEventListener("pointerdown", (e) => {
  if (e.target.id !== "downbtn") return;
  post(); el("downq").value = "2"; setTimeout(() => { el("downq").value = "1"; }, 50);
}, true);
el("hoverbtn").addEventListener("mousemove", () => el("hover").submit());
// What reaches the page's own listeners.
window.dispatched = { submit: 0, mousedown: 0 };
for (const t of ["submit", "mousedown"]) window.addEventListener(t, () => { window.dispatched[t]++; }, true);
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

// maybeSent reads the error of a replay that reached the page and may have
// sent: its code and the cards of the page's new attempts.
func (rt replayTest) maybeSent(out string, err error) []string {
	rt.t.Helper()
	var f jsonErrorFields
	if !errors.As(err, &f) || jsonCode(err) != "submit_may_have_been_sent" || !strings.Contains(err.Error(), "may have been sent") {
		rt.t.Fatalf("not reported as possibly sent: %v %s", err, out)
	}
	ids, _ := f.JSONErrorFields()["new_hil_ids"].([]string)
	return ids
}

// One approval reaches the page at most once, however often it is run and
// whatever the page's own code does with it.
func TestE2EOneApprovalIsDispatchedOnce(t *testing.T) {
	click := func(sel string) func(replayTest) string {
		return func(rt replayTest) string {
			out, err := rt.run("click", sel, "--tab", itoa(rt.page.TabID))
			return rt.awaiting(out, err)[0]
		}
	}
	script := func(js string) func(replayTest) string {
		return func(rt replayTest) string { return rt.blocked(js)[0] }
	}
	for name, tc := range map[string]struct {
		ask      func(replayTest) string
		sends    int // after three runs
		newCards int
	}{
		"fetch then the same form, click":         {click("#refetchbtn"), 1, 1},
		"fetch then the same form, requestSubmit": {script(`document.getElementById("refetch").requestSubmit()`), 1, 1},
		"fetch then another form, click":          {click("#handbtn"), 1, 1},
		"fetch then another form, requestSubmit":  {script(`document.getElementById("hand").requestSubmit()`), 1, 1},
		"submits again, requestSubmit":            {script(`document.getElementById("again").requestSubmit()`), 0, 1},
		"inline submits again, requestSubmit":     {script(`document.getElementById("inline").requestSubmit()`), 0, 1},
		"submits again, click":                    {click("#againbtn"), 0, 1},
		"sends on the press":                      {click("#downbtn"), 1, 0},
		"submits on hover":                        {click("#hoverbtn"), 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			rt := newReplayTest(t)
			id := tc.ask(rt)
			approve(t, rt.browserTest, id)
			rt.page.Eval(`window.dispatched = { submit: 0, mousedown: 0 }`)
			var outs [3]string
			var errs [3]error
			var seen []string
			for i := range outs {
				outs[i], errs[i] = rt.submit(id)
				time.Sleep(300 * time.Millisecond)
				seen = append(seen, fmt.Sprint(rt.page.Eval(`JSON.stringify(window.dispatched || null)`)))
			}
			if n := rt.page.Sends(); n != tc.sends || rt.status(id) != "consumed" {
				t.Errorf("sends %d (want %d), approval %s; dispatched %v; %v", n, tc.sends, rt.status(id), seen, errs)
			}
			// Nothing more reaches the page after the first run.
			if seen[1] != seen[0] || seen[2] != seen[0] {
				t.Errorf("dispatches grew across runs: %v", seen)
			}
			if got := rt.page.Eval(`!window.dispatched || (window.dispatched.submit <= 1 && window.dispatched.mousedown <= 1)`); got != true {
				t.Errorf("dispatched more than once: %v", seen)
			}
			for i := 1; i < 3; i++ {
				if jsonCode(errs[i]) != "submit_consumed" {
					t.Errorf("run %d: %v %s", i+1, errs[i], outs[i])
				}
			}
			if tc.sends > 0 && tc.newCards == 0 {
				rt.maybeSent(outs[0], errs[0])
				return
			}
			next := rt.maybeSent(outs[0], errs[0])
			if len(next) != tc.newCards || next[0] == id || rt.status(next[0]) != "pending" {
				t.Errorf("new cards %v, want %d", next, tc.newCards)
			}
		})
	}
}

// Different submits are never folded into one card: those the form no longer
// holds are named.
func TestE2EDifferentHeldSubmitsAreNeverDroppedSilently(t *testing.T) {
	for name, tc := range map[string]struct {
		js      string
		dropped []string
		secrets int // dropped entries whose values are masked
	}{
		"one loop":       {`for (const v of ["alice", "bob", "carol"]) { loopq.value = v; loop.submit(); }`, []string{"alice", "bob"}, 0},
		"then reset":     {`for (const v of ["alice", "bob", "carol"]) { loopq.value = v; loop.submit(); } loopq.value = ""`, []string{"alice", "bob", "carol"}, 0},
		"hidden values":  {`for (const v of ["alice", "bob", "carol"]) { secretq.value = v; secret.submit(); }`, nil, 2},
		"the same twice": {`loopq.value = "dan"; loop.submit(); loop.submit()`, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			rt := newReplayTest(t)
			rt.page.Eval(`const el2 = (id) => document.getElementById(id);
				window.loop = el2("loop"); window.loopq = el2("loopq"); window.secret = el2("secret"); window.secretq = el2("secretq")`)
			rt.page.Eval(tc.js)
			time.Sleep(100 * time.Millisecond)
			out, err := rt.type_("x")
			ids := rt.awaiting(out, err)
			var a struct {
				Dropped []struct {
					Fields []browserctl.FormField `json:"fields"`
				} `json:"dropped"`
			}
			_ = json.Unmarshal([]byte(out), &a)
			var got []string
			masked := 0
			for _, d := range a.Dropped {
				for _, f := range d.Fields {
					if f.Type == "hidden" {
						masked++
					} else {
						got = append(got, f.Value)
					}
				}
			}
			if len(ids) != 1 || !slices.Equal(got, tc.dropped) || masked != tc.secrets {
				t.Errorf("cards %v, dropped %v (%d masked): %s", ids, got, masked, out)
			}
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
