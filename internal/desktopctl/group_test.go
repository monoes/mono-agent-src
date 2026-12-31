package desktopctl_test

import (
	"context"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

// fakeProcs is a process table: child to parent; a pid in neither is gone.
type fakeProcs struct {
	parent map[int]int
	dead   map[int]bool
}

func (f *fakeProcs) Ancestors(pid int) (out []int) {
	for ; pid > 1; pid = f.parent[pid] {
		out = append(out, pid)
	}
	return out
}

func (f *fakeProcs) Stamp(pid int) string {
	if f.dead[pid] {
		return ""
	}
	return "start:1"
}

// Two missions (roots 100 and 200), a worker under each.
func missions(t *testing.T) (*Broker, *desktoptest.Driver, *fakeProcs) {
	b, drv, _ := desktoptest.Broker(t)
	procs := &fakeProcs{parent: map[int]int{101: 100, 201: 200, 102: 101}, dead: map[int]bool{}}
	b.Procs = procs
	return b, drv, procs
}

func in(pid int, session string) Caller { return Caller{PID: pid, Session: session} }

func bind(t *testing.T, b *Broker, pid int, group string, apps ...string) {
	t.Helper()
	if err := b.Restrict(in(pid, "root"), RestrictArgs{Group: group, Apps: apps}); err != nil {
		t.Fatal(err)
	}
}

func clickAs(t *testing.T, b *Broker, c Caller) error {
	t.Helper()
	v, err := b.See(context.Background(), c, SeeArgs{App: "Notes"})
	if err != nil {
		return err
	}
	_, err = b.Act(context.Background(), c, ActArgs{Action: ActClick, Observation: v.Observation, Element: element(t, v, "New Note")})
	return err
}

func TestAWorkerCannotLeaveItsMissionsAppList(t *testing.T) {
	b, _, _ := missions(t)
	bind(t, b, 100, "m1", "Mail")
	bind(t, b, 200, "m2", "Notes")
	if err := clickAs(t, b, in(102, "a-made-up-session")); code(err) != CodeForbidden && code(err) != CodeNotAllowed {
		t.Fatalf("an unlisted app: %v", err)
	}
	// a nested bind only narrows, and cannot change the mission
	bind(t, b, 101, "m2", "Notes", "Mail")
	if err := clickAs(t, b, in(101, "w")); err == nil {
		t.Fatal("a worker widened its mission")
	}
	bind(t, b, 100, "m1", "Notes", "Mail")
	if err := clickAs(t, b, in(101, "w")); err == nil {
		t.Fatal("a root widened its own list")
	}
}

func TestAMissionWithNoAppsHasNoDesktop(t *testing.T) {
	b, _, _ := missions(t)
	bind(t, b, 100, "m1")
	if err := clickAs(t, b, in(101, "w")); err == nil {
		t.Fatal("acted")
	}
	if err := clickAs(t, b, in(999, "outside")); err != nil {
		t.Fatalf("others are not held: %v", err)
	}
}

func TestOneMissionHoldsTheDesktopUntilItsProcessesEnd(t *testing.T) {
	b, drv, procs := missions(t)
	bind(t, b, 100, "m1", "Notes")
	bind(t, b, 200, "m2", "Notes")
	if err := clickAs(t, b, in(101, "w1")); err != nil {
		t.Fatal(err)
	}
	if err := clickAs(t, b, in(102, "w2")); err != nil {
		t.Fatalf("workers of one mission share the lease: %v", err)
	}
	for _, other := range []Caller{in(201, "x"), in(999, "s-outside")} {
		if err := clickAs(t, b, other); code(err) != CodeBusy {
			t.Fatalf("%v: %v", other, err)
		}
	}
	if st := b.Status(context.Background(), in(999, "")); st.Holder != "mission:m1" {
		t.Fatalf("holder %q", st.Holder)
	}
	procs.dead[100] = true
	if err := clickAs(t, b, in(201, "x")); err != nil {
		t.Fatalf("a finished mission frees the desktop: %v", err)
	}
	if len(drv.Acted) != 3 {
		t.Fatal(drv.Acted)
	}
}

func TestAnUnidentifiedCallerCannotBeBound(t *testing.T) {
	b, _, procs := missions(t)
	procs.dead[100] = true
	if err := b.Restrict(in(100, "r"), RestrictArgs{Group: "m1"}); err == nil {
		t.Fatal("bound a process that cannot be read")
	}
}
