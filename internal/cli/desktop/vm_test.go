package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/vmbox"
)

type recorder struct{ calls []string }

func (r *recorder) Run(_ context.Context, c vmbox.Cmd) error {
	r.calls = append(r.calls, strings.Join(c.Args, " "))
	if c.Args[0] == "list" || c.Args[0] == "network" {
		_, _ = io.WriteString(c.Stdout, "[]")
	}
	return nil
}

func runVM(d Deps, args ...string) (string, error) {
	cmd := NewCommand(d)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(append([]string{"vm"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestVMNetworkAndTakeOverNeedTheUser(t *testing.T) {
	r := &recorder{}
	refused := errors.New("operator only")
	d := Deps{VMDir: t.TempDir(), VM: func() (vmbox.Runner, error) { return r, nil },
		RequireOperator: func(string) error { return refused }}
	for _, args := range [][]string{{"up", "--allow", "example.com"}, {"take"}} {
		if _, err := runVM(d, args...); !errors.Is(err, refused) {
			t.Errorf("%v: %v", args, err)
		}
	}
	d.RequireOperator = nil
	if _, err := runVM(d, "up", "--allow", "example.com"); err == nil {
		t.Error("no gate must refuse")
	}
	if len(r.calls) != 0 {
		t.Fatal(r.calls)
	}
}

func TestVMWithoutOneRunningDoesNothing(t *testing.T) {
	r := &recorder{}
	d := Deps{VMDir: t.TempDir(), VM: func() (vmbox.Runner, error) { return r, nil }}
	for _, args := range [][]string{{"watch"}, {"patch", "p"}, {"copy-in", "."}} {
		if _, err := runVM(d, args...); err == nil || !strings.Contains(err.Error(), "no desktop VM is running") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if len(r.calls) != 0 {
		t.Fatal(r.calls)
	}
}

func TestVMMissingContainerPrintsTheSteps(t *testing.T) {
	d := Deps{VMDir: t.TempDir(), VM: func() (vmbox.Runner, error) { return nil, errors.New(vmbox.InstallSteps) }}
	for _, args := range [][]string{{"build"}, {"up"}, {"down"}} {
		if _, err := runVM(d, args...); err == nil || !strings.Contains(err.Error(), "container system start") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// apps, see and act of the VM ask the helper, and with no VM it fails: it never
// uses the desktop instead.
func TestVMActionsGoThroughTheHelperAndNeverFallBack(t *testing.T) {
	d := served(t, func(b *desktopctl.Broker) {
		b.DriverFor = func(c desktopctl.Caller) desktopctl.Driver {
			if c.VM {
				return vmbox.Routed{Dir: t.TempDir()}
			}
			return b.Driver
		}
	})
	for _, args := range [][]string{{"apps"}, {"see", "Notes"}, {"act", "open", "--app", "Notes"}, {"request", "Notes"}} {
		if out, err := runVM(d, args...); err == nil || strings.Contains(out, "New Note") {
			t.Errorf("%v: %s %v", args, out, err)
		}
	}
	if _, err := runVM(d, "see", "Notes"); err == nil || !strings.Contains(err.Error(), "no desktop VM is running") {
		t.Error(err)
	}
}
