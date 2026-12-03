package browserctl_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/browserctl/browserctltest"
	"github.com/monoes/mono-agent/internal/extension"
	"github.com/monoes/mono-agent/internal/testdb"
)

// gatedPress presses key as an agent on a real site whose focus script answers
// focus, and returns whether it was a real key, the real key events sent and
// the page-script ones.
func gatedPress(t *testing.T, focus map[string]any, selector, key string) (real bool, events int, scripted []map[string]interface{}) {
	t.Helper()
	f := browserctltest.New()
	tab := f.AddTab("https://example.com/", "Coder · Agent", true)
	f.On("eval_cdp", func(*extension.Command) (any, error) { return map[string]any{"result": focus}, nil })
	s, err := browserctl.Open(browserctl.Options{Profile: "p1", Sender: f, Tab: tab, Allowlist: []string{"https://example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	k, err := browserctl.ParseKey(key)
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	if real, err = s.Press(context.Background(), nil, selector, k); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	for _, c := range f.Calls() {
		if c.Params["method"] == "Input.dispatchKeyEvent" {
			events++
		}
		if c.Type == extension.CmdKeyboardPress {
			delete(c.Params, "expectOrigin")
			scripted = append(scripted, c.Params)
		}
	}
	return real, events, scripted
}

func focusKind(kind string, arrows bool) map[string]any {
	return map[string]any{"kind": kind, "arrows": arrows, "onTarget": true, "path": "#e"}
}

func TestAgentKeysOnARealSite(t *testing.T) {
	setEnv(t, true)
	field, message, body := focusKind("field", true), focusKind("multiline", true), focusKind("none", true)
	frame, radio, dropdown, link := focusKind("frame", false), focusKind("control", false), focusKind("choice", false), focusKind("control", false)
	elsewhere := map[string]any{"kind": "control", "onTarget": false, "path": "#other"}
	for _, tc := range []struct {
		key      string
		focus    map[string]any
		selector string
		real     bool
	}{
		{"Tab", body, "", true},
		{"Tab", link, "", true},
		{"Escape", message, "", true},
		{"ArrowDown", field, "", true},
		{"PageDown", body, "", true},
		{"ArrowDown", radio, "", false}, // it would choose another option
		{"ArrowDown", dropdown, "", false},
		{"ArrowUp", focusKind("field", false), "", false}, // a number box
		{"Tab", frame, "", false},
		{"Space", field, "", false},
		{"a", field, "", false},
		{"Backspace", message, "", false},
		{"l", body, "", false},
		{"Delete", body, "", false},
		{"F5", message, "", false},
		{"Tab", elsewhere, "#row", false}, // the target did not take the focus
	} {
		real, events, scripted := gatedPress(t, tc.focus, tc.selector, tc.key)
		if real != tc.real || tc.real != (events == 2) || tc.real == (len(scripted) == 1) {
			t.Errorf("%s on %v: real %v, %d real events, scripted %v; want real=%v", tc.key, tc.focus["kind"], real, events, scripted, tc.real)
		}
	}
}

// The page-script key is what it has always been: the key as typed and the
// selector, whatever the modifiers or spelling, so no chord reaches a page as
// one.
func TestAgentKeysOnARealSiteCarryNoModifiers(t *testing.T) {
	setEnv(t, true)
	keys := []string{"Space"}
	names := []string{"Control", "Shift", "Alt", "Meta"}
	for bits := 1; bits < 1<<len(names); bits++ {
		var mods []string
		for i, n := range names {
			if bits&(1<<i) != 0 {
				mods = append(mods, n)
			}
		}
		for _, k := range []string{"Space", "Tab", "Escape", "ArrowDown", "a", "Backspace", "Insert", "F5"} {
			keys = append(keys, strings.Join(append(mods, k), "+"))
		}
	}
	for _, key := range keys {
		real, events, scripted := gatedPress(t, focusKind("multiline", true), "#msg", key)
		if real || events != 0 || len(scripted) != 1 || !reflect.DeepEqual(scripted[0], map[string]interface{}{"key": key, "selector": "#msg"}) {
			t.Fatalf("%s: real %v, %d real events, scripted %v", key, real, events, scripted)
		}
	}
}

// Every Enter, however it is spelled and whatever has the focus, sends no key:
// it waits for approval, or with nothing to show a person it is refused.
func TestAgentEnterOnARealSiteSendsNoKey(t *testing.T) {
	setEnv(t, true)
	db := testdb.Open(t).DB
	keys := []string{"Enter", "enter", "ENTER", "Return", "return"}
	names := []string{"Control", "Shift", "Alt", "Meta"}
	for bits := 1; bits < 1<<len(names); bits++ {
		var mods []string
		for i, n := range names {
			if bits&(1<<i) != 0 {
				mods = append(mods, n)
			}
		}
		keys = append(keys, strings.Join(append(mods, "Enter"), "+"))
	}
	press := func(focus map[string]any, selector, key string) error {
		f := browserctltest.New()
		tab := f.AddTab("https://example.com/", "Coder · Agent", true)
		f.On("eval_cdp", func(c *extension.Command) (any, error) {
			if expr, _ := c.Params["expression"].(string); strings.HasPrefix(expr, "/*mono:target*/") {
				return map[string]any{"result": map[string]any{"found": true, "selector": "#e", "kind": "textarea", "digest": "d"}}, nil
			}
			return map[string]any{"result": focus}, nil
		})
		s, err := browserctl.Open(browserctl.Options{Profile: "default", Sender: f, Tab: tab, Allowlist: []string{"https://example.com"}})
		if err != nil {
			t.Fatal(err)
		}
		k, err := browserctl.ParseKey(key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		_, err = s.Press(context.Background(), db, selector, k)
		for _, c := range f.Calls() {
			if c.Params["method"] == "Input.dispatchKeyEvent" || c.Type == extension.CmdKeyboardPress {
				t.Errorf("%s on %v sent a key", key, focus["kind"])
			}
		}
		return err
	}
	for _, key := range keys {
		for _, kind := range []string{"field", "multiline", "choice", "control", "other"} {
			focus := focusKind(kind, false)
			if kind == "control" {
				focus["onTarget"] = false // a control the key was not aimed at
			}
			var held *browserctl.AwaitingApproval
			if err := press(focus, "", key); kind != "control" && !errors.As(err, &held) {
				t.Errorf("%s on %s: %v", key, kind, err)
			}
		}
		var held *browserctl.AwaitingApproval
		if err := press(map[string]any{"kind": "other", "onTarget": false, "path": ""}, "#row", key); !errors.As(err, &held) || held.Via != browserctl.ViaEnter {
			t.Errorf("%s aimed at an element that takes no focus: %v", key, err)
		}
		for _, focus := range []map[string]any{focusKind("none", true), focusKind("frame", false), {"kind": "other", "onTarget": true}} {
			var refused *browserctl.EnterNeedsTargetError
			if focus["kind"] == "other" {
				focus["path"] = ""
			}
			if err := press(focus, "", key); !errors.As(err, &refused) {
				t.Errorf("%s on %v: %v", key, focus["kind"], err)
			}
		}
	}
}
