package desktoptest

import (
	"context"
	"image"
	"image/png"
	"os"
	"sync"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Sight is a Driver whose window has a place on screen and whose screenshot is
// a real picture of it.
type Sight struct {
	*Driver
	mu    sync.Mutex
	frame desktopctl.Rect
	// PixelW and PixelH are the size of the screenshot.
	PixelW, PixelH int
}

// NewSight puts d's window at 100,50, 400 by 300 points, shot at scale 2.
func NewSight(d *Driver) *Sight {
	return &Sight{Driver: d, frame: desktopctl.Rect{X: 100, Y: 50, Width: 400, Height: 300}, PixelW: 800, PixelH: 600}
}

// Move puts the window somewhere else.
func (s *Sight) Move(r desktopctl.Rect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frame = r
}

// Snapshot implements desktopctl.Driver.
func (s *Sight) Snapshot(ctx context.Context, r desktopctl.SnapshotRequest) (*desktopctl.Snapshot, error) {
	snap, err := s.Driver.Snapshot(ctx, r)
	if err == nil {
		s.mu.Lock()
		frame := s.frame
		s.mu.Unlock()
		snap.Bounds = &frame
	}
	return snap, err
}

// Screenshot implements desktopctl.Driver.
func (s *Sight) Screenshot(_ context.Context, _ desktopctl.SnapshotRequest, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, image.NewGray(image.Rect(0, 0, s.PixelW, s.PixelH)))
}
