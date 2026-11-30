package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
)

// dialogTab is a tab stopped on a dialog; it records what was answered.
type dialogTab struct {
	open     map[string]any
	answered []map[string]any
}

func newDialogTest(t *testing.T, url string, agent bool) (*browserTest, *dialogTab) {
	t.Helper()
	bt := newBrowserTest(t, agent)
	bt.fake.AddTab(url, "Coder · Agent", true)
	dt := &dialogTab{open: map[string]any{"open": true, "seq": 3, "type": "confirm", "message": "Delete the account?", "url": url}}
	bt.fake.On("dialog", func(c *extension.Command) (any, error) {
		if c.Params["action"] == "status" {
			if dt.open == nil {
				return map[string]any{"open": false, "watching": true}, nil
			}
			return dt.open, nil
		}
		if dt.open == nil {
			return nil, errors.New("no_dialog: no dialog is open on this tab")
		}
		dt.answered = append(dt.answered, c.Params)
		dt.open = nil
		return map[string]any{"handled": true}, nil
	})
	return bt, dt
}

func TestBrowserDialogReadDismissAndAccept(t *testing.T) {
	bt, dt := newDialogTest(t, "http://localhost:3000/", true)
	if res := bt.runJSON("dialog"); res["open"] != true || res["type"] != "confirm" || res["message"] != "Delete the account?" || res["untrusted"] != true {
		t.Fatalf("dialog = %v", res)
	}
	if res := bt.runJSON("dialog", "accept"); res["status"] != "accepted" || dt.answered[0]["action"] != "accept" || dt.answered[0]["seq"] != 3 {
		t.Fatalf("accept on a local page = %v %v", res, dt.answered)
	}
	if _, err := bt.run("dialog", "accept"); jsonCode(err) != "no_dialog" {
		t.Fatalf("accept with none open: %v", err)
	}
	bt, dt = newDialogTest(t, "http://localhost:3000/", true)
	if res := bt.runJSON("dialog", "dismiss"); res["status"] != "dismissed" || dt.answered[0]["action"] != "dismiss" {
		t.Fatalf("dismiss = %v %v", res, dt.answered)
	}
	for _, bad := range [][]string{{"dialog", "ok"}, {"dialog", "dismiss", "--text", "x"}} {
		if _, err := bt.run(bad...); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}

func TestAcceptingADialogOnARealSiteWaitsForApproval(t *testing.T) {
	bt, dt := newDialogTest(t, "https://example.com/account", true)
	allowExample(t, bt)
	out, err := bt.run("dialog", "accept")
	if exitCodeFor(err) != 3 || !strings.Contains(out, "awaiting_approval") || !strings.Contains(out, "dialog accept --hil") || len(dt.answered) != 0 {
		t.Fatalf("accept: %v %s (answered %v)", err, out, dt.answered)
	}
	id := strings.Split(strings.Split(out, `"hil_id": "`)[1], `"`)[0]
	it, err := browserctl.GetSubmitItem(t.Context(), bt.db().DB, "default", id)
	if err != nil || it.Via != browserctl.ViaDialog || it.Form.Fields[0].Value != "Delete the account?" {
		t.Fatalf("item = %+v %v", it, err)
	}
	// Not before a person approved it, and not through `browser submit`.
	if _, err := bt.run("dialog", "accept", "--hil", id); jsonCode(err) != "submit_pending" || len(dt.answered) != 0 {
		t.Fatalf("an unapproved accept: %v", err)
	}
	t.Setenv("CLAUDECODE", "")
	if _, err := runHIL(t, bt.cfg, "approve", id); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	if _, err := bt.run("submit", "--hil", id); err == nil || len(dt.answered) != 0 {
		t.Fatalf("browser submit took a dialog item: %v", err)
	}
	// Another dialog than the approved one is not accepted, and the approval is kept.
	was := dt.open
	dt.open = map[string]any{"open": true, "seq": 4, "type": "confirm", "message": "Send all your money?", "url": "https://example.com/account"}
	if _, err := bt.run("dialog", "accept", "--hil", id); jsonCode(err) != "submit_changed" || len(dt.answered) != 0 {
		t.Fatalf("another dialog: %v", err)
	}
	dt.open = was
	if res := bt.runJSON("dialog", "accept", "--hil", id); res["status"] != "accepted" || len(dt.answered) != 1 {
		t.Fatalf("approved accept = %v", res)
	}
	dt.open = was
	if _, err := bt.run("dialog", "accept", "--hil", id); jsonCode(err) != "submit_consumed" || len(dt.answered) != 1 {
		t.Fatalf("a second use: %v", err)
	}
}

func TestACommandStoppedByADialogSaysSo(t *testing.T) {
	bt := newBrowserTest(t, true)
	bt.fake.AddTab("http://localhost:3000/", "Coder · Agent", true)
	bt.fake.On(extension.CmdClick, func(*extension.Command) (any, error) {
		return nil, errors.New("dialog_open: the page opened a confirm dialog while click ran")
	})
	_, err := bt.run("click", "#del")
	if exitCodeFor(err) != 3 || jsonCode(err) != "dialog_open" || !strings.Contains(err.Error(), "browser dialog") {
		t.Fatalf("click: %v", err)
	}
}
