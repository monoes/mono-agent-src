package doomsday

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

type fakeDesk struct {
	calls []string
	deny  bool
	bound desktopctl.GrantRun
}

func (f *fakeDesk) Check(context.Context, desktopctl.Launch) (desktopctl.LaunchInfo, error) {
	f.calls = append(f.calls, "check")
	return desktopctl.LaunchInfo{}, nil
}
func (f *fakeDesk) Grant(context.Context, desktopctl.Launch) (string, error) {
	f.calls = append(f.calls, "grant")
	if f.deny {
		return "", errors.New("denied")
	}
	return "g1", nil
}
func (f *fakeDesk) Bind(_ context.Context, _ string, run desktopctl.GrantRun) error {
	f.calls, f.bound = append(f.calls, "bind"), run
	return nil
}
func (f *fakeDesk) End(context.Context) error { f.calls = append(f.calls, "end"); return nil }

type activeEngine struct{ Off }

func (activeEngine) Status(context.Context) (Status, error) {
	return Status{Active: true, CharterID: "c1", Generation: 3}, nil
}

func deskCmd() (*cobra.Command, *bytes.Buffer) {
	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetErr(&out)
	c.SetContext(context.Background())
	return c, &out
}

func TestTheGrantIsBoundToTheStartedRunAndEndedOtherwise(t *testing.T) {
	ch := Charter{Goal: "g", Lines: []Line{LineSecrets}, Limits: Limits{BudgetMicro: 5e6}}
	for name, tc := range map[string]struct {
		deny     bool
		startErr error
		want     []string
	}{
		"started": {want: []string{"check", "grant", "bind"}},
		"failed":  {startErr: errors.New("boom"), want: []string{"check", "grant", "end"}},
		"denied":  {deny: true, want: []string{"check", "grant"}},
	} {
		f := &fakeDesk{deny: tc.deny}
		d := Deps{Desktop: f}
		cmd, _ := deskCmd()
		p, err := d.desktopCheck(cmd, desktopFlags{on: true, secrets: []string{"mail"}, uses: 2}, "p", ch)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.ask(cmd, p); (err != nil) != tc.deny {
			t.Fatalf("%s: %v", name, err)
		}
		if !tc.deny {
			d.settle(cmd, activeEngine{}, p, tc.startErr)
		}
		if !slices.Equal(f.calls, tc.want) {
			t.Errorf("%s: %v", name, f.calls)
		}
		if name == "started" && f.bound != (desktopctl.GrantRun{Profile: "p", Charter: "c1", Generation: 3}) {
			t.Errorf("bound %+v", f.bound)
		}
	}
}

func TestDesktopFlagsNeedTheSwitchAndTheSecretsLine(t *testing.T) {
	d := Deps{Desktop: &fakeDesk{}}
	cmd, _ := deskCmd()
	for name, f := range map[string]desktopFlags{
		"secret without --desktop": {secrets: []string{"x"}, uses: 1},
		"line not lifted":          {on: true, secrets: []string{"x"}, uses: 1},
	} {
		if _, err := d.desktopCheck(cmd, f, "p", Charter{}); err == nil {
			t.Error(name)
		}
	}
	if p, err := d.desktopCheck(cmd, desktopFlags{}, "p", Charter{}); p != nil || err != nil {
		t.Error("no --desktop asks nothing")
	}
}

func TestAnAgentCannotReachTheGrantThroughRunOrStart(t *testing.T) {
	f := &fakeDesk{}
	d := Deps{Desktop: f, OperatorRefusal: func() string { return "an agent is running this command" }}
	for _, args := range [][]string{{"run", "goal", "--desktop", "--no-ceiling"}, {"start", "--charter", "-", "--desktop"}} {
		cmd := NewCommand(d)
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader("{}"))
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "only the user") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("%v", f.calls)
	}
}
