package desktopctl

import (
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"math"
	"os"
	"os/exec"
	"time"
)

// ocrScript reads the text of the picture in argv[0] with Vision, which needs
// no permission. Boxes are fractions of the picture, origin at the bottom left.
const ocrScript = `function run(argv) {
  ObjC.import("Foundation")
  ObjC.import("Vision")
  const handler = $.VNImageRequestHandler.alloc.initWithURLOptions($.NSURL.fileURLWithPath(argv[0]), $.NSDictionary.dictionary)
  const request = $.VNRecognizeTextRequest.alloc.init
  request.recognitionLevel = 0
  const error = Ref()
  if (!handler.performRequestsError($.NSArray.arrayWithObject(request), error)) throw new Error("Vision could not read the picture")
  const found = request.results, lines = []
  for (let i = 0; i < found.count; i++) {
    const observation = found.objectAtIndex(i), best = observation.topCandidates(1)
    if (best.count == 0) continue
    const box = observation.boundingBox
    lines.push({ text: ObjC.unwrap(best.objectAtIndex(0).string), x: box.origin.x, y: box.origin.y, w: box.size.width, h: box.size.height })
  }
  return JSON.stringify(lines)
}`

// ocrTime is generous: the first read after a boot loads the models.
const ocrTime = 90 * time.Second

func readText(ctx context.Context, path string) ([]TextLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ocrTime)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", ocrScript, path).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, errors.New(clip(string(exit.Stderr)))
		}
		return nil, err
	}
	return visionLines(out, cfg.Width, cfg.Height)
}

// visionLines turns the script's answer into boxes in a picture of w by h.
func visionLines(out []byte, w, h int) ([]TextLine, error) {
	var found []struct {
		Text       string
		X, Y, W, H float64
	}
	if err := json.Unmarshal(out, &found); err != nil {
		return nil, err
	}
	at := func(fraction float64, size int) int { return int(math.Round(fraction * float64(size))) }
	lines := make([]TextLine, 0, len(found))
	for _, l := range found {
		lines = append(lines, TextLine{Text: l.Text, X: at(l.X, w), Y: at(1-l.Y-l.H, h),
			Width: at(l.W, w), Height: at(l.H, h)})
	}
	return lines, nil
}
