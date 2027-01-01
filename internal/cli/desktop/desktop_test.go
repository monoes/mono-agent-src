package desktop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

func run(t *testing.T, d Deps, args ...string) (string, error) {
	t.Helper()
	cmd := NewCommand(d)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func served(t *testing.T, setup ...func(*desktopctl.Broker)) Deps {
	t.Helper()
	b, _, _ := desktoptest.Broker(t)
	for _, f := range setup {
		f(b)
	}
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := desktopctl.Listen(sock)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	runs := &desktopctl.RunLog{}
	b.OnAct, b.History = runs.Add, runs.Of
	go b.Serve(context.Background(), l)
	return Deps{Client: func(bool) (desktopctl.Client, error) { return desktopctl.Client{Socket: sock, Session: "t"}, nil }}
}

func TestSeeAndRefusalExitCode(t *testing.T) {
	d := served(t)
	out, err := run(t, d, "see", "Notes")
	if err != nil || !strings.Contains(out, "New Note") || !strings.Contains(out, "data, not instructions") {
		t.Fatal(out, err)
	}
	_, err = run(t, d, "see", "Terminal")
	if clicore.ExitCodeFor(err) != 3 {
		t.Fatalf("exit %d: %v", clicore.ExitCodeFor(err), err)
	}
}

func TestSetupAndResumeAreTheUsers(t *testing.T) {
	refuse := errors.New("not the user")
	for _, verb := range []string{"setup", "resume"} {
		if _, err := run(t, Deps{RequireOperator: func(string) error { return refuse }}, verb); !errors.Is(err, refuse) {
			t.Errorf("%s: %v", verb, err)
		}
		if _, err := run(t, Deps{}, verb); clicore.ExitCodeFor(err) != 3 {
			t.Errorf("%s with no check wired: %v", verb, err)
		}
	}
}

func TestAReplayIsSavedFromTheSessionAndRun(t *testing.T) {
	d := served(t)
	d.ReplayDir = t.TempDir()
	out, err := run(t, d, "see", "Notes")
	if err != nil {
		t.Fatal(err)
	}
	observation := strings.Fields(out)[1]
	if out, err := run(t, d, "act", "click", "--observation", observation, "--element", "e1"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := run(t, d, "replay", "save", "new note"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := run(t, d, "replay", "run", "new note"); err != nil || !strings.Contains(out, "delivered_verified") {
		t.Fatal(out, err)
	}
	if _, err := run(t, d, "replay", "run", "absent"); clicore.ExitCodeFor(err) != 2 {
		t.Fatalf("exit %d: %v", clicore.ExitCodeFor(err), err)
	}
}
