package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestLaunchChecksReportEveryProblemAtOnce(t *testing.T) {
	missing := func(context.Context, string) (string, error) { return "", errors.New("not in the vault") }
	l := &Launcher{Deps: served(t), ReadVault: missing,
		Keeper: func() (int, error) { return 0, errors.New("no host") }}
	_, err := l.Check(context.Background(), desktopctl.Launch{Secrets: []string{"mail"}})
	if err == nil {
		t.Fatal("passed")
	}
	// The test helper has no run grants.
	for _, want := range []string{"nothing was started", "no run grants", "no host", "mail"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}
