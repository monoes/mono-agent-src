package vmbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Driver drives the VM's desktop. It only ever talks to the named container:
// when that fails the answer is an error, never another screen.
type Driver struct {
	Runner Runner
	Name   string
	// Dir is the state folder (take-over); StopFile is the user's stop switch.
	Dir, StopFile string
}

var _ desktopctl.Driver = (*Driver)(nil)

// openable maps the names "open" accepts to the image's programs.
var openable = map[string]string{"mousepad": "mousepad", "chromium": "vm-chromium", "thunar": "thunar"}

func unavailable(err error) error {
	return &desktopctl.DriverError{Code: "VM_UNAVAILABLE", Message: err.Error()}
}

func (d *Driver) query(ctx context.Context, into any, argv ...string) error {
	b, err := output(ctx, d.Runner, 4<<20, nil, execArgs(d.Name, false, argv...)...)
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	if err != nil {
		return unavailable(err)
	}
	return nil
}

// Apps implements desktopctl.Driver.
func (d *Driver) Apps(ctx context.Context) ([]desktopctl.App, error) {
	var apps []desktopctl.App
	if err := d.query(ctx, &apps, "vm-a11y", "apps"); err != nil {
		return nil, err
	}
	for i := range apps {
		apps[i].BundleID = "vm." + apps[i].Name
	}
	return apps, nil
}

// Snapshot implements desktopctl.Driver.
func (d *Driver) Snapshot(ctx context.Context, r desktopctl.SnapshotRequest) (*desktopctl.Snapshot, error) {
	var out struct {
		WindowID string           `json:"window_id"`
		Title    string           `json:"title"`
		Complete bool             `json:"complete"`
		Tree     *desktopctl.Node `json:"tree"`
	}
	argv := []string{"vm-a11y", "tree"}
	if r.WindowID != "" {
		argv = append(argv, "--window", r.WindowID)
	}
	if err := d.query(ctx, &out, append(argv, "--", r.App)...); err != nil {
		return nil, err
	}
	if out.Tree == nil {
		return nil, unavailable(errors.New("the app has no readable window"))
	}
	return &desktopctl.Snapshot{App: r.App, WindowID: out.WindowID, WindowTitle: out.Title, Complete: out.Complete, Tree: out.Tree}, nil
}

// Permissions implements desktopctl.Driver: a VM has no host grants.
func (d *Driver) Permissions(ctx context.Context) (desktopctl.Permissions, error) {
	if _, err := d.Apps(ctx); err != nil {
		return desktopctl.Permissions{Accessibility: "unknown", ScreenRecording: "unknown"}, err
	}
	return desktopctl.Permissions{Accessibility: "not_required", ScreenRecording: "not_required"}, nil
}

// RequestPermissions implements desktopctl.Driver.
func (d *Driver) RequestPermissions(context.Context) error { return nil }

// Screenshot implements desktopctl.Driver: the whole VM screen.
func (d *Driver) Screenshot(ctx context.Context, _ desktopctl.SnapshotRequest, path string) error {
	png, err := output(ctx, d.Runner, 20<<20, nil, execArgs(d.Name, false, "maim", "--hidecursor")...)
	if err == nil && !strings.HasPrefix(string(png), "\x89PNG\r\n\x1a\n") {
		err = errors.New("the VM sent no PNG")
	}
	if err != nil {
		return unavailable(err)
	}
	return os.WriteFile(path, png, 0o600)
}

var (
	refPattern = regexp.MustCompile(`^@(\d{1,5}),(\d{1,5})$`)
	keyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	keyNames   = map[string]string{"cmd": "ctrl", "command": "ctrl", "control": "ctrl", "option": "alt", "return": "Return",
		"enter": "Return", "esc": "Escape", "escape": "Escape", "tab": "Tab", "space": "space", "backspace": "BackSpace",
		"delete": "Delete", "up": "Up", "down": "Down", "left": "Left", "right": "Right", "home": "Home", "end": "End",
		"pageup": "Prior", "pagedown": "Next"}
	wheel = map[string]string{"up": "4", "down": "5", "left": "6", "right": "7"}
)

