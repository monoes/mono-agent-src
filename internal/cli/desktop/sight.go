package desktop

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func sightSeeFlags(cmd *cobra.Command, a *desktopctl.SeeArgs) {
	cmd.Flags().BoolVar(&a.OCR, "ocr", false, "Also read the text in the screenshot, with boxes in its pixels (macOS; implies --screenshot)")
}

func sightActFlags(cmd *cobra.Command, a *desktopctl.ActArgs) {
	cmd.Flags().StringVar(&a.Point, "point", "", "click: x,y in pixels of the observation's screenshot, instead of --element")
	cmd.Flags().StringArrayVar(&a.Path, "path", nil, "draw: one stroke \"x,y x,y ...\" in screenshot pixels (repeatable; 200 points a call; moves the pointer)")
}

// textLines is the OCR of a view, for inside the screen-content markers.
func textLines(v *desktopctl.View) string {
	if len(v.Text) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("text read in the screenshot (x,y widthxheight in its pixels):\n")
	for _, l := range v.Text {
		fmt.Fprintf(&sb, " %d,%d %dx%d %q\n", l.X, l.Y, l.Width, l.Height, l.Text)
	}
	return sb.String()
}
