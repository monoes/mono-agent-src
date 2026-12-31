package desktopctl_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

// The processes of the tests: the user's CLI (10), the coder host (20) with the
// turns it started (boss 30, child 40), their tools (31, 41), an unrelated
// agent (50) and an agent process asking for a grant (61).
type procs map[int]struct {
	parent int
	argv   []string
	env    []string
}

func world() procs {
	return procs{
		10: {parent: 1, argv: []string{"monoagentcli", "doomsday", "run"}},
		11: {parent: 1, argv: []string{"monoagentcli"}},
		20: {parent: 1, argv: []string{"monoagentcli", "coder", "host", "run"}},
		30: {parent: 20}, 31: {parent: 30},
		40: {parent: 20}, 41: {parent: 40},
		50: {parent: 1},
		60: {parent: 1, env: []string{"CLAUDECODE=1"}}, 61: {parent: 60},
	}
}

func (p procs) Chain(pid int) []Proc {
	var out []Proc
	for i := 0; i < 16 && pid > 1; i++ {
		e, ok := p[pid]
		if !ok {
			break
		}
		out = append(out, Proc{PID: pid, Stamp: "s"})
		pid = e.parent
	}
	return out
}

func (p procs) Args(pid int) ([]string, []string, bool) {
	e, ok := p[pid]
	return e.argv, e.env, ok
}

type grantRig struct {
	b     *Broker
	drv   *desktoptest.Driver
	user  *desktoptest.User
	procs procs
	awake int
	now   time.Time
}

var run1 = GrantRun{Profile: "p", Charter: "c1", Generation: 1}

func rig(t *testing.T) *grantRig {
	t.Helper()
	b, drv, user := desktoptest.Broker(t)
	b.Rules = func() (Rules, error) { return Rules{}, os.ErrNotExist } // nothing allowed but by the grant
	r := &grantRig{b: b, drv: drv, user: user, procs: world(), now: time.Now()}
	g := EnableRunGrants(b, r.procs)
	g.MinThink = -1
	g.Now = func() time.Time { return r.now }
	g.Awake = func() func() { r.awake++; return func() { r.awake-- } }
	return r
}

func (r *grantRig) do(pid int, a GrantArgs) (*GrantInfo, error) {
	res := r.b.Handle(context.Background(), Caller{PID: pid, UID: os.Getuid(), Session: "s"}, Request{Version: 1, Op: OpRunGrant, Grant: a})
	if res.Error != nil {
		return nil, res.Error
	}
	return res.Grant, nil
}

func request() GrantArgs {
	return GrantArgs{Action: GrantRequest, Profile: "p", Goal: "ship it", Budget: "$5", KeeperPID: 20,
		Secrets: []GrantSecret{{Name: "mail", Value: "hunter2", Uses: 2}}}
}

