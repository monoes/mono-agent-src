package desktopctl

import (
	"context"
	"fmt"
	"strings"
)

const maxPoints = 200

// atPoint reports an action aimed at places in a screenshot, not at an element.
func (a ActArgs) atPoint() bool { return a.Point != "" || len(a.Path) > 0 || a.Action == ActDraw }

// strokesOf checks the shape of the request and reads its pixels: one stroke
// of one point for a click.
func strokesOf(a ActArgs) ([][]Point, error) {
	switch {
	case a.Match != nil:
		return nil, Errorf(CodeInvalid, "a saved replay cannot act at a point")
	case a.Element != "" || a.Text != "" || a.Secret != "" || a.Key != "" || a.Direction != "" || a.Amount != 0:
		return nil, Errorf(CodeInvalid, "a point or a stroke takes no element, text, key or scroll")
	case a.Action == ActClick && a.Point != "" && len(a.Path) == 0:
		p, err := parsePoint(a.Point)
		return [][]Point{{p}}, err
	case a.Action != ActDraw || a.Point != "" || len(a.Path) == 0:
		return nil, Errorf(CodeInvalid, "only click takes a point, and only draw takes paths")
	}
	total := 0
	var out [][]Point
	for _, path := range a.Path {
		fields := strings.Fields(path)
		if total += len(fields); total > maxPoints {
			return nil, Errorf(CodeLimit, "more than %d points in one drawing", maxPoints)
		}
		if len(fields) < 2 {
			return nil, Errorf(CodeInvalid, "a stroke has at least two points: \"x,y x,y\"")
		}
		stroke := make([]Point, len(fields))
		for i, f := range fields {
			var err error
			if stroke[i], err = parsePoint(f); err != nil {
				return nil, err
			}
		}
		out = append(out, stroke)
	}
	return out, nil
}

// planPoint is plan for a point or a drawing: the app is already resolved and
// allowed. The target is unknown, so it is always consequential.
func (b *Broker) planPoint(ctx context.Context, c Caller, args ActArgs, v *view, p plan) (plan, error) {
	strokes, err := strokesOf(args)
	if err != nil {
		return p, err
	}
	switch {
	case c.VM:
		return p, Errorf(CodeForbidden, "points and drawings are not available for the VM")
	case CategoryOf(p.app) == CategoryBrowser:
		return p, Errorf(CodeForbidden, "no points or drawings in browsers: use the browser_* tools, under the browser permissions")
	case v == nil || v.shot == nil:
		return p, Errorf(CodeInvalid, "that observation has no screenshot: see with screenshot, then give pixels of it")
	}
	shot := *v.shot
	sx, sy, ok := shot.scale()
	if !ok {
		return p, Errorf(CodeUnavailable, "the picture cannot be matched to the window (unknown or different frame), so no point is used")
	}
	frame := *shot.frame
	screen := make([][]Point, len(strokes))
	for i, stroke := range strokes {
		for _, px := range stroke {
			if px.X < 0 || px.Y < 0 || px.X >= float64(shot.width) || px.Y >= float64(shot.height) {
				return p, Errorf(CodeInvalid, "%s is outside the %dx%d picture", px.XY(), shot.width, shot.height)
			}
			screen[i] = append(screen[i], Point{X: frame.X + px.X/sx, Y: frame.Y + px.Y/sy})
		}
	}
	snap, err := b.driver(c).Snapshot(ctx, SnapshotRequest{App: p.app.Name, WindowID: v.window})
	if err != nil {
		return p, driverError(err)
	}
	if snap.WindowID != v.window || snap.Bounds == nil || !snap.Bounds.same(frame) {
		return p, Errorf(CodeStale, "the window moved, was resized or changed: look again")
	}
	if err := clearOfSecrets(snap.Tree, screen); err != nil {
		return p, err
	}
	p.action = Action{Kind: args.Action, App: p.app.Name, WindowID: snap.WindowID}
	p.frame = frame
	if args.Action == ActClick {
		px := strokes[0][0]
		p.action.AtPoint, p.action.Point = true, Point{X: px.X / sx, Y: px.Y / sy}
		p.label = "at pixel " + px.XY() + under(snap.Tree, screen[0][0])
	} else {
		p.strokes = screen
		points := 0
		for _, s := range screen {
			points += len(s)
		}
		p.label = fmt.Sprintf("%d stroke(s) through %d points, moving the pointer", len(screen), points)
	}
	p.level, p.why = LevelConseq, "a place in a picture has no known target"
	p.key = hashOf(p.app.BundleID, p.app.Name, args.Action, args.Point, strings.Join(args.Path, "|"))
	fields := []string{p.key, snap.WindowID, fmt.Sprint(p.app.PID), fmt.Sprint(frame), snap.WindowTitle, p.label}
	walk(snap.Tree, nil, func(t Target) {
		if r := t.Node.Role; r == "textfield" || r == "combobox" || t.Node.HasState("focused") {
			fields = append(fields, markKey(t), t.Node.Value)
		}
	})
	p.digest = hashOf(fields...)
	return p, nil
}

// clearOfSecrets refuses strokes (screen points) that touch a secret field.
func clearOfSecrets(tree *Node, strokes [][]Point) error {
	secrets, complete := secretFields(tree)
	if !complete {
		return Errorf(CodeForbidden, "a secret field is on screen and its place is unknown: the user handles it")
	}
	for _, stroke := range strokes {
		for i, to := range stroke {
			from := stroke[max(i-1, 0)]
			for _, r := range secrets {
				if r.crosses(from, to) {
					return Errorf(CodeForbidden, "password, one-time code or CAPTCHA field: the user handles it")
				}
			}
		}
	}
	return nil
}

// under names the innermost listed element at a screen point, for the user's
// question; empty when none is known there.
func under(tree *Node, at Point) string {
	found := ""
	walk(tree, nil, func(t Target) {
		if n := t.Node; len(t.Path) > 0 && n.Bounds != nil && n.Bounds.crosses(at, at) && (n.Name != "" || n.Ref != "") {
			found = " (over " + strings.TrimSpace(n.Role+" "+quote(t.label())) + ")"
		}
	})
	return found
}

// pointRecord is what the record keeps of a point or a drawing.
func pointRecord(args ActArgs, data map[string]string) {
	if args.Point != "" {
		data["point"] = clip(args.Point)
	}
	if len(args.Path) > 0 {
		data["strokes"], data["path_hash"] = fmt.Sprint(len(args.Path)), hashOf(args.Path...)
	}
}
