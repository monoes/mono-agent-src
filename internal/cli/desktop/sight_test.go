package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

func TestSeeOCRThenClickAndDrawAtPoints(t *testing.T) {
	var drv *desktoptest.Sight
	d := served(t, func(b *desktopctl.Broker) {
		drv = desktoptest.NewSight(b.Driver.(*desktoptest.Driver))
		b.Driver = drv
		b.OCR = func(context.Context, string) ([]desktopctl.TextLine, error) {
			return []desktopctl.TextLine{{Text: "Canvas", X: 5, Y: 6, Width: 7, Height: 8}}, nil
		}
	})
	d.ReplayDir = t.TempDir()
	out, err := run(t, d, "see", "Notes", "--ocr")
	if err != nil || !strings.Contains(out, "800x600") || !strings.Contains(out, "5,6 7x8 \"Canvas\"") {
		t.Fatal(out, err)
	}
	out, err = run(t, d, "act", "click", "--observation", strings.Fields(out)[1], "--point", "10,20")
	if err != nil || len(drv.Acted) != 1 {
		t.Fatal(out, err)
	}
	out, err = run(t, d, "see", "Notes", "--screenshot")
	if err != nil {
		t.Fatal(out, err)
	}
	out, err = run(t, d, "act", "draw", "--observation", strings.Fields(out)[1], "--path", "1,1 2,2", "--path", "3,3 4,4")
	if err != nil || len(drv.Acted) != 3 {
		t.Fatal(out, err)
	}
	out, err = run(t, d, "replay", "save", "drawing")
	if err == nil || !strings.Contains(err.Error(), "point of a screenshot") {
		t.Fatal(out, err)
	}
}
