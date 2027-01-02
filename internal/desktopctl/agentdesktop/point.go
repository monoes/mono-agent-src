package agentdesktop

import "github.com/monoes/mono-agent/internal/desktopctl"

// pointArgs is the command of an action aimed at places, not at a ref. A
// point click is headless and relative to its window. A segment of a drawing
// is the one thing that is --headed: it moves the real pointer, in screen
// points.
func pointArgs(a desktopctl.Action) ([]string, bool) {
	switch {
	case a.Kind == desktopctl.ActClick && a.AtPoint:
		return []string{"mouse-click", "--window-id=" + a.WindowID, "--window-xy=" + a.Point.XY()}, true
	case a.Kind == desktopctl.ActDraw:
		return []string{"drag", "--headed", "--from-xy=" + a.Point.XY(), "--to-xy=" + a.To.XY(), "--duration=100", "--drop-delay=0"}, true
	}
	return nil, false
}
