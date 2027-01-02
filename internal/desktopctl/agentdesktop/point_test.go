package agentdesktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestAPointClickIsHeadlessAndWindowRelative(t *testing.T) {
	args, _, err := Args(desktopctl.Action{Kind: desktopctl.ActClick, AtPoint: true, WindowID: "w-1", Point: desktopctl.Point{X: 50.5, Y: 20}})
	want := []string{"mouse-click", "--window-id=w-1", "--window-xy=50.5,20"}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatal(args, err)
	}
}

func TestASegmentIsAHeadedDrag(t *testing.T) {
	args, _, err := Args(desktopctl.Action{Kind: desktopctl.ActDraw, Point: desktopctl.Point{X: -100, Y: 50}, To: desktopctl.Point{X: 1.25, Y: 2}})
	want := []string{"drag", "--headed", "--from-xy=-100,50", "--to-xy=1.25,2", "--duration=100", "--drop-delay=0"}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatal(args, err)
	}
}

func TestAStrokeFocusesItsWindowFirstAndDrawsNothingWhenItCannot(t *testing.T) {
	log := filepath.Join(t.TempDir(), "calls")
	d, _ := fakeBinary(t, `echo "$1" >> `+log+`
if [ "$1" = focus-window ]; then echo '{"ok":false,"error":{"code":"ACTION_FAILED","message":"no"}}'; exit 1; fi
echo '{"ok":true,"data":{}}'`)
	got, err := d.Act(context.Background(), desktopctl.Action{Kind: desktopctl.ActDraw, Focus: true, WindowID: "w-1"})
	calls, _ := os.ReadFile(log)
	if err == nil || !got.MayRepeat() || strings.Contains(string(calls), "drag") {
		t.Fatalf("%+v %v %q", got, err, calls)
	}
}

func TestSnapshotReadsTheBounds(t *testing.T) {
	log := filepath.Join(t.TempDir(), "args")
	d, _ := fakeBinary(t, `echo "$@" > `+log+`
echo '{"ok":true,"data":{"app":"N","window":{"id":"w1"},"tree":{"role":"window","bounds":{"x":1,"y":2,"width":3,"height":4}}}}'`)
	snap, err := d.Snapshot(context.Background(), desktopctl.SnapshotRequest{App: "N"})
	if err != nil || snap.Bounds == nil || *snap.Bounds != (desktopctl.Rect{X: 1, Y: 2, Width: 3, Height: 4}) {
		t.Fatal(snap, err)
	}
	if got, _ := os.ReadFile(log); !strings.Contains(string(got), "--include-bounds") {
		t.Fatal(string(got))
	}
}
