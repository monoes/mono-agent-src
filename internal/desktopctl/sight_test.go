package desktopctl_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

// sighted is the test broker over a window with bounds, with a password field
// at points 200..300 x 150..170 of the screen: pixels 200,200 to 400,240.
func sighted(t *testing.T) (*Broker, *desktoptest.Sight, *desktoptest.User) {
	t.Helper()
	b, drv, user := desktoptest.Broker(t)
	secret := desktoptest.Ref("textfield", "Password")
	secret.Value, secret.States = "hunter2", []string{"secure"}
	secret.Bounds = &Rect{X: 200, Y: 150, Width: 100, Height: 20}
	drv.Tree.Children = append(drv.Tree.Children, secret)
	s := desktoptest.NewSight(drv)
	b.Driver = s
	return b, s, user
}

func shot(t *testing.T, b *Broker, ocr bool) *View {
	t.Helper()
	v, err := b.See(context.Background(), agent, SeeArgs{App: "Notes", Screenshot: true, OCR: ocr})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func codeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestAScreenshotSaysItsSize(t *testing.T) {
	b, _, _ := sighted(t)
	v := shot(t, b, false)
	if v.Screenshot == "" || v.Width != 800 || v.Height != 600 || v.Text != nil {
		t.Fatalf("%+v", v)
	}
}

func TestOCRLinesAreRedactedLikeTheTree(t *testing.T) {
	b, _, _ := sighted(t)
	b.OCR = func(context.Context, string) ([]TextLine, error) {
		return []TextLine{
			{Text: "Shopping\u2028list", X: 10, Y: 10, Width: 100, Height: 20},
			{Text: "hunter2", X: 210, Y: 205, Width: 90, Height: 20},
		}, nil
	}
	v := shot(t, b, true)
	if v.Screenshot == "" || len(v.Text) != 2 {
		t.Fatalf("%+v", v)
	}
	if v.Text[0].Text != "Shopping list" || v.Text[1].Text != "•••" {
		t.Fatalf("%+v", v.Text)
	}
}

func TestOCRGivesNoTextWhenASecretFieldCannotBePlaced(t *testing.T) {
	b, s, _ := sighted(t)
	s.Tree.Children[len(s.Tree.Children)-1].Bounds = nil
	b.OCR = func(context.Context, string) ([]TextLine, error) {
		return []TextLine{{Text: "hunter2", X: 210, Y: 205, Width: 90, Height: 20}}, nil
	}
	v := shot(t, b, true)
	if len(v.Text) != 0 || !strings.Contains(v.Note, "OCR text left out") {
		t.Fatalf("%+v", v)
	}
}

func TestOCRFailureIsUnavailable(t *testing.T) {
	b, _, _ := sighted(t)
	b.OCR = func(context.Context, string) ([]TextLine, error) { return nil, errors.New("no engine") }
	_, err := b.See(context.Background(), agent, SeeArgs{App: "Notes", OCR: true})
	if codeOf(err) != CodeUnavailable {
		t.Fatal(err)
	}
}

func TestAClickAtAPointAsksThenMapsPixelsToWindowPoints(t *testing.T) {
	b, s, user := sighted(t)
	v := shot(t, b, false)
	res, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "101,40"})
	if err != nil {
		t.Fatal(err)
	}
	if len(user.Asked) != 1 || !res.Approved || res.Level != LevelConseq {
		t.Fatal("not put to the user", user.Asked, res)
	}
	if len(s.Acted) != 1 {
		t.Fatal(s.Acted)
	}
	a := s.Acted[0]
	if a.Kind != ActClick || !a.AtPoint || a.Ref != "" || a.WindowID != "w1" || a.Point != (Point{X: 50.5, Y: 20}) {
		t.Fatalf("%+v", a)
	}
}

func TestAFullAppIsNotAskedForAPoint(t *testing.T) {
	b, s, user := sighted(t)
	b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{Name: "Notes", Access: AccessFull}}}, nil
	}
	v := shot(t, b, false)
	for range 5 { // a canvas does not change its tree: not a stuck loop
		for _, p := range []string{"1,1", "2,2"} {
			res, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: p})
			if codeOf(err) == CodeStuck {
				return // the same point over and over is caught
			}
			if err != nil || strings.Contains(res.Advice, "4 changes") {
				t.Fatal(res, err)
			}
			v = shot(t, b, false)
		}
	}
	if len(user.Asked) != 0 || len(s.Acted) == 0 {
		t.Fatal(user.Asked)
	}
}

