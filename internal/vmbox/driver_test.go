package vmbox

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func newDriver(t *testing.T, on func([]string, io.Writer) error) (*Driver, *fake) {
	f := &fake{on: on}
	return &Driver{Runner: f, Name: "mono-vm-x", Dir: t.TempDir()}, f
}

func TestSnapshotAndApps(t *testing.T) {
	d, f := newDriver(t, func(a []string, out io.Writer) error {
		if a[3] == "apps" {
			_, _ = io.WriteString(out, `[{"name":"mousepad","pid":7}]`)
		} else {
			_, _ = io.WriteString(out, `{"window_id":"7:0","title":"T","tree":{"role":"window","children":[{"ref_id":"@10,20","role":"button","name":"Save"}]}}`)
		}
		return nil
	})
	apps, err := d.Apps(context.Background())
	if err != nil || apps[0].Name != "mousepad" || apps[0].BundleID != "vm.mousepad" {
		t.Fatal(apps, err)
	}
	const hostile = "mousepad; touch /x"
	s, err := d.Snapshot(context.Background(), desktopctl.SnapshotRequest{App: hostile})
	if err != nil || s.WindowID != "7:0" || s.Tree.Children[0].Ref != "@10,20" {
		t.Fatal(s, err)
	}
	last := f.calls[len(f.calls)-1]
	if strings.Join(last[:4], "|") != "exec|mono-vm-x|vm-a11y|tree" || last[len(last)-1] != hostile {
		t.Fatalf("argv: %q", last)
	}
}

func TestActions(t *testing.T) {
	ctx := context.Background()
	d, f := newDriver(t, nil)
	got, err := d.Act(ctx, desktopctl.Action{Kind: desktopctl.ActType, Ref: "@10,20", Text: "$(reboot)"})
	if err != nil || got.State != "delivered_unverified" || got.MayRepeat() {
		t.Fatal(got, err)
	}
	f.index(t, "exec mono-vm-x xdotool mousemove --sync 10 20 click 1")
	i := f.index(t, "exec --interactive mono-vm-x xdotool type")
	if f.stdin[i] != "$(reboot)" || has(f.lines(), "reboot") {
		t.Fatal("text must go on stdin only")
	}
	if _, err := d.Act(ctx, desktopctl.Action{Kind: desktopctl.ActPress, Key: "cmd+shift+return"}); err != nil {
		t.Fatal(err)
	}
	f.index(t, "exec mono-vm-x xdotool key --clearmodifiers -- ctrl+shift+Return")
	for _, bad := range []desktopctl.Action{
		{Kind: desktopctl.ActClick, Ref: "1;2"},
		{Kind: desktopctl.ActPress, Key: "a b"},
		{Kind: desktopctl.ActOpen, App: "bash"},
		{Kind: desktopctl.ActSelect, Ref: "@1,2"},
	} {
		n := len(f.calls)
		got, err := d.Act(ctx, bad)
		if err == nil || !got.MayRepeat() || len(f.calls) != n {
			t.Errorf("%+v: %+v %v", bad, got, err)
		}
	}
}

func TestAFailureIsNeverRepeatable(t *testing.T) {
	d, _ := newDriver(t, func([]string, io.Writer) error { return errBoom })
	got, err := d.Act(context.Background(), desktopctl.Action{Kind: desktopctl.ActClick, Ref: "@1,2"})
	var de *desktopctl.DriverError
	if !errors.As(err, &de) || got.MayRepeat() || got.State != "delivery_uncertain" {
		t.Fatal(got, err)
	}
}

func TestStopAndTakeOverBlockActions(t *testing.T) {
	d, f := newDriver(t, nil)
	release, err := TakeOver(d.Dir)
	if err != nil {
		t.Fatal(err)
	}
	click := desktopctl.Action{Kind: desktopctl.ActClick, Ref: "@1,2"}
	if _, err := d.Act(context.Background(), click); err == nil || len(f.calls) != 0 {
		t.Fatal("acted during take-over")
	}
	release()
	d.StopFile = filepath.Join(d.Dir, "stopped")
	if err := os.WriteFile(d.StopFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Act(context.Background(), click); err == nil || len(f.calls) != 0 {
		t.Fatal("acted while stopped")
	}
}

func TestScreenshotMustBeAPNG(t *testing.T) {
	png := "\x89PNG\r\n\x1a\nrest"
	d, _ := newDriver(t, func(_ []string, out io.Writer) error { _, _ = io.WriteString(out, png); return nil })
	path := filepath.Join(t.TempDir(), "s.png")
	if err := d.Screenshot(context.Background(), desktopctl.SnapshotRequest{}, path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != png {
		t.Fatal(b)
	}
	png = "nonsense"
	if err := d.Screenshot(context.Background(), desktopctl.SnapshotRequest{}, path+"2"); err == nil {
		t.Fatal("want an error")
	}
}
