package chat

import (
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
)

func TestTurnProcessesAreReportedAfterTheyAreRecorded(t *testing.T) {
	refused := errors.New("not recorded")
	var fail bool
	l := &execLauncher{onProcess: func(string, string, string, int, string, bool) error {
		if fail {
			return refused
		}
		return nil
	}}
	var seen []int
	OnTurnProcess(&coderhost.Host{L: &gatedLauncher{inner: l}}, func(_, _ string, pid int) { seen = append(seen, pid) })
	if err := l.onProcess("p", "c", "t", 7, "s", false); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := l.onProcess("p", "c", "t", 8, "s", false); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != 7 {
		t.Fatal(seen)
	}
}

func TestTheBossIsToldHowToUseADesktopGrant(t *testing.T) {
	for _, want := range []string{"without asking anyone", "desktop_lend", "skip that item", "Without such a grant"} {
		if !strings.Contains(bossSystemPrompt(), want) {
			t.Errorf("missing %q", want)
		}
	}
}
