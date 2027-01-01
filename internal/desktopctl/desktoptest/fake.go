// Package desktoptest is a desktop with no screen: a fake driver, user and
// machine for tests.
package desktoptest

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Driver is a scripted desktopctl.Driver.
type Driver struct {
	mu      sync.Mutex
	Running []desktopctl.App
	Window  string
	Title   string
	Tree    *desktopctl.Node
	Acted   []desktopctl.Action
	// OnAct changes the screen; its error and delivery are returned.
	OnAct func(d *Driver, a desktopctl.Action) (desktopctl.Delivery, error)
}

// Apps implements desktopctl.Driver.
func (d *Driver) Apps(context.Context) ([]desktopctl.App, error) { return d.Running, nil }

// Permissions implements desktopctl.Driver.
func (d *Driver) Permissions(context.Context) (desktopctl.Permissions, error) {
	return desktopctl.Permissions{Accessibility: "granted", ScreenRecording: "denied"}, nil
}

// RequestPermissions implements desktopctl.Driver.
func (d *Driver) RequestPermissions(context.Context) error { return nil }

// Snapshot implements desktopctl.Driver: a fresh copy with fresh refs, as the
// real driver's change between snapshots.
func (d *Driver) Snapshot(_ context.Context, r desktopctl.SnapshotRequest) (*desktopctl.Snapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Tree == nil {
		return nil, errors.New("no window")
	}
	n := 0
	var copyNode func(*desktopctl.Node) *desktopctl.Node
	copyNode = func(in *desktopctl.Node) *desktopctl.Node {
		out := *in
		if out.Ref != "" {
			n++
			out.Ref = "@" + strconv.Itoa(len(d.Acted)) + ":" + strconv.Itoa(n)
		}
		out.Children = nil
		for _, c := range in.Children {
			out.Children = append(out.Children, copyNode(c))
		}
		return &out
	}
	return &desktopctl.Snapshot{App: r.App, WindowID: d.Window, WindowTitle: d.Title, Complete: true, Tree: copyNode(d.Tree)}, nil
}

// Screenshot implements desktopctl.Driver.
func (d *Driver) Screenshot(_ context.Context, _ desktopctl.SnapshotRequest, path string) error {
	return os.WriteFile(path, []byte("\x89PNG\r\n\x1a\nfake"), 0o600)
}

// Act implements desktopctl.Driver.
func (d *Driver) Act(_ context.Context, a desktopctl.Action) (desktopctl.Delivery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Acted = append(d.Acted, a)
	if d.OnAct != nil {
		return d.OnAct(d, a)
	}
	return desktopctl.Delivery{State: "delivered_verified", Retry: "unsafe"}, nil
}

// User answers dialogs with Yes, after running During.
type User struct {
	Yes    bool
	Asked  []desktopctl.Prompt
	During func()
}

// Ask implements desktopctl.Asker.
func (u *User) Ask(_ context.Context, p desktopctl.Prompt) (bool, error) {
	u.Asked = append(u.Asked, p)
	if u.During != nil {
		u.During()
	}
	return u.Yes, nil
}

// Machine is an unlocked Mac whose user has been idle for Idle.
type Machine struct {
	Idle   time.Duration
	Locked bool
}

// IdleFor implements desktopctl.System.
func (m *Machine) IdleFor(context.Context) (time.Duration, error) { return m.Idle, nil }

// ScreenLocked implements desktopctl.System.
func (m *Machine) ScreenLocked(context.Context) (bool, error) { return m.Locked, nil }

// Ref builds an actionable node.
func Ref(role, name string, children ...*desktopctl.Node) *desktopctl.Node {
	return &desktopctl.Node{Ref: "x", Role: role, Name: name, Children: children}
}

// Notes is the app of the tests.
var Notes = desktopctl.App{Name: "Notes", PID: 10, BundleID: "com.apple.Notes"}

// Broker builds a broker over fakes, with Notes listed for use by rule.
func Broker(t testing.TB) (*desktopctl.Broker, *Driver, *User) {
	t.Helper()
	dir := t.TempDir()
	paths := desktopctl.PathsUnder(dir)
	rec, err := desktopctl.OpenRecord(paths.Record)
	if err != nil {
		t.Fatal(err)
	}
	drv := &Driver{Running: []desktopctl.App{Notes}, Window: "w1", Title: "Notes",
		Tree: &desktopctl.Node{Role: "window", Name: "Notes", Children: []*desktopctl.Node{
			Ref("button", "New Note"), Ref("button", "Send"), Ref("textfield", "Body"),
		}}}
	user := &User{Yes: true}
	b := &desktopctl.Broker{
		Driver: drv, Asker: user, System: &Machine{Idle: time.Hour}, Record: rec, Paths: paths,
		Rules: func() (desktopctl.Rules, error) {
			return desktopctl.Rules{Version: 1, Apps: []desktopctl.AppRule{{Name: "Notes", Access: desktopctl.AccessUse}}}, nil
		},
		Settle: time.Millisecond, UserWait: 20 * time.Millisecond,
	}
	return b, drv, user
}
