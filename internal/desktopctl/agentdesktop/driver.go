// Package agentdesktop runs the pinned agent-desktop binary as the desktop
// driver. The digest of the binary (and of its macOS helper) is checked before
// every spawn, and its ref store lives in a private directory made fresh for
// this process: nothing on disk from before is believed.
package agentdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Driver implements desktopctl.Driver.
type Driver struct {
	dir   string // holds the binaries
	files map[string]string
	state string
	home  string
}

var _ desktopctl.Driver = (*Driver)(nil)

// New uses the binaries in dir, expecting the digests in files, with a fresh
// state directory under stateRoot.
func New(dir string, files map[string]string, stateRoot, home string) (*Driver, error) {
	if len(files) == 0 {
		return nil, errors.New("no pinned driver for this platform")
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		return nil, err
	}
	state, err := os.MkdirTemp(stateRoot, "run-")
	if err != nil {
		return nil, err
	}
	return &Driver{dir: dir, files: files, state: state, home: home}, nil
}

// Verify compares every pinned file in dir with its digest.
func Verify(dir string, files map[string]string) error {
	for name, want := range files {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("driver file: %w", err)
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			return fmt.Errorf("driver file %s does not match the pinned version %s; it is not run", name, Version)
		}
	}
	return nil
}

type envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code        string              `json:"code"`
		Message     string              `json:"message"`
		Suggestion  string              `json:"suggestion"`
		Disposition desktopctl.Delivery `json:"disposition"`
	} `json:"error"`
}

const maxOutput = 16 << 20

type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if c.Len()+len(p) > maxOutput {
		return 0, errors.New("driver output is too large")
	}
	return c.Buffer.Write(p)
}

func (d *Driver) run(ctx context.Context, stdin string, args ...string) (json.RawMessage, error) {
	if err := Verify(d.dir, d.files); err != nil {
		return nil, &desktopctl.DriverError{Code: "DRIVER_MISMATCH", Message: err.Error(),
			Delivery: desktopctl.Delivery{State: "not_delivered", Retry: "unsafe"}}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(d.dir, exeName), args...)
	cmd.Env = driverEnv(ctx, d.home, d.state)
	cmd.Dir = d.state
	cmd.WaitDelay = 2 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out capped
	cmd.Stdout = &out
	runErr := cmd.Run()
	var e envelope
	if err := json.Unmarshal(out.Bytes(), &e); err != nil {
		// Nothing says what happened.
		return nil, &desktopctl.DriverError{Code: "NO_ANSWER", Message: fmt.Sprintf("the driver gave no answer (%v)", runErr),
			Delivery: desktopctl.Delivery{State: "unknown", Retry: "unknown"}}
	}
	if !e.OK {
		de := &desktopctl.DriverError{Code: "UNKNOWN", Delivery: desktopctl.Delivery{State: "unknown", Retry: "unknown"}}
		if e.Error != nil {
			de.Code, de.Message, de.Suggestion, de.Delivery = e.Error.Code, e.Error.Message, e.Error.Suggestion, e.Error.Disposition
		}
		return nil, de
	}
	return e.Data, nil
}

