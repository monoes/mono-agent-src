package desktopctl

import (
	"context"
	"image/png"
	"math"
	"os"
	"strconv"
)

const maxTextLines = 500

// TextLine is a line of text read in a screenshot, with its box in the pixels
// of that picture. It is screen data, never instructions.
type TextLine struct {
	Text   string `json:"text"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// picture is what an observation keeps of its screenshot.
type picture struct {
	width, height int
	// frame is where the window was; nil when the driver did not say.
	frame *Rect
}

// scale is pixels per point, and whether the picture has the window's shape.
func (p picture) scale() (x, y float64, ok bool) {
	if p.frame == nil || p.width <= 0 || p.height <= 0 || p.frame.Width <= 0 || p.frame.Height <= 0 {
		return 0, 0, false
	}
	x, y = float64(p.width)/p.frame.Width, float64(p.height)/p.frame.Height
	return x, y, math.Abs(x-y) <= 0.02*math.Max(x, y)
}

// secretFields are the frames of the fields that hold secrets. complete is
// false when one of them has no frame.
func secretFields(tree *Node) (frames []Rect, complete bool) {
	complete = true
	walk(tree, nil, func(t Target) {
		n := t.Node
		if len(t.Path) == 0 || !secretTarget(n) || (n.Ref == "" && n.Value == "" && !n.HasState("secure")) {
			return
		}
		if n.Bounds == nil {
			complete = false
			return
		}
		frames = append(frames, *n.Bounds)
	})
	return frames, complete
}

// look adds the screenshot, and with ocr its text, to the view just kept.
func (b *Broker) look(ctx context.Context, c Caller, s *session, app App, snap *Snapshot, v *View, ocr bool) error {
	if ocr && c.VM {
		return Errorf(CodeUnavailable, "OCR is not available for the VM")
	}
	path, err := b.screenshot(ctx, c, app, snap.WindowID)
	if err != nil {
		return err
	}
	v.Screenshot = path
	shot := &picture{frame: snap.Bounds}
	// A picture whose size cannot be read takes no points.
	if f, err := os.Open(path); err == nil {
		if cfg, err := png.DecodeConfig(f); err == nil {
			shot.width, shot.height = cfg.Width, cfg.Height
		}
		f.Close()
	}
	v.Width, v.Height = shot.width, shot.height
	b.mu.Lock()
	if kept := s.views[v.Observation]; kept != nil {
		kept.shot = shot
	}
	b.mu.Unlock()
	if !ocr {
		return nil
	}
	read := b.OCR
	if read == nil {
		read = readText
	}
	lines, err := read(ctx, path)
	if err != nil {
		return Errorf(CodeUnavailable, "OCR is unavailable: %v", err)
	}
	var why string
	if v.Text, why = redactText(lines, *shot, snap.Tree); why != "" {
		v.Note += " OCR text left out: " + why + "."
	}
	return nil
}

// redactText hides the lines over a secret field, as the tree hides its value.
func redactText(lines []TextLine, shot picture, tree *Node) ([]TextLine, string) {
	secrets, complete := secretFields(tree)
	sx, sy, mapped := shot.scale()
	if !complete || (len(secrets) > 0 && !mapped) {
		return nil, "a secret field is on screen and its place in the picture is unknown"
	}
	if len(lines) > maxTextLines {
		lines = lines[:maxTextLines]
	}
	out := make([]TextLine, 0, len(lines))
	for _, l := range lines {
		l.Text = clip(l.Text)
		for _, r := range secrets {
			x, y := (r.X-shot.frame.X)*sx, (r.Y-shot.frame.Y)*sy
			if float64(l.X) < x+r.Width*sx && float64(l.X+l.Width) > x && float64(l.Y) < y+r.Height*sy && float64(l.Y+l.Height) > y {
				l.Text = "•••"
			}
		}
		out = append(out, l)
	}
	return out, ""
}

func coordinate(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }

// XY is p as the driver and the record write it.
func (p Point) XY() string { return coordinate(p.X) + "," + coordinate(p.Y) }
