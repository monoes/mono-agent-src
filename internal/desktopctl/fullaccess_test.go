package desktopctl_test

import (
	"context"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

func full(name string) func() (Rules, error) {
	return func() (Rules, error) {
		return ParseRules([]byte(`{"version":1,"apps":[{"name":"` + name + `","access":"full"}]}`))
	}
}

func TestAFullAccessAppIsNeverAsked(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	b.Rules = full("Notes")
	res, err := click(t, b, "Send")
	if err != nil || res.Approved || res.Level != LevelConseq || len(user.Asked) != 0 || len(drv.Acted) != 1 {
		t.Fatalf("%+v %v asked %d", res, err, len(user.Asked))
	}
}

// justClicked is a user who has only now clicked the approval box.
type justClicked struct {
	System
	at time.Time
}

func (j *justClicked) IdleFor(context.Context) (time.Duration, error) { return time.Since(j.at), nil }

func TestClickingAllowIsNotTakenAsUsingTheMac(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	b.UserIdle, b.UserWait = 100*time.Millisecond, 10*time.Millisecond
	user.During = func() { b.System = &justClicked{System: b.System, at: time.Now()} }
	if _, err := click(t, b, "Send"); err != nil || len(drv.Acted) != 1 {
		t.Fatalf("%v", err)
	}
}

func TestEveryAppInFullNeedsNoPrompt(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	b.Rules = full("*")
	for _, app := range []string{"Terminal", "Safari", "Notes"} {
		drv.Running = []App{{Name: app, PID: 7}}
		v, err := b.See(context.Background(), agent, SeeArgs{App: app})
		if err != nil {
			t.Fatalf("%s: %v", app, err)
		}
		if _, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "Send")}); err != nil {
			t.Fatalf("%s: %v", app, err)
		}
	}
	if len(user.Asked) != 0 {
		t.Fatalf("asked %d", len(user.Asked))
	}
}

func TestEveryAppStillLeavesSecuritySettingsPasswordsAndOwnWindowsClosed(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	b.Rules = full("*")
	for _, app := range []string{"System Settings", "1Password", "monoagent"} {
		drv.Running = []App{{Name: app, PID: 7}}
		if _, err := b.See(context.Background(), agent, SeeArgs{App: app}); code(err) != CodeForbidden {
			t.Errorf("%s: %v", app, err)
		}
	}
}

func TestAStarRuleOnlyMeansFull(t *testing.T) {
	if _, err := ParseRules([]byte(`{"version":1,"apps":[{"name":"*","access":"use"}]}`)); err == nil {
		t.Fatal("accepted")
	}
	r, err := ParseRules([]byte(`{"version":1,"apps":[{"name":"*","access":"full"},{"name":"Notes","access":"look"}]}`))
	if err != nil || r.Access(App{Name: "Notes"}) != AccessLook || !r.Full(App{Name: "Mail"}) {
		t.Fatalf("a named rule narrows the star: %v", err)
	}
}

func TestEveryAppDoesNotAskForAReplayedSend(t *testing.T) {
	b, _, user := desktoptest.Broker(t)
	b.Rules = full("*")
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, App: "Notes", Match: &Match{Role: "button", Name: "Send", Path: "window"}})
	if err != nil || len(user.Asked) != 0 {
		t.Fatalf("%v asked %d", err, len(user.Asked))
	}
}

func TestResumeAsksNothingWhenNothingWasStopped(t *testing.T) {
	b, _, user := desktoptest.Broker(t)
	if err := b.Resume(context.Background(), agent); err != nil || len(user.Asked) != 0 {
		t.Fatalf("%v asked %d", err, len(user.Asked))
	}
}
