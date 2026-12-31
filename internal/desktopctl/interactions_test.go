package desktopctl_test

import (
	"context"
	"os"
	"strings"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

// The features built apart, held together: the run grant against the mission
// app list, saved replays, browser page content, the stop key and the VM.

func grantedRig(t *testing.T) (*grantRig, Caller) {
	t.Helper()
	r := granted(t)
	return r, Caller{PID: 31, UID: os.Getuid(), Session: "boss"}
}

func actOn(t *testing.T, b *Broker, c Caller, app, name string, args ActArgs) error {
	t.Helper()
	v, err := b.See(context.Background(), c, SeeArgs{App: app})
	if err != nil {
		return err
	}
	args.Observation, args.Element = v.Observation, element(t, v, name)
	_, err = b.Act(context.Background(), c, args)
	return err
}

func TestAGrantDoesNotWidenAMissionsAppList(t *testing.T) {
	r, boss := grantedRig(t)
	r.b.Procs = &fakeProcs{parent: map[int]int{31: 30, 30: 20}, dead: map[int]bool{}}
	if err := r.b.Restrict(Caller{PID: 30, Session: "m"}, RestrictArgs{Group: "m1", Apps: []string{"Mail"}}); err != nil {
		t.Fatal(err)
	}
	if err := actOn(t, r.b, boss, "Notes", "Send", ActArgs{Action: ActClick}); err == nil {
		t.Fatal("the grant opened an app the mission did not choose")
	}
	if len(r.drv.Acted) != 0 || len(r.user.Asked) != 1 { // only the grant dialog
		t.Fatal(r.drv.Acted, r.user.Asked)
	}
}

func TestAReplayedSendIsAskedUnderAGrant(t *testing.T) {
	r, boss := grantedRig(t)
	match := &Match{Role: "button", Name: "Send", Path: "window"}
	asked := len(r.user.Asked)
	r.user.Yes = false
	_, err := r.b.Act(context.Background(), boss, ActArgs{Action: ActClick, App: "Notes", Match: match})
	if code(err) != CodeNotApproved || len(r.user.Asked) != asked+1 || len(r.drv.Acted) != 0 {
		t.Fatal(err, len(r.user.Asked), r.drv.Acted)
	}
}

func TestAGrantDoesNotOpenPageContentOrTheAddressBar(t *testing.T) {
	r, boss := grantedRig(t)
	full := false
	r.b.Sites = func(string) bool { return full }
	safari := App{Name: "Safari", PID: 11, BundleID: "com.apple.Safari"}
	bar := desktoptest.Ref("textfield", "Address and search bar")
	bar.Value = "example.com"
	r.drv.Running = []App{safari}
	r.drv.Tree = &Node{Role: "window", Name: "Safari", Children: []*Node{bar,
		{Role: "webarea", Name: "Page", Children: []*Node{desktoptest.Ref("button", "Buy now")}}}}
	v, err := r.b.See(context.Background(), boss, SeeArgs{App: "Safari"})
	if err != nil || strings.Contains(v.Elements, "Buy now") {
		t.Fatal(v, err)
	}
	for _, open := range []bool{false, true} {
		full = open
		err := actOn(t, r.b, boss, "Safari", "Address and search bar", ActArgs{Action: ActType, Text: "blocked.example"})
		if code(err) != CodeForbidden {
			t.Fatal("typed in the address bar", open, err)
		}
	}
	if len(r.drv.Acted) != 0 {
		t.Fatal(r.drv.Acted)
	}
}

func TestEscTwiceEndsAGrantThatIsBetweenActions(t *testing.T) {
	r, _ := grantedRig(t)
	press(t, r.b, &fakeKeys{allowed: true}, "x.x.")
	if !r.b.Stopped() || r.b.Runs.Info(Caller{PID: 31}) != nil {
		t.Fatal("the grant outlived the stop key")
	}
}

// vmRig is a broker with a VM beside the desktop; both run an app "Notes".
func vmRig(t *testing.T) (*Broker, *desktoptest.Driver, *desktoptest.Driver, *desktoptest.User) {
	t.Helper()
	b, host, user := desktoptest.Broker(t)
	_, vm, _ := desktoptest.Broker(t)
	vm.Running = []App{{Name: "Notes", PID: 99, BundleID: "vm.Notes"}}
	b.DriverFor = func(c Caller) Driver {
		if c.VM {
			return vm
		}
		return host
	}
	return b, host, vm, user
}

func handle(b *Broker, op string, req Request) Response {
	req.Version, req.Op = 1, op
	return b.Handle(context.Background(), Caller{PID: 500, UID: os.Getuid(), Session: "a"}, req)
}

func TestTheVMHasTheBrokersRulesRecordAndStop(t *testing.T) {
	b, host, vm, user := vmRig(t)
	// The rule for this Mac's Notes is by bundle id: it is not the VM's.
	b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{BundleID: "com.apple.Notes", Access: AccessUse}}}, nil
	}
	if res := handle(b, OpVMSee, Request{See: SeeArgs{App: "Notes"}}); res.Error == nil || res.Error.Code != CodeNotAllowed {
		t.Fatal(res.Error)
	}
	if res := handle(b, OpVMRequest, Request{Ask: RequestArgs{App: "Notes"}}); res.Error != nil {
		t.Fatal(res.Error)
	}
	see := handle(b, OpVMSee, Request{See: SeeArgs{App: "Notes"}})
	if see.Error != nil {
		t.Fatal(see.Error)
	}
	// A VM observation is not one of this Mac's.
	act := ActArgs{Action: ActClick, Observation: see.View.Observation, Element: element(t, see.View, "Send")}
	if res := handle(b, OpAct, Request{Act: act}); res.Error == nil || res.Error.Code != CodeStale {
		t.Fatal(res.Error)
	}
	user.Yes = false
	if res := handle(b, OpVMAct, Request{Act: act}); res.Error == nil || res.Error.Code != CodeNotApproved {
		t.Fatal("a send in the VM was not asked", res.Error)
	}
	if len(host.Acted)+len(vm.Acted) != 0 {
		t.Fatal(host.Acted, vm.Acted)
	}
	if n, err := VerifyRecord(b.Paths.Record); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	handle(b, OpStop, Request{})
	if res := handle(b, OpVMSee, Request{See: SeeArgs{App: "Notes"}}); res.Error == nil || res.Error.Code != CodeStopped {
		t.Fatal(res.Error)
	}
}

func TestAHelperWithNoVMDriverNeverUsesTheDesktopInstead(t *testing.T) {
	b, host, _ := desktoptest.Broker(t)
	res := handle(b, OpVMAct, Request{Act: ActArgs{Action: ActOpen, App: "Notes"}})
	if res.Error == nil || res.Error.Code != CodeUnavailable || len(host.Acted) != 0 {
		t.Fatal(res.Error, host.Acted)
	}
}

func TestVMScreenshotIsRefusedWhileAnUnallowedAppIsOnIt(t *testing.T) {
	b, _, vm, _ := vmRig(t)
	if res := handle(b, OpVMRequest, Request{Ask: RequestArgs{App: "Notes"}}); res.Error != nil {
		t.Fatal(res.Error)
	}
	shot := Request{See: SeeArgs{App: "Notes", Screenshot: true}}
	if res := handle(b, OpVMSee, shot); res.Error != nil {
		t.Fatal(res.Error)
	}
	vm.Running = append(vm.Running, App{Name: "chromium", PID: 100, BundleID: "vm.chromium"})
	if res := handle(b, OpVMSee, shot); res.Error == nil || res.Error.Code != CodeForbidden {
		t.Fatal(res.Error)
	}
}
