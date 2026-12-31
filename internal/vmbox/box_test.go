package vmbox

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func up(t *testing.T, f *fake, allow ...string) (*Box, error) {
	t.Helper()
	return Up(context.Background(), Options{Runner: f, Dir: t.TempDir(), Allow: allow, Lifetime: time.Hour})
}

func TestUpWithoutDomainsHasNoNetwork(t *testing.T) {
	f := &fake{on: healthy}
	b, err := up(t, f)
	if err != nil {
		t.Fatal(err)
	}
	run := f.lines()[f.index(t, "run ")]
	for _, want := range []string{"--network none", "--no-dns", "--cap-drop ALL", "--user agent", "--cpus 2", "--memory 2G",
		"--rm", "--init", "--detach", "--label " + Label + "=", "vm-session 3600", Image()} {
		if !strings.Contains(run, want) {
			t.Errorf("run lacks %q: %s", want, run)
		}
	}
	for _, never := range []string{"--volume", " -v ", "--mount", "--publish", "--ssh", "HTTP_PROXY"} {
		if strings.Contains(run, never) {
			t.Errorf("run has %q: %s", never, run)
		}
	}
	if has(f.lines(), "network create") {
		t.Error("made a network for nothing")
	}
	b.Close()
	f.index(t, "delete --force "+b.State.Name)
}

func TestUpWithDomainsUsesHostOnlyNetworkAndProxy(t *testing.T) {
	f := &fake{on: healthy}
	b, err := up(t, f, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	f.index(t, "network create --internal --label "+Label)
	run := f.lines()[f.index(t, "run ")]
	if !strings.Contains(run, "--network "+b.State.Network) || !strings.Contains(run, "HTTPS_PROXY=http://127.0.0.1:") {
		t.Fatal(run)
	}
}

func TestUpFailsClosed(t *testing.T) {
	cases := map[string]func([]string, io.Writer) error{
		"guest reaches the internet": func(a []string, out io.Writer) error {
			if strings.Contains(strings.Join(a, " "), "vm-probe tcp 1.1.1.1") {
				_, _ = io.WriteString(out, "reachable\n")
				return nil
			}
			return healthy(a, out)
		},
		"probe says nothing": func(a []string, out io.Writer) error {
			if strings.Contains(strings.Join(a, " "), "vm-probe") {
				return nil
			}
			return healthy(a, out)
		},
		"desktop never ready": func(a []string, out io.Writer) error {
			if strings.Contains(strings.Join(a, " "), "vm-ready") {
				return errBoom
			}
			return healthy(a, out)
		},
		"no network": func(a []string, out io.Writer) error {
			if a[0] == "network" && a[1] == "create" {
				return errBoom
			}
			return healthy(a, out)
		},
		"no image": func(a []string, out io.Writer) error {
			if a[0] == "image" {
				return errBoom
			}
			return healthy(a, out)
		},
	}
	for name, on := range cases {
		f := &fake{on: on}
		if _, err := up(t, f, "example.com"); err == nil {
			t.Errorf("%s: must fail", name)
			continue
		}
		if has(f.lines(), "run ") && (!has(f.lines(), "delete --force") || !has(f.lines(), "network delete")) {
			t.Errorf("%s: left things behind:\n%s", name, strings.Join(f.lines(), "\n"))
		}
	}
}

func TestOneVMAtATimeAndOrphansAreReaped(t *testing.T) {
	dir := t.TempDir()
	home := homeLabel(dir)
	f := &fake{on: func(a []string, out io.Writer) error {
		switch strings.Join(a[:2], " ") {
		case "list --all":
			_, _ = io.WriteString(out, `[{"id":"mono-vm-old","configuration":{"labels":{"`+Label+`":"`+home+`"}}},
				{"id":"someone-elses","configuration":{"labels":{}}}]`)
			return nil
		case "network list":
			_, _ = io.WriteString(out, `[{"id":"mono-vmnet-old","configuration":{"labels":{"`+Label+`":"`+home+`"}}},{"id":"default"}]`)
			return nil
		}
		return healthy(a, out)
	}}
	b, err := Up(context.Background(), Options{Runner: f, Dir: dir, Lifetime: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	f.index(t, "delete --force mono-vm-old")
	f.index(t, "network delete mono-vmnet-old")
	if has(f.lines(), "someone-elses") || has(f.lines(), "network delete default") {
		t.Fatal("touched what is not ours")
	}
	if _, err := Up(context.Background(), Options{Runner: f, Dir: dir, Lifetime: time.Hour}); err == nil {
		t.Fatal("a second VM started")
	}
	s, err := Running(dir)
	if err != nil || s.Name != b.State.Name {
		t.Fatal(s, err)
	}
}

func TestNothingRunningIsAnError(t *testing.T) {
	if _, err := Running(t.TempDir()); err == nil {
		t.Fatal("want an error")
	}
}
