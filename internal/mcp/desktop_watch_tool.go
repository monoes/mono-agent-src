package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// maxFrameSide is the longest side of a frame handed to the model: twelve
// full-size window captures are more than a model request holds.
const maxFrameSide = 1568

// desktopWatchTools look at a window for a while. It is looking, so it is not a
// mutating tool.
func desktopWatchTools() []tool {
	number := func(about string) map[string]interface{} {
		return map[string]interface{}{"type": "integer", "description": about}
	}
	return []tool{{name: "desktop_watch", global: true, annotations: map[string]bool{"readOnlyHint": true},
		description: "Watch an allowed app's window for a while and get the frames that changed, as images (large ones scaled down), with their times. The costliest way to look: only when something changes by itself. " +
			desktopctl.Ladder + " " + desktopWhen,
		schema: objSchema(map[string]interface{}{
			"app":         strParam("App name or bundle id"),
			"window":      strParam("Optional window id"),
			"seconds":     number("How long, at most 60 (default 10)"),
			"interval_ms": number("Time between captures, at least 250 (default 1000)"),
		}, "app"),
		handler: desktopWatch}}
}

func desktopWatch(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	req := desktopctl.Request{Op: desktopctl.OpWatch}
	if err := decodeArgs(args, &req.Watch); err != nil {
		return nil, err
	}
	c, err := s.desktopClient()
	if err != nil {
		return nil, err
	}
	res, err := c.Call(ctx, req)
	if err != nil {
		return nil, err
	}
	for _, f := range res.Watched.Frames {
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return nil, fmt.Errorf("read a frame: %w", err)
		}
		addImage(ctx, shrunk(b))
	}
	return res.Watched, nil
}

// shrunk is the PNG scaled down by a whole factor until its longest side fits,
// each pixel the mean of the ones it stands for. What cannot be decoded, or
// already fits, is returned as it is.
func shrunk(data []byte) []byte {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	size := img.Bounds()
	n := (max(size.Dx(), size.Dy()) + maxFrameSide - 1) / maxFrameSide
	if n <= 1 {
		return data
	}
	src := image.NewRGBA(image.Rect(0, 0, size.Dx(), size.Dy()))
	draw.Draw(src, src.Bounds(), img, size.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, size.Dx()/n, size.Dy()/n))
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			var sum [4]int
			for dy := range n {
				row := src.PixOffset(x*n, y*n+dy)
				for i, v := range src.Pix[row : row+4*n] {
					sum[i%4] += int(v)
				}
			}
			at := dst.PixOffset(x, y)
			for i := range sum {
				dst.Pix[at+i] = uint8(sum[i] / (n * n))
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return data
	}
	return out.Bytes()
}
