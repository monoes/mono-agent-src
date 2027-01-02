package desktopctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/draw"
	"image/png"
	"os"
	"strconv"
	"time"
)

// OpWatch looks at a window for a while.
const OpWatch = "watch"

// The limits of one watch.
const (
	maxWatchSeconds = 60
	minWatchMS      = 250
	maxWatchFrames  = 12
	defWatchSeconds = 10
	defWatchMS      = 1000
	// captureSlack is what a capture still running at the end is given.
	captureSlack = 15 * time.Second
)

// WatchArgs asks for the frames of a window that change. Zero means the
// default: 10 seconds, one capture a second.
type WatchArgs struct {
	App        string `json:"app"`
	Window     string `json:"window,omitempty"`
	Seconds    int    `json:"seconds,omitempty"`
	IntervalMS int    `json:"interval_ms,omitempty"`
}

// Frame is one capture that differs from the one before it.
type Frame struct {
	Path string `json:"path"`
	AtMS int    `json:"at_ms"` // since the watch began
}

// WatchResult is what a watch saw. The first frame is the window as it was.
type WatchResult struct {
	App      string  `json:"app"`
	Frames   []Frame `json:"frames"`
	Captures int     `json:"captures"`
	// Full says the watch ended early because it had maxWatchFrames.
	Full bool `json:"full,omitempty"`
	// Ended says why the window could no longer be captured.
	Ended string `json:"ended,omitempty"`
	Note  string `json:"note"`
}

func (a *WatchArgs) check() error {
	if a.Seconds == 0 {
		a.Seconds = defWatchSeconds
	}
	if a.IntervalMS == 0 {
		a.IntervalMS = defWatchMS
	}
	if a.Seconds < 0 || a.Seconds > maxWatchSeconds {
		return Errorf(CodeInvalid, "a watch lasts 1 to %d seconds", maxWatchSeconds)
	}
	if a.IntervalMS < minWatchMS {
		return Errorf(CodeInvalid, "the interval is at least %d ms", minWatchMS)
	}
	return nil
}

// Watch captures an app's window again and again and keeps the frames that
// change. It has the access rules of a screenshot, checked before every
// capture, and a stop ends it with nothing returned.
func (b *Broker) Watch(ctx context.Context, c Caller, args WatchArgs) (*WatchResult, error) {
	if err := args.check(); err != nil {
		return nil, err
	}
	if b.Stopped() {
		return nil, Errorf(CodeStopped, "desktop control is stopped; only the user resumes it")
	}
	ctx, done := b.cancellable(ctx)
	defer done()
	length := time.Duration(args.Seconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, length+captureSlack)
	defer cancel()
	app, err := b.findApp(ctx, c, args.App)
	if err != nil {
		return nil, err
	}
	if err := b.mayLook(c, app); err != nil {
		return nil, err
	}
	if err := b.record(c, "watch", map[string]string{"app": app.Name,
		"seconds": strconv.Itoa(args.Seconds), "interval_ms": strconv.Itoa(args.IntervalMS)}); err != nil {
		return nil, err
	}
	res := &WatchResult{App: app.Name, Note: screenNote}
	if err := b.film(ctx, c, app, args, res); err != nil {
		for _, f := range res.Frames {
			_ = os.Remove(f.Path)
		}
		return nil, err
	}
	return res, nil
}

// film fills res. An error means nothing of it may be returned.
func (b *Broker) film(ctx context.Context, c Caller, app App, args WatchArgs, res *WatchResult) error {
	length, every := time.Duration(args.Seconds)*time.Second, time.Duration(args.IntervalMS)*time.Millisecond
	start, last := time.Now(), ""
	halted := func() error {
		if b.Stopped() {
			return Errorf(CodeStopped, "desktop control was stopped during the watch")
		}
		if ctx.Err() != nil {
			return Errorf(CodeDriver, "the watch was cut short: %v", ctx.Err())
		}
		return nil
	}
	for {
		if err := halted(); err != nil {
			return err
		}
		if err := b.mayLook(c, app); err != nil {
			return err
		}
		at := time.Since(start)
		path, err := b.screenshot(ctx, c, app, args.Window)
		var digest string
		if err == nil {
			digest, err = frameDigest(path)
		}
		if stop := halted(); stop != nil {
			_ = os.Remove(path)
			return stop
		}
		if err != nil {
			if len(res.Frames) == 0 {
				return driverError(err)
			}
			res.Ended = clip(err.Error())
			return nil
		}
		res.Captures++
		if digest == last {
			_ = os.Remove(path)
		} else {
			last = digest
			res.Frames = append(res.Frames, Frame{Path: path, AtMS: int(at.Milliseconds())})
		}
		if res.Full = len(res.Frames) >= maxWatchFrames; res.Full {
			return nil
		}
		// A capture slower than the interval skips ticks, never stretches the watch.
		next := (time.Since(start)/every + 1) * every
		if next > length {
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(next - time.Since(start)):
		}
	}
}

// frameDigest is of the picture's pixels, so that two encodings of one picture
// are equal; of the bytes when the file cannot be decoded.
func frameDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		b, err := os.ReadFile(path)
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:]), err
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	h := sha256.New()
	h.Write([]byte(img.Bounds().String()))
	h.Write(rgba.Pix)
	return hex.EncodeToString(h.Sum(nil)), nil
}