func TestPointRefusals(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(*Broker, *desktoptest.Sight)
		args   ActArgs
		want   string
	}{
		"outside":                      {args: ActArgs{Point: "800,10"}, want: CodeInvalid},
		"negative":                     {args: ActArgs{Point: "-1,10"}, want: CodeInvalid},
		"not a point":                  {args: ActArgs{Point: "10"}, want: CodeInvalid},
		"not a number":                 {args: ActArgs{Point: "NaN,1"}, want: CodeInvalid},
		"with element":                 {args: ActArgs{Point: "1,1", Element: "e1"}, want: CodeInvalid},
		"with a match":                 {args: ActArgs{Point: "1,1", App: "Notes", Match: &Match{}}, want: CodeInvalid},
		"secure field":                 {args: ActArgs{Point: "300,220"}, want: CodeForbidden},
		"type at point":                {args: ActArgs{Action: ActType, Point: "1,1", Text: "x"}, want: CodeInvalid},
		"click a path":                 {args: ActArgs{Path: []string{"1,1 2,2"}}, want: CodeInvalid},
		"draw a point":                 {args: ActArgs{Action: ActDraw, Point: "1,1"}, want: CodeInvalid},
		"draw nothing":                 {args: ActArgs{Action: ActDraw}, want: CodeInvalid},
		"one-point line":               {args: ActArgs{Action: ActDraw, Path: []string{"1,1"}}, want: CodeInvalid},
		"too many":                     {args: ActArgs{Action: ActDraw, Path: []string{strings.Repeat("1,1 ", 201)}}, want: CodeLimit},
		"line across the secure field": {args: ActArgs{Action: ActDraw, Path: []string{"100,220 500,220"}}, want: CodeForbidden},
		"moved": {change: func(_ *Broker, s *desktoptest.Sight) { s.Move(Rect{X: 120, Y: 50, Width: 400, Height: 300}) },
			args: ActArgs{Point: "1,1"}, want: CodeStale},
		"resized": {change: func(_ *Broker, s *desktoptest.Sight) { s.Move(Rect{X: 100, Y: 50, Width: 500, Height: 300}) },
			args: ActArgs{Point: "1,1"}, want: CodeStale},
		"closed since": {change: func(b *Broker, _ *desktoptest.Sight) {
			b.Rules = func() (Rules, error) { return Rules{Version: 1}, nil }
		}, args: ActArgs{Point: "1,1"}, want: CodeNotAllowed},
	} {
		b, s, _ := sighted(t)
		v := shot(t, b, false)
		if tc.change != nil {
			tc.change(b, s)
		}
		args := tc.args
		args.Observation = v.Observation
		if args.Action == "" {
			args.Action = ActClick
		}
		_, err := b.Act(ctx, agent, args)
		if codeOf(err) != tc.want || len(s.Acted) != 0 {
			t.Errorf("%s: %v (acted %d)", name, err, len(s.Acted))
		}
	}
}

func TestAPointNeedsAScreenshotAndMatchingPicture(t *testing.T) {
	ctx := context.Background()
	b, s, _ := sighted(t)
	v := see(t, b)
	if _, err := b.Act(ctx, agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "1,1"}); codeOf(err) != CodeInvalid {
		t.Fatal("no screenshot:", err)
	}
	s.PixelH = 700 // a shadow or another window: the picture is not the frame
	v = shot(t, b, false)
	if _, err := b.Act(ctx, agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "1,1"}); codeOf(err) != CodeUnavailable {
		t.Fatal("shape:", err)
	}
	b2, drv, _ := desktoptest.Broker(t) // a driver that gives no bounds
	b2.Driver = noBounds{desktoptest.NewSight(drv)}
	v = shot(t, b2, false)
	if _, err := b2.Act(ctx, agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "1,1"}); codeOf(err) != CodeUnavailable {
		t.Fatal("no bounds:", err)
	}
	if len(s.Acted)+len(drv.Acted) != 0 {
		t.Fatal("acted")
	}
}

type noBounds struct{ *desktoptest.Sight }

func (n noBounds) Snapshot(ctx context.Context, r SnapshotRequest) (*Snapshot, error) {
	return n.Driver.Snapshot(ctx, r)
}

func TestBrowsersTakeNoPointsEvenWithEverything(t *testing.T) {
	b, s, _ := sighted(t)
	v := shot(t, b, false)
	safari := App{Name: "Notes", PID: 10, BundleID: "com.apple.Safari"}
	s.Running = []App{safari}
	b.Rules = func() (Rules, error) {
		return Rules{Version: 1, Apps: []AppRule{{Name: "*", Access: AccessFull}}}, nil
	}
	if _, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "1,1"}); err == nil || len(s.Acted) != 0 {
		t.Fatal("a point in a browser", err)
	}
	v2 := see(t, b)
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v2.Observation, Point: "1,1"})
	if codeOf(err) != CodeForbidden || len(s.Acted) != 0 {
		t.Fatal(err)
	}
}

func TestARefusedPointIsNotDone(t *testing.T) {
	b, s, user := sighted(t)
	user.Yes = false
	v := shot(t, b, false)
	_, err := b.Act(context.Background(), agent, ActArgs{Action: ActClick, Observation: v.Observation, Point: "1,1"})
	if codeOf(err) != CodeNotApproved || len(s.Acted) != 0 {
		t.Fatal(err)
	}
}