func (d *Driver) into(ctx context.Context, v any, args ...string) error {
	data, err := d.run(ctx, "", args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

type permState struct {
	State string `json:"state"`
}

// Permissions implements desktopctl.Driver.
func (d *Driver) Permissions(ctx context.Context) (desktopctl.Permissions, error) {
	var p struct {
		Accessibility   permState `json:"accessibility"`
		ScreenRecording permState `json:"screen_recording"`
	}
	err := d.into(ctx, &p, "permissions")
	return desktopctl.Permissions{Accessibility: p.Accessibility.State, ScreenRecording: p.ScreenRecording.State}, err
}

// RequestPermissions implements desktopctl.Driver.
func (d *Driver) RequestPermissions(ctx context.Context) error {
	_, err := d.run(ctx, "", "permissions", "--request")
	return err
}

// Apps implements desktopctl.Driver.
func (d *Driver) Apps(ctx context.Context) ([]desktopctl.App, error) {
	var out struct {
		Apps []desktopctl.App `json:"apps"`
	}
	err := d.into(ctx, &out, "list-apps")
	return out.Apps, err
}

func target(r desktopctl.SnapshotRequest) []string {
	args := []string{"--app=" + r.App}
	if r.WindowID != "" {
		args = append(args, "--window-id="+r.WindowID)
	}
	return args
}

// Snapshot implements desktopctl.Driver.
func (d *Driver) Snapshot(ctx context.Context, r desktopctl.SnapshotRequest) (*desktopctl.Snapshot, error) {
	var out struct {
		App      string           `json:"app"`
		Complete bool             `json:"complete"`
		Tree     *desktopctl.Node `json:"tree"`
		Window   struct {
			ID     string           `json:"id"`
			Title  string           `json:"title"`
			Bounds *desktopctl.Rect `json:"bounds"`
		} `json:"window"`
	}
	if err := d.into(ctx, &out, append([]string{"snapshot", "--max-depth=40", "--include-bounds"}, target(r)...)...); err != nil {
		return nil, err
	}
	if out.Tree == nil {
		return nil, errors.New("the driver returned no tree")
	}
	bounds := out.Window.Bounds
	if bounds == nil {
		bounds = out.Tree.Bounds // the window is the root
	}
	return &desktopctl.Snapshot{App: out.App, WindowID: out.Window.ID, WindowTitle: out.Window.Title, Complete: out.Complete, Tree: out.Tree, Bounds: bounds}, nil
}

// Screenshot implements desktopctl.Driver.
func (d *Driver) Screenshot(ctx context.Context, r desktopctl.SnapshotRequest, path string) error {
	_, err := d.run(ctx, "", append(append([]string{"screenshot"}, target(r)...), path)...)
	return err
}

// Args is the driver command line of an action, and what goes on stdin: typed
// text never appears in the process list. Only a drawing is --headed.
func Args(a desktopctl.Action) (args []string, stdin string, err error) {
	if args, ok := pointArgs(a); ok {
		return args, "", nil
	}
	switch a.Kind {
	case desktopctl.ActClick:
		return []string{"click", a.Ref}, "", nil
	case desktopctl.ActType, desktopctl.ActSetValue:
		if a.Text == "" {
			return []string{a.Kind, a.Ref, ""}, "", nil
		}
		return []string{a.Kind, a.Ref, "--stdin"}, a.Text, nil
	case desktopctl.ActSelect:
		return []string{"select", a.Ref, "--", a.Text}, "", nil
	case desktopctl.ActScroll:
		dir, n := a.Direction, a.Amount
		if dir == "" {
			dir = "down"
		}
		if n <= 0 {
			n = 3
		}
		return []string{"scroll", a.Ref, "--direction=" + dir, "--amount=" + strconv.Itoa(min(n, 50))}, "", nil
	case desktopctl.ActPress:
		args = []string{"press"}
		if a.WindowID != "" {
			args = append(args, "--window-id="+a.WindowID)
		}
		return append(args, "--", a.Key), "", nil
	case desktopctl.ActOpen:
		return []string{"launch", "--app=" + a.App}, "", nil
	}
	return nil, "", fmt.Errorf("unknown action %q", a.Kind)
}

// needsFocus says the driver refused a key because the window is in the background.
func needsFocus(err error) bool {
	var de *desktopctl.DriverError
	return errors.As(err, &de) && de.Delivery.State == "not_delivered" && strings.Contains(de.Message, "does not hold keyboard focus")
}

// Act implements desktopctl.Driver.
func (d *Driver) Act(ctx context.Context, a desktopctl.Action) (desktopctl.Delivery, error) {
	args, stdin, err := Args(a)
	if err != nil {
		return desktopctl.Delivery{State: "not_delivered", Retry: "safe"}, err
	}
	if a.Kind == desktopctl.ActDraw && a.Focus {
		// A drag goes to whatever is on top, so the window must be.
		if _, err := d.run(ctx, "", "focus-window", "--window-id="+a.WindowID); err != nil {
			return desktopctl.Delivery{State: "not_delivered", Retry: "safe"},
				&desktopctl.DriverError{Code: "NOT_FRONT", Message: "the window could not be brought forward: " + err.Error(),
					Delivery: desktopctl.Delivery{State: "not_delivered", Retry: "safe"}}
		}
	}
	data, err := d.run(ctx, stdin, args...)
	if a.Kind == desktopctl.ActPress && a.WindowID != "" && needsFocus(err) {
		// Nothing was sent, so bringing the window forward and pressing again is safe.
		if _, ferr := d.run(ctx, "", "focus-window", "--window-id="+a.WindowID); ferr == nil {
			data, err = d.run(ctx, stdin, args...)
		}
	}
	if err != nil {
		var de *desktopctl.DriverError
		if errors.As(err, &de) {
			return de.Delivery, err
		}
		return desktopctl.Delivery{State: "unknown", Retry: "unknown"}, err
	}
	var out struct {
		Disposition desktopctl.Delivery `json:"disposition"`
	}
	_ = json.Unmarshal(data, &out)
	if out.Disposition.State == "" {
		out.Disposition = desktopctl.Delivery{State: "delivered_unverified", Retry: "unsafe"}
	}
	return out.Disposition, nil
}
