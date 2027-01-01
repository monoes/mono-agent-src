package vmbox

import (
	"context"
	"errors"
	"os"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Routed is the helper's driver for whatever VM is running in Dir, found anew
// for each call. With none it fails: it never reaches another screen.
type Routed struct {
	Dir, StopFile string
	// Runner replaces TrustedRunner in tests.
	Runner func() (Runner, error)
}

var _ desktopctl.Driver = Routed{}

// TrustedRunner is NewRunner for the helper, which holds macOS permissions that
// its child processes share: the program must be a plain file only root can
// change.
func TrustedRunner() (Runner, error) {
	r, err := NewRunner()
	if err != nil {
		return nil, err
	}
	if e, ok := r.(execRunner); ok {
		if fi, err := os.Lstat(e.bin); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o022 != 0 || !ownedByRoot(fi) {
			return nil, errors.New(e.bin + " is not a file that only root can change, so the helper will not run it")
		}
	}
	return r, nil
}

func (v Routed) driver() (*Driver, error) {
	s, err := Running(v.Dir)
	if err != nil {
		return nil, unavailable(err)
	}
	find := v.Runner
	if find == nil {
		find = TrustedRunner
	}
	r, err := find()
	if err != nil {
		return nil, unavailable(err)
	}
	return &Driver{Runner: r, Name: s.Name, Dir: v.Dir, StopFile: v.StopFile}, nil
}

// Permissions implements desktopctl.Driver.
func (v Routed) Permissions(ctx context.Context) (desktopctl.Permissions, error) {
	d, err := v.driver()
	if err != nil {
		return desktopctl.Permissions{Accessibility: "unknown", ScreenRecording: "unknown"}, err
	}
	return d.Permissions(ctx)
}

// RequestPermissions implements desktopctl.Driver: a VM has no grants.
func (v Routed) RequestPermissions(context.Context) error { return nil }

// Apps implements desktopctl.Driver.
func (v Routed) Apps(ctx context.Context) ([]desktopctl.App, error) {
	d, err := v.driver()
	if err != nil {
		return nil, err
	}
	return d.Apps(ctx)
}

// Snapshot implements desktopctl.Driver.
func (v Routed) Snapshot(ctx context.Context, r desktopctl.SnapshotRequest) (*desktopctl.Snapshot, error) {
	d, err := v.driver()
	if err != nil {
		return nil, err
	}
	return d.Snapshot(ctx, r)
}

// Screenshot implements desktopctl.Driver.
func (v Routed) Screenshot(ctx context.Context, r desktopctl.SnapshotRequest, path string) error {
	d, err := v.driver()
	if err != nil {
		return err
	}
	return d.Screenshot(ctx, r, path)
}

// Act implements desktopctl.Driver.
func (v Routed) Act(ctx context.Context, a desktopctl.Action) (desktopctl.Delivery, error) {
	d, err := v.driver()
	if err != nil {
		return notDone("VM_UNAVAILABLE", err.Error())
	}
	return d.Act(ctx, a)
}
