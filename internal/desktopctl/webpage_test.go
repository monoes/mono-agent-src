package desktopctl_test

import (
	"context"
	"strings"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

func browser(t *testing.T, address string) (*Broker, *desktoptest.Driver, *desktoptest.User, *Node) {
	t.Helper()
	b, drv, user := desktoptest.Broker(t)
	chrome := App{Name: "Google Chrome", PID: 11, BundleID: "com.google.Chrome"}
	drv.Running = append(drv.Running, chrome)
	b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{Name: "Google Chrome", Access: AccessUse}}}, nil
	}
	bar := &Node{Ref: "x", Role: "textfield", Name: "Address and search bar", Value: address}
	frame := &Node{Role: "webarea", Children: []*Node{desktoptest.Ref("button", "Framed button")}}
	drv.Tree = &Node{Role: "window", Children: []*Node{
		{Role: "toolbar", Children: []*Node{bar}},
		{Role: "webarea", Name: "Page", Children: []*Node{desktoptest.Ref("link", "Page link"), desktoptest.Ref("textfield", "Search"), frame}},
	}}
	b.Sites = func(u string) bool { return strings.Contains(u, "//full.example") }
	return b, drv, user, bar
}

func seeChrome(t *testing.T, b *Broker) *View {
	t.Helper()
	v, err := b.See(context.Background(), agent, SeeArgs{App: "Google Chrome"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPageContentIsShownOnlyForAFullAccessSiteTheHelperSees(t *testing.T) {
	b, _, _, _ := browser(t, "full.example/inbox")
	v := seeChrome(t, b)
	if !strings.Contains(v.Elements, "Page link") || strings.Contains(v.Elements, "Framed button") {
		t.Fatal(v.Elements)
	}
	for _, address := range []string{"other.example", "", "full.example and more", "about:blank", "chrome://settings",
		"file:///etc/hosts", "https://full.example@evil.example", "full.exam…", "localhost:abc"} {
		b, _, _, _ := browser(t, address)
		if v := seeChrome(t, b); strings.Contains(v.Elements, "Page link") {
			t.Errorf("%q: page shown", address)
		}
	}
}

func TestPageContentStaysClosedWhenTheSiteCannotBeSure(t *testing.T) {
	for name, change := range map[string]func(*Broker, *Node, *Node){
		"no gate":       func(b *Broker, _, _ *Node) { b.Sites = nil },
		"bar focused":   func(_ *Broker, bar, _ *Node) { bar.States = []string{"focused"} },
		"no bar":        func(_ *Broker, bar, _ *Node) { bar.Name = "Find" },
		"two bars":      func(_ *Broker, bar, tree *Node) { c := *bar; tree.Children = append(tree.Children, &c) },
		"two web areas": func(_ *Broker, _, tree *Node) { tree.Children = append(tree.Children, &Node{Role: "webarea"}) },
	} {
		b, drv, _, bar := browser(t, "full.example")
		change(b, bar, drv.Tree)
		if v := seeChrome(t, b); strings.Contains(v.Elements, "Page link") {
			t.Errorf("%s: page shown", name)
		}
	}
}

func TestAPageClickIsAskedAndAChangedSiteStopsIt(t *testing.T) {
	b, drv, user, bar := browser(t, "full.example")
	v := seeChrome(t, b)
	args := ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "Page link")}
	res, err := b.Act(context.Background(), agent, args)
	if err != nil || !res.Approved || len(user.Asked) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	bar.Value = "other.example"
	drv.Acted = nil
	if _, err := b.Act(context.Background(), agent, args); code(err) != CodeForbidden || len(drv.Acted) != 0 {
		t.Fatalf("%v %+v", err, drv.Acted)
	}
}

func TestAgentsDoNotTypeInTheAddressBar(t *testing.T) {
	b, drv, _, bar := browser(t, "full.example")
	v := seeChrome(t, b)
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActSetValue, Observation: v.Observation,
		Element: element(t, v, "Address and search bar"), Text: "other.example"})
	if code(err) != CodeForbidden {
		t.Fatal(err)
	}
	bar.States = []string{"focused"}
	v = seeChrome(t, b)
	_, err = b.Act(context.Background(), agent, ActArgs{Action: ActPress, Observation: v.Observation, Key: "return"})
	if code(err) != CodeForbidden || len(drv.Acted) != 0 {
		t.Fatal(err)
	}
}
