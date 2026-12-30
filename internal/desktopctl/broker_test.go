package desktopctl_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

var agent = Caller{Session: "a"}

func see(t *testing.T, b *Broker) *View {
	t.Helper()
	v, err := b.See(context.Background(), agent, SeeArgs{App: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// element is the id the view gave the line containing text.
func element(t *testing.T, v *View, text string) string {
	t.Helper()
	for _, line := range strings.Split(v.Elements, "\n") {
		if strings.Contains(line, text) {
			return strings.Fields(line)[0]
		}
	}
	t.Fatalf("no %q in\n%s", text, v.Elements)
	return ""
}

func click(t *testing.T, b *Broker, name string) (*ActResult, error) {
	t.Helper()
	v := see(t, b)
	return b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, name)})
}

func code(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return ""
}

func TestAnUnlistedAppIsNotSeenUntilTheUserAllowsIt(t *testing.T) {
	b, _, user := desktoptest.Broker(t)
	b.Rules = func() (Rules, error) { return Rules{}, os.ErrNotExist }
	_, err := b.See(context.Background(), agent, SeeArgs{App: "Notes"})
	if code(err) != CodeNotAllowed {
		t.Fatalf("want app_not_allowed, got %v", err)
	}
	user.Yes = false
	if _, err := b.Ask(context.Background(), agent, RequestArgs{App: "Notes"}); code(err) != CodeDenied {
		t.Fatalf("want denied, got %v", err)
	}
	user.Yes = true
	if _, err := b.Ask(context.Background(), agent, RequestArgs{App: "Notes"}); code(err) != CodeDenied || len(user.Asked) != 1 {
		t.Fatalf("a refusal must not be asked again: %v, asked %d", err, len(user.Asked))
	}
	if _, err := b.Ask(context.Background(), agent, RequestArgs{App: "Notes", Access: AccessLook}); err != nil {
		t.Fatal(err)
	}
	v := see(t, b)
	_, err = b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "New Note")})
	if code(err) != CodeNotAllowed {
		t.Fatalf("look access must not act: %v", err)
	}
}

func TestADraftStepNeedsNoApprovalAndASendDoes(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	res, err := click(t, b, "New Note")
	if err != nil || res.Level != LevelDraft || res.Approved || len(user.Asked) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = click(t, b, "Send")
	if err != nil || res.Level != LevelConseq || !res.Approved || len(user.Asked) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(drv.Acted) != 2 || res.View == nil {
		t.Fatalf("acted %v", drv.Acted)
	}
}

func TestARefusedSendIsNotDeliveredNorAskedAgain(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	user.Yes = false
	for range 2 {
		if _, err := click(t, b, "Send"); err == nil {
			t.Fatal("want a refusal")
		}
	}
	if len(drv.Acted) != 0 || len(user.Asked) != 1 {
		t.Fatalf("acted %d, asked %d", len(drv.Acted), len(user.Asked))
	}
}

func TestATargetThatChangesDuringTheDialogIsNotActedOn(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	user.During = func() { drv.Tree.Children[2].Value = "other words" }
	if _, err := click(t, b, "Send"); code(err) != CodeStale {
		t.Fatalf("got %v", err)
	}
	if len(drv.Acted) != 0 {
		t.Fatal("acted on a changed target")
	}
}

func TestWhatIsNeverDone(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	drv.Tree.Children = append(drv.Tree.Children, &Node{Ref: "x", Role: "textfield", Name: "PIN", Value: "1234", States: []string{"secure"}})
	v := see(t, b)
	if strings.Contains(v.Elements, "1234") {
		t.Fatal("a secure value was shown")
	}
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActType, Observation: v.Observation, Element: element(t, v, "PIN"), Text: "0000"})
	if code(err) != CodeForbidden {
		t.Fatalf("secure field: %v", err)
	}
	for _, app := range []App{{Name: "Terminal", PID: 2}, {Name: "1Password", PID: 3}, {Name: "System Settings", PID: 4}, {Name: "monoagent", PID: 5}} {
		drv.Running = []App{app}
		if _, err := b.Ask(context.Background(), agent, RequestArgs{App: app.Name}); code(err) != CodeForbidden {
			t.Errorf("%s: %v", app.Name, err)
		}
	}
}

func TestBrowserPagesAreLeftToTheBrowserTools(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	chrome := App{Name: "Google Chrome", PID: 7, BundleID: "com.google.Chrome"}
	drv.Running = []App{chrome}
	drv.Tree = &Node{Role: "window", Children: []*Node{desktoptest.Ref("button", "Reload"), {Role: "webarea", Children: []*Node{desktoptest.Ref("button", "Buy now")}}}}
	b.Grants.Allow(chrome, AccessUse)
	v, err := b.See(context.Background(), agent, SeeArgs{App: chrome.Name})
	if err != nil || strings.Contains(v.Elements, "Buy now") {
		t.Fatalf("%v %v", v, err)
	}
	if _, err := b.See(context.Background(), agent, SeeArgs{App: chrome.Name, Screenshot: true}); code(err) != CodeForbidden {
		t.Fatalf("browser screenshot: %v", err)
	}
}

