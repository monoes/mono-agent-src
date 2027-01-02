package desktopctl_test

import (
	"context"
	"strings"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

var strokes = []string{"0,0 100,100 120,100", "10,10 20,20"}

func draw(t *testing.T, b *Broker) (*ActResult, error) {
	t.Helper()
	v := shot(t, b, false)
	return b.Act(context.Background(), agent, ActArgs{Action: ActDraw, Observation: v.Observation, Path: strokes})
}

func TestDrawDragsEachSegmentInScreenPoints(t *testing.T) {
	b, s, user := sighted(t)
	var done []Performed
	b.OnAct = func(_ Caller, p Performed) { done = append(done, p) }
	res, err := draw(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(user.Asked) != 1 || res.Delivery.State != "delivered_verified" {
		t.Fatal(user.Asked, res.Delivery)
	}
	if len(s.Acted) != 3 {
		t.Fatal(s.Acted)
	}
	for i, want := range []struct {
		from, to Point
		focus    bool
	}{
		{Point{X: 100, Y: 50}, Point{X: 150, Y: 100}, true},
		{Point{X: 150, Y: 100}, Point{X: 160, Y: 100}, false},
		{Point{X: 105, Y: 55}, Point{X: 110, Y: 60}, true},
	} {
		a := s.Acted[i]
		if a.Kind != ActDraw || a.Point != want.from || a.To != want.to || a.Focus != want.focus || a.WindowID != "w1" {
			t.Errorf("segment %d: %+v", i, a)
		}
	}
	if len(done) != 1 || !done[0].ByPoint {
		t.Fatalf("%+v", done)
	}
}

// interrupted draws with something happening during the first segment.
func interrupted(t *testing.T, during func(*Broker, *desktoptest.Sight)) {
	t.Helper()
	b, s, _ := sighted(t)
	s.OnAct = func(*desktoptest.Driver, Action) (Delivery, error) {
		if len(s.Acted) == 1 {
			during(b, s)
		}
		return Delivery{State: "delivered_unverified", Retry: "unsafe"}, nil
	}
	res, err := draw(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Acted) >= 3 || res.Delivery.State != "delivery_uncertain" || !strings.Contains(res.Advice, "of 3 segments") {
		t.Fatalf("acted %d, %+v", len(s.Acted), res)
	}
}

func TestStopEndsADrawingBetweenSegments(t *testing.T) {
	interrupted(t, func(b *Broker, _ *desktoptest.Sight) { _ = b.Stop(agent) })
}

func TestTheUsersInputEndsADrawing(t *testing.T) {
	interrupted(t, func(b *Broker, _ *desktoptest.Sight) { b.System.(*desktoptest.Machine).Idle = 0 })
}

func TestAWindowThatMovedEndsADrawingBeforeTheNextStroke(t *testing.T) {
	b, s, _ := sighted(t)
	s.OnAct = func(*desktoptest.Driver, Action) (Delivery, error) {
		s.Move(Rect{X: 300, Y: 50, Width: 400, Height: 300})
		return Delivery{State: "delivered_unverified", Retry: "unsafe"}, nil
	}
	res, err := draw(t, b)
	if err != nil || len(s.Acted) != 2 || res.Delivery.State != "delivery_uncertain" {
		t.Fatal(len(s.Acted), res, err)
	}
}

func TestAFailedFirstSegmentIsNotDelivered(t *testing.T) {
	b, s, _ := sighted(t)
	s.OnAct = func(*desktoptest.Driver, Action) (Delivery, error) {
		d := Delivery{State: "not_delivered", Retry: "safe"}
		return d, &DriverError{Code: "ACTION_FAILED", Delivery: d}
	}
	if _, err := draw(t, b); codeOf(err) != CodeDriver || len(s.Acted) != 1 {
		t.Fatal(err)
	}
}

func TestASecureFieldThatAppearsEndsADrawingBeforeTheNextStroke(t *testing.T) {
	b, s, _ := sighted(t)
	s.OnAct = func(d *desktoptest.Driver, _ Action) (Delivery, error) {
		field := desktoptest.Ref("textfield", "Password")
		field.States, field.Bounds = []string{"secure"}, &Rect{X: 100, Y: 50, Width: 20, Height: 20}
		d.Tree.Children = append(d.Tree.Children, field)
		return Delivery{State: "delivered_unverified", Retry: "unsafe"}, nil
	}
	res, err := draw(t, b)
	if err != nil || len(s.Acted) != 2 || res.Delivery.State != "delivery_uncertain" {
		t.Fatal(len(s.Acted), res, err)
	}
}
