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