func TestStopRefusesAndOnlyTheUserResumes(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	v := see(t, b)
	if err := b.Stop(agent); err != nil {
		t.Fatal(err)
	}
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "New Note")})
	if code(err) != CodeStopped || len(drv.Acted) != 0 {
		t.Fatalf("%v", err)
	}
	user.Yes = false
	if err := b.Resume(context.Background(), agent); err == nil || !b.Stopped() {
		t.Fatal("resume needs the user's yes")
	}
	user.Yes = true
	if err := b.Resume(context.Background(), agent); err != nil || b.Stopped() {
		t.Fatal(err)
	}
}

func TestItWaitsForTheUser(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	b.System = &desktoptest.Machine{Idle: 0}
	if _, err := click(t, b, "New Note"); code(err) != CodeUserActive || len(drv.Acted) != 0 {
		t.Fatalf("%v", err)
	}
	b.System = &desktoptest.Machine{Idle: time.Hour, Locked: true}
	if _, err := click(t, b, "New Note"); code(err) != CodeLocked {
		t.Fatalf("%v", err)
	}
}

func TestOneAgentAtATime(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	if err := b.Lease.Acquire("someone else", time.Minute, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := click(t, b, "New Note"); code(err) != CodeBusy {
		t.Fatalf("%v", err)
	}
}

func TestAnUncertainDeliveryIsNotRepeatedSilently(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	drv.OnAct = func(*desktoptest.Driver, Action) (Delivery, error) {
		d := Delivery{State: "delivery_uncertain", Retry: "unsafe"}
		return d, &DriverError{Code: "TIMEOUT", Delivery: d}
	}
	res, err := click(t, b, "New Note")
	if err != nil || res.Advice == "" {
		t.Fatalf("%+v %v", res, err)
	}
	user.Yes = false
	if _, err := click(t, b, "New Note"); code(err) != CodeNotApproved || len(drv.Acted) != 1 {
		t.Fatalf("a repeat must go to the user: %v", err)
	}
}

func TestLoopsAreRefused(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	var res *ActResult
	for range 3 {
		var err error
		if res, err = click(t, b, "New Note"); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(res.Advice, "Stuck") {
		t.Fatalf("%q", res.Advice)
	}
	if _, err := click(t, b, "New Note"); code(err) != CodeStuck {
		t.Fatalf("%v", err)
	}
}

func TestExpectationIsChecked(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	drv.OnAct = func(d *desktoptest.Driver, _ Action) (Delivery, error) {
		d.Tree.Children = append(d.Tree.Children, &Node{Role: "statictext", Value: "Saved"})
		return Delivery{State: "delivered_unverified", Retry: "unsafe"}, nil
	}
	v := see(t, b)
	res, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "New Note"), Expect: "saved"})
	if err != nil || res.Verified == nil || !*res.Verified {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestRestrictOnlyNarrows(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	if err := b.Restrict(agent, RestrictArgs{Apps: []string{"Mail"}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Restrict(agent, RestrictArgs{Apps: []string{"Notes"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.See(context.Background(), agent, SeeArgs{App: "Notes"}); code(err) != CodeForbidden {
		t.Fatalf("%v", err)
	}
}

func TestTheRecordChainAndScreenshotSweep(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	v, err := b.See(context.Background(), agent, SeeArgs{App: "Notes", Screenshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := click(t, b, "New Note"); err != nil {
		t.Fatal(err)
	}
	n, err := VerifyRecord(b.Paths.Record)
	if err != nil || n < 4 {
		t.Fatal(n, err)
	}
	data, _ := os.ReadFile(b.Paths.Record)
	os.WriteFile(b.Paths.Record, []byte(strings.Replace(string(data), "New Note", "Old Note", 1)), 0o600)
	if _, err := VerifyRecord(b.Paths.Record); err == nil {
		t.Fatal("an edited entry must break the chain")
	}
	SweepShots(filepath.Dir(v.Screenshot), time.Now().Add(25*time.Hour))
	if _, err := os.Stat(v.Screenshot); !os.IsNotExist(err) {
		t.Fatal("old screenshot kept")
	}
}

func TestRulesFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	for body, ok := range map[string]bool{
		`{"version":1,"apps":[{"name":"Notes","access":"use"}]}`: true,
		`{"version":2,"apps":[]}`:                                false,
		`{"version":1,"apps":[{"name":"Notes","access":"all"}]}`: false,
		`{"version":1,"everything":true}`:                        false,
		`{"version":1} {"version":1}`:                            false,
	} {
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := LoadRules(path, os.Getuid()); (err == nil) != ok {
			t.Errorf("%s: %v", body, err)
		}
	}
	os.WriteFile(path, []byte(`{"version":1}`), 0o600)
	os.Chmod(path, 0o666)
	if _, err := LoadRules(path, os.Getuid()); err == nil {
		t.Error("a world-writable rules file was read")
	}
}

func TestOverTheSocket(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	dir, err := os.MkdirTemp("", "d") // socket paths are short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := Listen(filepath.Join(dir, "s"))
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Serve(ctx, l)
	defer l.Close()
	c := Client{Socket: filepath.Join(dir, "s"), Session: "a"}
	res, err := c.Call(ctx, Request{Op: OpSee, See: SeeArgs{App: "Notes"}})
	if err != nil || res.View == nil {
		t.Fatal(res, err)
	}
	_, err = c.Call(ctx, Request{Op: OpSee, See: SeeArgs{App: "Nothing"}})
	if code(err) != CodeInvalid {
		t.Fatal(err)
	}
}
