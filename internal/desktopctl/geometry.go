package desktopctl

import (
	"math"
	"strconv"
	"strings"
)

// Point is a place, in the units its user says: screenshot pixels, window
// points or screen points.
type Point struct{ X, Y float64 }

// Rect is a frame the driver observed, in screen points.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// same allows for rounding, not for a move.
func (r Rect) same(o Rect) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1 }
	return near(r.X, o.X) && near(r.Y, o.Y) && near(r.Width, o.Width) && near(r.Height, o.Height)
}

// crosses reports whether the segment from a to b touches r.
func (r Rect) crosses(a, b Point) bool {
	t0, t1 := 0.0, 1.0
	dx, dy := b.X-a.X, b.Y-a.Y
	for _, e := range [4][2]float64{{-dx, a.X - r.X}, {dx, r.X + r.Width - a.X}, {-dy, a.Y - r.Y}, {dy, r.Y + r.Height - a.Y}} {
		p, q := e[0], e[1]
		switch {
		case p == 0 && q < 0:
			return false
		case p < 0:
			t0 = math.Max(t0, q/p)
		case p > 0:
			t1 = math.Min(t1, q/p)
		}
	}
	return t0 <= t1
}

// parsePoint reads "x,y".
func parsePoint(s string) (Point, error) {
	xs, ys, ok := strings.Cut(strings.TrimSpace(s), ",")
	x, errX := strconv.ParseFloat(xs, 64)
	y, errY := strconv.ParseFloat(ys, 64)
	if !ok || errX != nil || errY != nil || math.IsNaN(x+y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return Point{}, Errorf(CodeInvalid, "a point is x,y in pixels of the screenshot, not %s", quote(s))
	}
	return Point{X: x, Y: y}, nil
}
