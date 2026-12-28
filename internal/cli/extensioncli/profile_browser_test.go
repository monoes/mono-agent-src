package extensioncli

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

type fakeProfileBrowserBridge struct {
	info       extension.ConnInfo
	resolveErr error
	resp       *extension.Response
	cmdErr     error
	lastTarget extension.Target
	lastCmd    *extension.Command
}

func (f *fakeProfileBrowserBridge) ResolveTarget(t extension.Target) (extension.ConnInfo, error) {
	return f.info, f.resolveErr
}

func (f *fakeProfileBrowserBridge) SendCommandTo(t extension.Target, cmd *extension.Command, _ time.Duration) (*extension.Response, error) {
	f.lastTarget = t
	f.lastCmd = cmd
	return f.resp, f.cmdErr
}

func TestProbeProfileBrowserBoundAndDefault(t *testing.T) {
	t.Run("bound via ProfileIDs with tabs capped and sanitized", func(t *testing.T) {
		tabs := make([]map[string]any, 0, 25)
		tabs = append(tabs, map[string]any{"title": "   ", "url": "https://secret.example/?token=abc"})
		tabs = append(tabs, map[string]any{"title": "Inbox\n\tMail", "url": "https://mail.example/?secret=1"})
		tabs = append(tabs, map[string]any{"title": strings.Repeat("a", 150), "url": "https://long.example/"})
		for i := 0; i < 22; i++ {
			tabs = append(tabs, map[string]any{"title": fmt.Sprintf("Tab %d", i), "url": "https://example.com/"})
		}
		f := &fakeProfileBrowserBridge{
			info: extension.ConnInfo{Instance: "edge-1", Label: "Edge Work", ProfileIDs: []string{"p-other", "p-work"}},
			resp: &extension.Response{Success: true, Data: map[string]any{"tabs": tabs}},
		}
		got, err := probeProfileBrowser(f, "p-work")
		if err != nil || got == nil {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		if got.Instance != "edge-1" || got.Label != "Edge Work" || !got.Bound {
			t.Fatalf("unexpected header: %+v", got)
		}
		if len(got.Tabs) != profileBrowserMaxTabs {
			t.Fatalf("tabs len = %d, want %d", len(got.Tabs), profileBrowserMaxTabs)
		}
		if got.Tabs[0] != "Inbox Mail" {
			t.Errorf("tab[0] = %q, want normalized single-line title", got.Tabs[0])
		}
		if len([]rune(got.Tabs[1])) != profileBrowserMaxTitleLen || !strings.HasSuffix(got.Tabs[1], "...") {
			t.Errorf("tab[1] len=%d %q, want capped at %d", len([]rune(got.Tabs[1])), got.Tabs[1], profileBrowserMaxTitleLen)
		}
		for _, title := range got.Tabs {
			if strings.Contains(title, "https://") || strings.Contains(title, "secret") {
				t.Errorf("URL leaked into tab title: %q", title)
			}
		}
		if f.lastCmd == nil || f.lastCmd.Type != extension.CmdListTabs || f.lastTarget.Instance != "edge-1" {
			t.Errorf("list_tabs sent to %+v cmd=%+v", f.lastTarget, f.lastCmd)
		}
	})

	t.Run("default fallback when unbound", func(t *testing.T) {
		f := &fakeProfileBrowserBridge{
			info: extension.ConnInfo{Instance: "chrome-1", Label: ""},
			resp: &extension.Response{Success: true, Data: map[string]any{"tabs": []map[string]any{{"title": "Docs"}}}},
		}
		got, err := probeProfileBrowser(f, "p-work")
		if err != nil || got == nil {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		if got.Bound || got.Label != "chrome-1" || len(got.Tabs) != 1 || got.Tabs[0] != "Docs" {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("list_tabs error still returns browser identity", func(t *testing.T) {
		f := &fakeProfileBrowserBridge{
			info:   extension.ConnInfo{Instance: "chrome-1", Label: "Chrome", Profile: "p-work"},
			cmdErr: errors.New("timeout"),
		}
		got, err := probeProfileBrowser(f, "p-work")
		if err != nil || got == nil || !got.Bound || got.Label != "Chrome" || len(got.Tabs) != 0 {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	})

	t.Run("no browser returns nil, nil", func(t *testing.T) {
		for _, rerr := range []error{extension.ErrNoExtension, &extension.NoBrowserError{Profile: "p-work"}} {
			f := &fakeProfileBrowserBridge{resolveErr: rerr}
			got, err := probeProfileBrowser(f, "p-work")
			if err != nil || got != nil {
				t.Errorf("err=%v -> got=%+v, %v; want nil, nil", rerr, got, err)
			}
		}
	})
}
