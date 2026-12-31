package desktopctl_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
)

func TestTheKeeperEnrolsRenewsAndEndsWithTheRun(t *testing.T) {
	r := rig(t)
	ctx := context.Background()
	running, failing := true, false
	k := &Keeper{PID: 20,
		Call: func(ctx context.Context, req Request) (Response, error) {
			req.Version = 1
			res := r.b.Handle(ctx, Caller{PID: 20, UID: os.Getuid()}, req)
			if res.Error != nil {
				return res, res.Error
			}
			return res, nil
		},
		Running: func(context.Context, GrantRun) (bool, error) {
			if failing {
				return false, errors.New("locked")
			}
			return running, nil
		}}
	info, err := r.do(10, request())
	if err != nil {
		t.Fatal(err)
	}
	k.Tick(ctx) // pending: nothing to check yet
	k.Started(ctx, RoleBoss, "boss", run1, 30)
	if _, err := r.do(10, GrantArgs{Action: GrantBind, ID: info.ID, Run: run1}); err != nil {
		t.Fatal(err)
	}
	k.Tick(ctx)
	if err := r.see(31, "Notes"); err != nil {
		t.Fatal(err)
	}
	failing = true
	r.now = r.now.Add(30 * time.Second)
	k.Tick(ctx)
	r.now = r.now.Add(3 * time.Minute)
	r.b.Runs.Sweep()
	if r.b.Runs.Info(Caller{}) != nil {
		t.Fatal("an unreadable run state must let the grant lapse")
	}

	info, _ = r.do(10, request())
	_, _ = r.do(10, GrantArgs{Action: GrantBind, ID: info.ID, Run: run1})
	running, failing = false, false // stopped, finished or out of budget
	k.Tick(ctx)
	if r.b.Runs.Info(Caller{}) != nil || r.awake != 0 {
		t.Fatal("the run ended and the grant did not")
	}
}
