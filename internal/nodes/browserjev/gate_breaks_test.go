package browserjev

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/jevpick"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// atPage is a guarded driver whose page has the address url.
type atPage struct {
	*guardedDriver
	url string
}

func (d atPage) Observe(context.Context) (*jevpick.PageState, error) {
	p := searchPage(d.query, d.results)
	p.URL = d.url
	return p, nil
}

func (d atPage) Fresh(p *jevpick.PageState, _ *jevpick.Action) (bool, error) {
	return p.Fingerprint == searchPage(d.query, d.results).Fingerprint, nil
}

// A run an AI started delivers no line break to a real site, where a page may
// send on one; a person's run, and an AI's on a local page, type it as written.
func TestAnAIRunTypesNoLineBreakOnARealSite(t *testing.T) {
	for _, tc := range []struct {
		ai   bool
		url  string
		want string
	}{
		{true, "https://shop.example.com/", "e1:dear all see attached"},
		{true, "http://localhost:3000/", "e1:dear all\nsee attached\n"},
		{false, "https://shop.example.com/", "e1:dear all\nsee attached\n"},
	} {
		if tc.ai {
			t.Setenv(EnvAICaller, "chat")
		} else {
			t.Setenv(EnvAICaller, "")
		}
		policyServer(t, nil)
		drv := &guardedDriver{fakeDriver: &fakeDriver{}}
		drv.g = &fakeGuard{url: tc.url, decisions: []string{"approved"}, drv: drv.fakeDriver}
		n := &Node{
			writer: func(context.Context, map[string]any) (string, error) { return "dear all\nsee attached\n", nil },
			open:   func(context.Context, string) (driver, func(), error) { return atPage{drv, tc.url}, func() {}, nil },
		}
		out, err := n.Execute(vault.ContextWithProfileID(context.Background(), "p1"), workflow.NodeInput{}, map[string]interface{}{
			"url": tc.url, "goal": "Search for zurich", "api_key": "k", "timeout": float64(20), "max_actions": float64(1),
		})
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		if len(drv.executed) == 0 || drv.executed[0] != tc.want {
			t.Errorf("ai=%v %s: executed %q, want %q (%v)", tc.ai, tc.url, drv.executed, tc.want, out[0].Items[0].JSON["reason"])
		}
	}
}

func TestHeldChoice(t *testing.T) {
	for _, tc := range []struct {
		action jevpick.Action
		held   bool
	}{
		{jevpick.Action{Kind: "select", Label: "State → Publish", Value: "v2"}, true},
		{jevpick.Action{Kind: "select", Label: "State → Go live", Value: "publish"}, true},
		// The whole label is judged, the dropdown's own name included.
		{jevpick.Action{Kind: "select", Label: "Post type → Draft", Value: "draft"}, true},
		{jevpick.Action{Kind: "click", Role: "option", Label: "Send now"}, true},
		{jevpick.Action{Kind: "click", Role: "menuitemradio", Label: "Publish"}, true},
		{jevpick.Action{Kind: "click", Role: "option", Label: "Archive"}, false},
		{jevpick.Action{Kind: "click", Role: "menuitem", Label: "Publish"}, true},
		{jevpick.Action{Kind: "click", Role: "menuitemcheckbox", Label: "Publish"}, true},
		{jevpick.Action{Kind: "click", Role: "radio", Label: "Publish"}, true},
		{jevpick.Action{Kind: "click", Role: "radio", Label: "Everyone", Value: "publish_now"}, true},
		{jevpick.Action{Kind: "click", Role: "checkbox", Label: "Published"}, true},
		{jevpick.Action{Kind: "click", Role: "switch", Label: "Publishing"}, true},
		{jevpick.Action{Kind: "click", Role: "radio", Label: "Archive"}, false},
		// An arrow inside the option's own words hides nothing.
		{jevpick.Action{Kind: "select", Label: "State → Publish → live", Value: "v2"}, true},
		{jevpick.Action{Kind: "select", Label: "State → sendNow", Value: "v3"}, true},
		{jevpick.Action{Kind: "fill", Label: "Publish date"}, false},
		{jevpick.Action{Kind: "scroll", Label: "Scroll down"}, false},
	} {
		if why := heldChoice(&tc.action); (why != "") != tc.held || (tc.held && !strings.Contains(why, "approval")) {
			t.Errorf("%+v: %q, want held=%v", tc.action, why, tc.held)
		}
	}
}
