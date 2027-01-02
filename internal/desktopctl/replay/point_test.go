package replay

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestAPointOrAStrokeIsNotSaved(t *testing.T) {
	for _, action := range []string{desktopctl.ActClick, desktopctl.ActDraw} {
		_, err := FromRun("x", []desktopctl.Performed{{App: "Notes", Action: action, ByPoint: true,
			Delivery: desktopctl.Delivery{State: "delivered_verified"}}}, Options{})
		if err == nil || !strings.Contains(err.Error(), "point of a screenshot") {
			t.Fatal(action, err)
		}
	}
}
