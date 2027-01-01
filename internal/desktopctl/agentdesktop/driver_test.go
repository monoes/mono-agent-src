package agentdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// fakeBinary is a shell script standing in for agent-desktop.
func fakeBinary(t *testing.T, script string) (*Driver, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir := t.TempDir()
	body := "#!/bin/sh\n" + script
	if err := os.WriteFile(filepath.Join(dir, "agent-desktop"), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256([]byte(body))
	d, err := New(dir, map[string]string{"agent-desktop": hex.EncodeToString(s[:])}, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d, dir
}

func TestSnapshotParsesTheEnvelope(t *testing.T) {
	d, _ := fakeBinary(t, `echo '{"ok":true,"data":{"app":"Notes","complete":true,"window":{"id":"w1","title":"T"},"tree":{"role":"window","children":[{"ref_id":"@s1:e1","role":"button","name":"New","states":["disabled"]}]}}}'`)
	snap, err := d.Snapshot(context.Background(), desktopctl.SnapshotRequest{App: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	child := snap.Tree.Children[0]
	if snap.WindowID != "w1" || child.Ref != "@s1:e1" || !child.HasState("disabled") {
		t.Fatalf("%+v %+v", snap, child)
	}
}

func TestErrorKeepsTheDisposition(t *testing.T) {
	d, _ := fakeBinary(t, `echo '{"ok":false,"error":{"code":"ACTION_FAILED","message":"covered","disposition":{"delivery":"not_delivered","retry":"safe"}}}'; exit 1`)
	got, err := d.Act(context.Background(), desktopctl.Action{Kind: desktopctl.ActClick, Ref: "r"})
	var de *desktopctl.DriverError
	if !errors.As(err, &de) || !got.MayRepeat() {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAChangedBinaryIsNotRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	d, dir := fakeBinary(t, "true")
	if err := os.WriteFile(filepath.Join(dir, "agent-desktop"), []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apps(context.Background()); err == nil {
		t.Fatal("want a mismatch error")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the swapped binary ran")
	}
}

func TestTextGoesOnStdin(t *testing.T) {
	args, stdin, err := Args(desktopctl.Action{Kind: desktopctl.ActType, Ref: "r", Text: "hello"})
	if err != nil || stdin != "hello" || !reflect.DeepEqual(args, []string{"type", "r", "--stdin"}) {
		t.Fatal(args, stdin, err)
	}
}

func TestPinsAreDigests(t *testing.T) {
	for platform, p := range Pins {
		all := []string{p.Tarball}
		for _, h := range p.Files {
			all = append(all, h)
		}
		for _, h := range all {
			if b, err := hex.DecodeString(h); err != nil || len(b) != 32 {
				t.Errorf("%s: %q is not a sha256", platform, h)
			}
		}
	}
	if Pins["darwin/arm64"].Tarball[:8] != "2954c39e" {
		t.Error("the spec's arm64 pin changed")
	}
}

func TestAPressToABackgroundWindowFocusesItAndRetriesOnce(t *testing.T) {
	log := filepath.Join(t.TempDir(), "calls")
	d, _ := fakeBinary(t, `echo "$1" >> `+log+`
if [ "$1" = press ] && ! grep -q focus-window `+log+`; then
  echo '{"ok":false,"error":{"code":"ACTION_FAILED","message":"The named window does not hold keyboard focus; no key was sent","disposition":{"delivery":"not_delivered","retry":"safe"}}}'; exit 1
fi
echo '{"ok":true,"data":{"disposition":{"delivery":"delivered_unverified","retry":"unsafe"}}}'`)
	if _, err := d.Act(context.Background(), desktopctl.Action{Kind: desktopctl.ActPress, Key: "cmd+s", WindowID: "w-1"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(log)
	if err != nil || string(got) != "press\nfocus-window\npress\n" {
		t.Fatalf("%q %v", got, err)
	}
}