// granted is a bound grant with the boss turn and one child turn enrolled.
func granted(t *testing.T) *grantRig {
	t.Helper()
	r := rig(t)
	info, err := r.do(10, request())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []GrantArgs{
		{Action: GrantEnroll, PID: 30, Role: RoleBoss, Conversation: "boss", Run: run1},
		{Action: GrantEnroll, PID: 40, Role: RoleChild, Conversation: "kid", Run: run1},
	} {
		if _, err := r.do(20, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.do(10, GrantArgs{Action: GrantBind, ID: info.ID, Run: run1}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *grantRig) see(pid int, app string) error {
	_, err := r.b.See(context.Background(), Caller{PID: pid, Session: "x"}, SeeArgs{App: app})
	return err
}

func TestTheGrantDialogStatesWhatIsAcceptedAndNeedsThePhrase(t *testing.T) {
	r := rig(t)
	r.user.Yes = false
	if _, err := r.do(10, request()); code(err) != CodeDenied {
		t.Fatalf("a no: %v", err)
	}
	p := r.user.Asked[0]
	for _, want := range []string{"every app", "without asking", "send, delete, buy", "terminals", "CAPTCHA", "mail", "Password managers: closed", "ship it", "$5"} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("the dialog does not say %q:\n%s", want, p.Message)
		}
	}
	if p.Phrase != GrantPhrase || strings.Contains(p.Message, "hunter2") {
		t.Fatalf("phrase %q", p.Phrase)
	}
	if info, _ := r.do(30, GrantArgs{Action: GrantStatus}); info != nil || r.awake != 0 {
		t.Fatal("a declined grant exists")
	}
}

func TestAnAnswerTooFastForAPersonIsNo(t *testing.T) {
	r := rig(t)
	r.b.Runs.MinThink = time.Hour
	if _, err := r.do(10, request()); code(err) != CodeDenied {
		t.Fatal(err)
	}
}

func TestAnAgentProcessCannotEvenAskForAGrant(t *testing.T) {
	r := rig(t)
	for name, pid := range map[string]int{"marked ancestor": 61, "a turn of the host": 31, "the host itself": 20, "unknown process": 999, "no pid": 0} {
		if _, err := r.do(pid, request()); code(err) != CodeForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := request()
	bad.KeeperPID = 50 // not a coder host
	if _, err := r.do(10, bad); code(err) != CodeInvalid {
		t.Errorf("a keeper that is not the host: %v", err)
	}
	if len(r.user.Asked) != 0 {
		t.Fatal("a dialog was shown")
	}
}

func TestAGrantCannotBeWidenedOrTakenOver(t *testing.T) {
	r := granted(t)
	wider := request()
	wider.Passwords = []string{"1Password"}
	if _, err := r.do(10, wider); code(err) != CodeForbidden {
		t.Errorf("a second grant: %v", err)
	}
	for name, a := range map[string]GrantArgs{
		"enroll self as boss": {Action: GrantEnroll, PID: 50, Role: RoleBoss, Conversation: "me", Run: run1},
		"renew":               {Action: GrantRenew},
		"rebind":              {Action: GrantBind, ID: "x", Run: GrantRun{Profile: "p", Charter: "c2", Generation: 2}},
	} {
		for _, pid := range []int{50, 31, 41, 11} {
			if _, err := r.do(pid, a); code(err) != CodeForbidden {
				t.Errorf("%s from %d: %v", name, pid, err)
			}
		}
	}
}

func TestOnlyTheBossOfTheBoundRunHasTheGrant(t *testing.T) {
	r := granted(t)
	if err := r.see(31, "Notes"); err != nil {
		t.Fatalf("boss: %v", err)
	}
	for name, pid := range map[string]int{"child not lent": 41, "unrelated agent": 50, "the host": 20} {
		if err := r.see(pid, "Notes"); code(err) != CodeNotAllowed {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r.awake != 1 {
		t.Errorf("awake %d", r.awake)
	}
	// A turn of another run gets nothing.
	if _, err := r.do(20, GrantArgs{Action: GrantEnroll, PID: 50, Role: RoleBoss, Conversation: "old", Run: GrantRun{Profile: "p", Charter: "c0", Generation: 0}}); err != nil {
		t.Fatal(err)
	}
	if err := r.see(50, "Notes"); code(err) != CodeNotAllowed {
		t.Errorf("other run: %v", err)
	}
}

func TestTheBossActsWithoutADialogAndTheNeverListHolds(t *testing.T) {
	r := granted(t)
	boss := Caller{PID: 31, Session: "b"}
	v, err := r.b.See(context.Background(), boss, SeeArgs{App: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	asked := len(r.user.Asked)
	res, err := r.b.Act(context.Background(), boss, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "Send")})
	if err != nil || res.Level != LevelConseq || res.Approved || len(r.user.Asked) != asked {
		t.Fatalf("%+v %v", res, err)
	}
	r.drv.Running = append(r.drv.Running,
		App{Name: "Terminal", PID: 2, BundleID: "com.apple.Terminal"},
		App{Name: "System Settings", PID: 3, BundleID: "com.apple.systempreferences"},
		App{Name: "1Password", PID: 4, BundleID: "com.1password.1password"},
		App{Name: "monoagent", PID: 5, BundleID: "me.monoes.monoagent"},
		App{Name: "osascript", PID: 6})
	if err := r.see(31, "Terminal"); err != nil {
		t.Errorf("terminal: %v", err)
	}
	for _, app := range []string{"System Settings", "1Password", "monoagent", "osascript"} {
		if err := r.see(31, app); code(err) != CodeForbidden {
			t.Errorf("%s: %v", app, err)
		}
	}
}

func TestPasswordManagersOnlyWhenTickedAtLaunch(t *testing.T) {
	r := rig(t)
	a := request()
	a.Passwords = []string{"1Password"}
	info, err := r.do(10, a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.user.Asked[0].Message, "OPENED: \"1Password\"") {
		t.Fatal(r.user.Asked[0].Message)
	}
	_, _ = r.do(20, GrantArgs{Action: GrantEnroll, PID: 30, Role: RoleBoss, Conversation: "boss", Run: run1})
	_, _ = r.do(10, GrantArgs{Action: GrantBind, ID: info.ID, Run: run1})
	r.drv.Running = append(r.drv.Running, App{Name: "1Password", PID: 4, BundleID: "com.1password.1password"})
	if err := r.see(31, "1Password"); err != nil {
		t.Fatal(err)
	}
}

func TestLendingIsOneAtATimeAndNeverMore(t *testing.T) {
	r := granted(t)
	if _, err := r.do(41, GrantArgs{Action: GrantLend, Conversation: "kid"}); code(err) != CodeForbidden {
		t.Fatalf("a child lends to itself: %v", err)
	}
	if _, err := r.do(31, GrantArgs{Action: GrantLend, Conversation: "kid", Apps: []string{"Notes", "System Settings"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.see(41, "Notes"); err != nil {
		t.Fatalf("lent: %v", err)
	}
	r.drv.Running = append(r.drv.Running, App{Name: "Terminal", PID: 2, BundleID: "com.apple.Terminal"}, App{Name: "System Settings", PID: 3})
	for _, app := range []string{"Terminal", "System Settings"} {
		if err := r.see(41, app); code(err) != CodeForbidden {
			t.Errorf("beyond the loan, %s: %v", app, err)
		}
	}
	if _, err := r.do(41, GrantArgs{Action: GrantLend, Conversation: "other"}); code(err) != CodeForbidden {
		t.Errorf("a borrower lends on: %v", err)
	}
	if _, err := r.do(31, GrantArgs{Action: GrantLend, Conversation: "kid2"}); err != nil {
		t.Fatal(err)
	}
	if err := r.see(41, "Notes"); code(err) != CodeNotAllowed {
		t.Errorf("the second loan ends the first: %v", err)
	}
	_, _ = r.do(31, GrantArgs{Action: GrantLend, Conversation: "kid"})
	if _, err := r.do(31, GrantArgs{Action: GrantReclaim}); err != nil {
		t.Fatal(err)
	}
	if err := r.see(41, "Notes"); code(err) != CodeNotAllowed {
		t.Errorf("reclaimed: %v", err)
	}
}

func TestAChildThatAsksForAnAppGetsNoDialog(t *testing.T) {
	r := granted(t)
	asked := len(r.user.Asked)
	_, err := r.b.Ask(context.Background(), Caller{PID: 41}, RequestArgs{App: "Notes"})
	if code(err) != CodeNotAllowed || len(r.user.Asked) != asked {
		t.Fatalf("%v", err)
	}
}

func TestTheGrantEnds(t *testing.T) {
	for name, end := range map[string]func(r *grantRig){
		"stop":                func(r *grantRig) { _ = r.b.Stop(Caller{}); _ = os.Remove(r.b.Paths.StopFile) },
		"run end or budget":   func(r *grantRig) { _, _ = r.do(20, GrantArgs{Action: GrantEnd}) },
		"the host is gone":    func(r *grantRig) { delete(r.procs, 20); r.b.Runs.Sweep() },
		"the host went quiet": func(r *grantRig) { r.now = r.now.Add(time.Hour); r.b.Runs.Sweep() },
	} {
		r := granted(t)
		end(r)
		// A stopped broker forgets the stop with its file; the grant is what must be gone.
		r.b.Runs.Sweep()
		if info := r.b.Runs.Info(Caller{PID: 31}); info != nil || r.awake != 0 {
			t.Errorf("%s: %+v awake %d", name, info, r.awake)
		}
	}
}

func TestRenewKeepsItAndAPendingGrantAllowsNothing(t *testing.T) {
	r := granted(t)
	for range 10 {
		r.now = r.now.Add(time.Minute)
		if _, err := r.do(20, GrantArgs{Action: GrantRenew}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.see(31, "Notes"); err != nil {
		t.Fatal(err)
	}
	p := rig(t)
	if _, err := p.do(10, request()); err != nil {
		t.Fatal(err)
	}
	_, _ = p.do(20, GrantArgs{Action: GrantEnroll, PID: 30, Role: RoleBoss, Conversation: "boss", Run: run1})
	if err := p.see(31, "Notes"); code(err) != CodeNotAllowed || p.awake != 0 {
		t.Fatalf("pending: %v", err)
	}
}

func TestTheVaultIsTypedWithinItsUsesAndNeverShown(t *testing.T) {
	r := granted(t)
	boss := Caller{PID: 31, Session: "b"}
	r.drv.Tree.Children = append(r.drv.Tree.Children,
		&Node{Ref: "x", Role: "textfield", Name: "Password", States: []string{"secure"}},
		&Node{Ref: "x", Role: "textfield", Name: "Verification code", States: []string{"secure"}})
	v, err := r.b.See(context.Background(), boss, SeeArgs{App: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	typeSecret := func(field, name string) error {
		res, err := r.b.Act(context.Background(), boss, ActArgs{Action: ActSetValue, Observation: v.Observation, Element: element(t, v, field), Secret: name})
		if err == nil {
			if strings.Contains(res.View.Elements, "hunter2") {
				t.Fatal("shown")
			}
			v = res.View
		}
		return err
	}
	if err := typeSecret("Verification code", "mail"); code(err) != CodeForbidden {
		t.Errorf("2FA field: %v", err)
	}
	if err := typeSecret("Password", "other"); code(err) != CodeForbidden {
		t.Errorf("unnamed secret: %v", err)
	}
	for i := range 3 {
		err := typeSecret("Password", "mail")
		if (i < 2) != (err == nil) {
			t.Errorf("use %d: %v", i+1, err)
		}
	}
	record, _ := os.ReadFile(r.b.Paths.Record)
	if strings.Contains(string(record), "hunter2") || !strings.Contains(string(record), `"skipped"`) {
		t.Errorf("record:\n%s", record)
	}
}

func TestAWaitingChildRaisesNoApprovalDialog(t *testing.T) {
	r := granted(t)
	r.b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{Name: "Notes", Access: AccessUse}}}, nil
	}
	child := Caller{PID: 41, Session: "c"}
	v, err := r.b.See(context.Background(), child, SeeArgs{App: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	asked := len(r.user.Asked)
	_, err = r.b.Act(context.Background(), child, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "Send")})
	if code(err) != CodeNotApproved || len(r.user.Asked) != asked {
		t.Fatalf("%v", err)
	}
}

func TestAProfileNamedCoderDoesNotHideTheHost(t *testing.T) {
	r := rig(t)
	h := r.procs[20]
	h.argv = []string{"monoagentcli", "--profile", "coder", "coder", "host", "run"}
	r.procs[20] = h
	if _, err := r.do(10, request()); err != nil {
		t.Fatal(err)
	}
}

func TestAProcessThatExitsDuringTheDialogGetsNoGrant(t *testing.T) {
	for _, gone := range []int{10, 20} {
		r := rig(t)
		r.user.During = func() { delete(r.procs, gone) }
		if _, err := r.do(10, request()); code(err) != CodeInvalid {
			t.Errorf("%d gone: %v", gone, err)
		}
	}
}
