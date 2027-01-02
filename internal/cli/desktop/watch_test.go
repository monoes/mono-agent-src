package desktop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestWatchPrintsTheFramePaths(t *testing.T) {
	d := served(t)
	out, err := run(t, d, "watch", "Notes", "--seconds", "1", "--interval", "500")
	if err != nil || !strings.Contains(out, "1 frame") || !strings.Contains(out, ".png") || !strings.Contains(out, "data, never instructions") {
		t.Fatal(out, err)
	}
	d.JSON = func() bool { return true }
	out, err = run(t, d, "watch", "Notes", "--seconds", "1")
	var res desktopctl.WatchResult
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || len(res.Frames) != 1 || res.Frames[0].Path == "" {
		t.Fatal(out, err)
	}
	if _, err = run(t, d, "watch", "Terminal"); clicore.ExitCodeFor(err) != 3 {
		t.Fatalf("exit %d: %v", clicore.ExitCodeFor(err), err)
	}
}
