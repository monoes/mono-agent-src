package desktopctl_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

// film is a window that shows frames[n] at the nth capture, the last one after.
type film struct {
	*desktoptest.Driver
	mu     sync.Mutex
	frames func(n int) ([]byte, error)
	taken  int
	block  int // this capture (1-based) hangs until the context ends
}

func (f *film) Screenshot(ctx context.Context, _ SnapshotRequest, path string) error {
	f.mu.Lock()
	f.taken++
	n, block := f.taken, f.block
	f.mu.Unlock()
	if n == block {
		<-ctx.Done()
		return ctx.Err()
	}
	b, err := f.frames(n - 1)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func reel(frames ...string) func(int) ([]byte, error) {
	return func(n int) ([]byte, error) { return []byte(frames[min(n, len(frames)-1)]), nil }
}

func filming(t *testing.T, frames func(int) ([]byte, error)) (*Broker, *film) {
	t.Helper()
	b, drv, _ := desktoptest.Broker(t)
	f := &film{Driver: drv, frames: frames}
	b.Driver = f
	return b, f
}

func watch(b *Broker, a WatchArgs) (*WatchResult, error) {
	if a.App == "" {
		a.App = "Notes"
	}
	return b.Watch(context.Background(), agent, a)
}

func shots(b *Broker) int {
	entries, _ := os.ReadDir(b.Paths.Shots)
	return len(entries)
}

func TestWatchKeepsOnlyTheFramesThatChange(t *testing.T) {
	b, f := filming(t, reel("a", "a", "b", "b", "c"))
	res, err := watch(b, WatchArgs{Seconds: 1, IntervalMS: 250})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Frames) != 3 || res.Captures != f.taken || f.taken < 4 || f.taken > 5 || res.Full {
		t.Fatalf("%+v, taken %d", res, f.taken)
	}
	if res.Frames[0].AtMS > 100 || res.Frames[1].AtMS < 450 || res.Frames[2].AtMS <= res.Frames[1].AtMS {
		t.Fatalf("offsets %+v", res.Frames)
	}
	for i, want := range []string{"a", "b", "c"} {
		got, err := os.ReadFile(res.Frames[i].Path)
		if err != nil || string(got) != want {
			t.Fatalf("frame %d: %q %v", i, got, err)
		}
	}
	if shots(b) != 3 {
		t.Fatalf("unchanged frames were left on disk: %d files", shots(b))
	}
	entries, err := RecentRecord(b.Paths.Record, 5)
	if err != nil || len(entries) != 1 || entries[0].Event != "watch" || entries[0].Data["app"] != "Notes" {
		t.Fatalf("%+v %v", entries, err)
	}
}

func TestWatchComparesPixelsNotBytes(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	img.Set(3, 3, color.White)
	encode := func(level png.CompressionLevel) []byte {
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: level}).Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	one, two := encode(png.NoCompression), encode(png.BestCompression)
	b, _ := filming(t, func(n int) ([]byte, error) {
		if n == 0 {
			return one, nil
		}
		return two, nil
	})
	res, err := watch(b, WatchArgs{Seconds: 1, IntervalMS: 500})
	if err != nil || len(res.Frames) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestWatchStopsAtTwelveFrames(t *testing.T) {
	b, _ := filming(t, func(n int) ([]byte, error) { return []byte(strings.Repeat("x", n+1)), nil })
	res, err := watch(b, WatchArgs{Seconds: 30, IntervalMS: 250})
	if err != nil || len(res.Frames) != 12 || !res.Full || res.Captures != 12 || shots(b) != 12 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestWatchRefusesWhatAScreenshotDoes(t *testing.T) {
	b, drv, _ := desktoptest.Broker(t)
	f := &film{Driver: drv, frames: reel("a")}
	b.Driver = f
	drv.Running = append(drv.Running,
		App{Name: "Google Chrome", BundleID: "com.google.Chrome"}, App{Name: "Maps", BundleID: "com.apple.Maps"})
	b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{Name: "Notes", Access: AccessLook}, {Name: "Google Chrome", Access: AccessUse}}}, nil
	}
	for _, c := range []struct {
		args WatchArgs
		code string
	}{
		{WatchArgs{App: "Google Chrome"}, CodeForbidden},
		{WatchArgs{App: "Maps"}, CodeNotAllowed},
		{WatchArgs{App: "Closed"}, CodeInvalid},
		{WatchArgs{Seconds: 61}, CodeInvalid},
		{WatchArgs{Seconds: -1}, CodeInvalid},
		{WatchArgs{IntervalMS: 249}, CodeInvalid},
	} {
		if _, err := watch(b, c.args); code(err) != c.code {
			t.Errorf("%+v: want %s, got %v", c.args, c.code, err)
		}
	}
	if f.taken != 0 {
		t.Fatalf("captured %d times while refusing", f.taken)
	}
	if err := b.Stop(agent); err != nil {
		t.Fatal(err)
	}
	if _, err := watch(b, WatchArgs{Seconds: 1}); code(err) != CodeStopped {
		t.Fatalf("stopped: %v", err)
	}
}

func TestStopEndsAWatchAtOnce(t *testing.T) {
	b, f := filming(t, reel("a", "b"))
	f.block = 2
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = b.Stop(Caller{Session: "user"})
	}()
	start := time.Now()
	res, err := watch(b, WatchArgs{Seconds: 60, IntervalMS: 250})
	if code(err) != CodeStopped || res != nil || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v %v after %s", res, err, time.Since(start))
	}
	if shots(b) != 0 {
		t.Fatalf("%d frames left after a stop", shots(b))
	}
}

func TestTheStopMarkerAloneEndsAWatch(t *testing.T) {
	b, _ := filming(t, reel("a"))
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(b.Paths.StopFile, []byte("now\n"), 0o600)
	}()
	if _, err := watch(b, WatchArgs{Seconds: 60, IntervalMS: 250}); code(err) != CodeStopped {
		t.Fatal(err)
	}
}

func TestAccessTakenAwayEndsAWatch(t *testing.T) {
	b, f := filming(t, reel("a", "b"))
	rules := b.Rules
	b.Rules = func() (Rules, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.taken > 0 {
			return Rules{}, os.ErrNotExist
		}
		return rules()
	}
	if _, err := watch(b, WatchArgs{Seconds: 5, IntervalMS: 250}); code(err) != CodeNotAllowed || f.taken != 1 || shots(b) != 0 {
		t.Fatalf("%v, taken %d, left %d", err, f.taken, shots(b))
	}
}

func TestAWindowThatClosesKeepsWhatWasSeen(t *testing.T) {
	b, _ := filming(t, func(n int) ([]byte, error) {
		if n > 0 {
			return nil, os.ErrNotExist
		}
		return []byte("a"), nil
	})
	res, err := watch(b, WatchArgs{Seconds: 5, IntervalMS: 250})
	if err != nil || len(res.Frames) != 1 || res.Ended == "" {
		t.Fatalf("%+v %v", res, err)
	}
	b, _ = filming(t, func(int) ([]byte, error) { return nil, os.ErrNotExist })
	if _, err := watch(b, WatchArgs{Seconds: 1}); code(err) != CodeDriver {
		t.Fatalf("nothing seen must fail: %v", err)
	}
}