type guestStep struct {
	stdin string
	argv  []string
}

// steps turns an action into the guest commands, or says why it cannot.
func steps(a desktopctl.Action) ([]guestStep, error) {
	var at []string
	if a.Ref != "" {
		m := refPattern.FindStringSubmatch(a.Ref)
		if m == nil {
			return nil, errors.New("bad element reference")
		}
		at = []string{"xdotool", "mousemove", "--sync", m[1], m[2]}
	}
	point := func(more ...string) guestStep { return guestStep{argv: append(append([]string{}, at...), more...)} }
	key := func(k string) guestStep {
		return guestStep{argv: []string{"xdotool", "key", "--clearmodifiers", "--", k}}
	}
	if at == nil && a.Kind != desktopctl.ActPress && a.Kind != desktopctl.ActOpen {
		return nil, errors.New(a.Kind + " needs an element")
	}
	text := guestStep{stdin: a.Text, argv: []string{"xdotool", "type", "--clearmodifiers", "--file", "-"}}
	switch a.Kind {
	case desktopctl.ActClick:
		return []guestStep{point("click", "1")}, nil
	case desktopctl.ActType:
		return []guestStep{point("click", "1"), text}, nil
	case desktopctl.ActSetValue:
		return []guestStep{point("click", "1"), key("ctrl+a"), key("Delete"), text}, nil
	case desktopctl.ActPress:
		parts := strings.Split(a.Key, "+")
		for i, p := range parts {
			if !keyPattern.MatchString(p) {
				return nil, errors.New("bad key name")
			}
			if n, ok := keyNames[strings.ToLower(p)]; ok {
				parts[i] = n
			}
		}
		return []guestStep{key(strings.Join(parts, "+"))}, nil
	case desktopctl.ActScroll:
		button, ok := wheel[a.Direction]
		if !ok {
			return nil, errors.New("scroll needs a direction: up, down, left or right")
		}
		return []guestStep{point("click", "--repeat", strconv.Itoa(min(max(a.Amount, 1), 50)), button)}, nil
	case desktopctl.ActOpen:
		program, ok := openable[strings.ToLower(a.App)]
		if !ok {
			return nil, errors.New("the VM has no such application (mousepad, chromium, thunar)")
		}
		return []guestStep{{argv: []string{"vm-open", program}}}, nil
	}
	return nil, errors.New("the VM driver cannot " + a.Kind)
}

func notDone(code, msg string) (desktopctl.Delivery, error) {
	dl := desktopctl.Delivery{State: "not_delivered", Retry: "safe"}
	return dl, &desktopctl.DriverError{Code: code, Message: msg, Delivery: dl}
}

// Act implements desktopctl.Driver.
func (d *Driver) Act(ctx context.Context, a desktopctl.Action) (desktopctl.Delivery, error) {
	if d.StopFile != "" {
		if _, err := os.Lstat(d.StopFile); !errors.Is(err, os.ErrNotExist) {
			return notDone(desktopctl.CodeStopped, "desktop control is stopped; only the user resumes it")
		}
	}
	release, err := tryLock(takeLock(d.Dir))
	if err != nil {
		return notDone(desktopctl.CodeUserActive, "the user has taken over the VM")
	}
	release()
	list, err := steps(a)
	if err != nil {
		return notDone(desktopctl.CodeInvalid, err.Error())
	}
	for _, s := range list {
		c := Cmd{Args: execArgs(d.Name, s.stdin != "", s.argv...)}
		if s.stdin != "" {
			c.Stdin = strings.NewReader(s.stdin)
		}
		if err := d.Runner.Run(ctx, c); err != nil {
			dl := desktopctl.Delivery{State: "delivery_uncertain", Retry: "unsafe"}
			return dl, &desktopctl.DriverError{Code: "VM_FAILED", Message: "the VM command failed", Delivery: dl}
		}
	}
	return desktopctl.Delivery{State: "delivered_unverified", Retry: "unsafe"}, nil
}
