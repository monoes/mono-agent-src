//go:build !windows

package monomind

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// serveStub is a monomind that runs `agent serve` and `agent exec`, and logs what it was asked. mode decides
// what a served turn does.
type serveStub struct {
	bin, log, mode, ver string
	p                   *Prewarm
	cwd, tmp            string
}

func newServeStub(t *testing.T, caps ...string) *serveStub {
	t.Helper()
	ResetCapabilityCache()
	t.Cleanup(ResetCapabilityCache)
	dir := t.TempDir()
	s := &serveStub{bin: filepath.Join(dir, "monomind"), log: filepath.Join(dir, "log"), mode: filepath.Join(dir, "mode"),
		cwd: t.TempDir(), tmp: t.TempDir(), ver: "2.30.2"}
	all := append([]string{"agent-exec", "agent-scan", "org-json-v1"}, caps...)
	list, _ := json.Marshal(all)
	script := `#!/bin/sh
result() { echo "{\"v\":1,\"type\":\"result\",\"text\":\"$1\",\"cost_usd\":0.5,\"turn\":\"1\"}"; echo '{"v":1,"type":"done","exit_code":0,"turn":"1"}'; }
case "$1 $2" in
"--version --json") echo '{"v":1,"version":"` + s.ver + `","capabilities":` + string(list) + `}' ;;
"agent serve")
  echo "serve tmp=$TMPDIR key=${TYPESAFE_API_KEY-unset} mark=${STUB_MARK-unset} args=$*" >> '` + s.log + `'
  echo '{"v":1,"type":"ready","version":"2.30.0","capabilities":` + string(list) + `}'
  IFS= read -r line || { echo "discarded" >> '` + s.log + `'; exit 0; }
  echo "turn $line" >> '` + s.log + `'
  case "$(cat '` + s.mode + `' 2>/dev/null)" in
  silent) exit 0 ;;
  hang) IFS= read -r next; echo "got $next" >> '` + s.log + `'; echo '{"v":1,"type":"done","exit_code":130,"turn":"1"}' ;;
  *) result served; while IFS= read -r next; do :; done ;;
  esac
  echo "exited" >> '` + s.log + `' ;;
"agent exec") echo "exec args=$*" >> '` + s.log + `'; result executed ;;
esac
`
	if err := os.WriteFile(s.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s.p = &Prewarm{Size: 1, Dir: t.TempDir()}
	t.Cleanup(s.p.Close)
	return s
}

func serveCaps() []string { return []string{CapAgentServe, CapAgentExecTurnCost} }

func (s *serveStub) opts() ExecOptions {
	return ExecOptions{Runtime: "claude", Prompt: "hi", Bin: s.bin, Cwd: s.cwd, TempDir: s.tmp, Prewarm: s.p,
		Env: map[string]string{"TMPDIR": s.tmp, "TYPESAFE_API_KEY": ""}}
}

func (s *serveStub) run(t *testing.T, o ExecOptions) *TurnResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := Exec(ctx, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (s *serveStub) logged(prefix string) []string {
	b, _ := os.ReadFile(s.log)
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiting for %s", what)
		}
	}
}

// warmUp runs the first turn (on exec) and waits for the spare it leaves behind.
func (s *serveStub) warmUp(t *testing.T) {
	t.Helper()
	if res := s.run(t, s.opts()); res.ResultText != "executed" {
		t.Fatalf("first turn: %q", res.ResultText)
	}
	waitUntil(t, "a spare", func() bool { return s.p.Ready() == 1 })
}

func TestServeTurn(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "secret")
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	o := s.opts()
	o.Effort = "low" // without EffortFlag it travels as --env, which serve refuses
	res := s.run(t, o)
	if res.ResultText != "served" || res.ExitCode != 0 || res.Err != nil || !res.SawDone || res.CostUSD != 0.5 {
		t.Fatalf("served turn: %+v %v", res, res.Err)
	}
	// Exec returned after the process was gone.
	if len(s.logged("exited")) != 1 {
		t.Fatalf("the served process had not exited: %v", s.logged(""))
	}
	start := s.logged("serve ")[0]
	if !strings.Contains(start, "tmp="+s.p.Dir) || !strings.Contains(start, "key= ") || !strings.Contains(start, "--max-concurrent 1 --max-warm 0") {
		t.Errorf("spare started as %q", start)
	}
	var frame struct {
		Turn string            `json:"turn"`
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
		Conv *string           `json:"conversation"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(s.logged("turn ")[0], "turn ")), &frame); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(frame.Args, " ")
	if frame.Conv != nil || strings.Contains(joined, "--env") || frame.Args[0] != "--runtime" ||
		!strings.Contains(joined, "--cwd "+s.cwd) || !strings.Contains(joined, "--tools none") {
		t.Errorf("turn args %q conversation %v", joined, frame.Conv)
	}
	if v, ok := frame.Env["TYPESAFE_API_KEY"]; !ok || v != "" || frame.Env["TMPDIR"] != s.tmp || frame.Env["CLAUDE_EFFORT"] != "low" {
		t.Errorf("turn env %v", frame.Env)
	}
	// Each process runs one turn: the next turn has its own.
	waitUntil(t, "the next spare", func() bool { return s.p.Ready() == 1 })
	if res := s.run(t, s.opts()); res.ResultText != "served" {
		t.Fatalf("third turn: %q", res.ResultText)
	}
	if got := len(s.logged("turn ")); got != 2 {
		t.Errorf("turn frames = %d", got)
	}
	waitUntil(t, "the third spare", func() bool { return len(s.logged("serve ")) == 3 })
}

func TestServeNeedsTheCapability(t *testing.T) {
	s := newServeStub(t, CapAgentExecTurnCost)
	for range 2 {
		if res := s.run(t, s.opts()); res.ResultText != "executed" {
			t.Fatalf("%q", res.ResultText)
		}
	}
	s.p.Close()
	if got := s.logged("serve "); len(got) != 0 {
		t.Fatalf("serve started without the capability: %v", got)
	}
}

func TestServeLeavesOtherTurnsToExec(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	for name, change := range map[string]func(*ExecOptions){
		"runtime":     func(o *ExecOptions) { o.Runtime = "codex" },
		"full access": func(o *ExecOptions) { o.Access = AccessFull },
		"own stderr":  func(o *ExecOptions) { o.Stderr = os.Stderr },
		"pid binding": func(o *ExecOptions) { o.OnStart = func(int) {} },
		"no prewarm":  func(o *ExecOptions) { o.Prewarm = nil },
	} {
		o := s.opts()
		change(&o)
		if res := s.run(t, o); res.ResultText != "executed" {
			t.Errorf("%s: %q", name, res.ResultText)
		}
	}
	if s.p.Ready() != 1 {
		t.Errorf("the spare was touched")
	}
}

// A spare serves only a turn that exec would have started the same way.
func TestServeDiscardsAStaleSpare(t *testing.T) {
	who := "a"
	for name, change := range map[string]func(t *testing.T, s *serveStub){
		"environment": func(t *testing.T, s *serveStub) { t.Setenv("STUB_MARK", "new") },
		"account":     func(t *testing.T, s *serveStub) { who = "b" },
		"binary": func(t *testing.T, s *serveStub) {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(s.bin, later, later); err != nil {
				t.Fatal(err)
			}
		},
		"age": func(t *testing.T, s *serveStub) { s.p.expire(s.p.spares[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			who = "a"
			s := newServeStub(t, serveCaps()...)
			s.p.Identity = func() string { return who }
			s.warmUp(t)
			change(t, s)
			if res := s.run(t, s.opts()); res.ResultText != "executed" {
				t.Fatalf("%q", res.ResultText)
			}
			waitUntil(t, "the discard", func() bool { return len(s.logged("discarded")) == 1 })
		})
	}
}

func TestServeDeadSpareFallsBack(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	sp := s.p.spares[0]
	_ = sp.cmd.Process.Kill()
	<-sp.spoke
	if res := s.run(t, s.opts()); res.ResultText != "executed" {
		t.Fatalf("%q", res.ResultText)
	}
}

// A turn whose frame was sent may have run: silence fails it, and nothing runs it again.
func TestServeSilentExitFailsAndIsNotRerun(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	if err := os.WriteFile(s.mode, []byte("silent"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := s.run(t, s.opts())
	if res.Err == nil || res.Err.Code != ErrRunnerError || res.ExitCode == 0 {
		t.Fatalf("result %+v %v", res, res.Err)
	}
	if got := len(s.logged("exec ")); got != 1 {
		t.Fatalf("exec ran %d times, want only the first turn", got)
	}
}

func TestServeCancelSendsAFrame(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	if err := os.WriteFile(s.mode, []byte("hang"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for len(s.logged("turn ")) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	o := s.opts()
	o.Access = AccessRead // exec would be sent SIGTERM at once; serve must get the frame instead
	res, err := Exec(ctx, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 130 {
		t.Fatalf("exit %d %v", res.ExitCode, res.Err)
	}
	got := s.logged("got ")
	if len(got) != 1 || got[0] != `got {"v":1,"type":"cancel","turn":"1"}` || len(s.logged("exited")) != 1 {
		t.Fatalf("log: %v", s.logged(""))
	}
}

func TestServeLockedAccountDropsSpares(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	locked := errors.New("locked")
	SetAccountGate(func(context.Context) error { return locked })
	t.Cleanup(func() { SetAccountGate(nil) })
	if _, err := Exec(context.Background(), s.opts(), nil); !errors.Is(err, locked) {
		t.Fatalf("err = %v", err)
	}
	if s.p.Ready() != 0 {
		t.Fatal("a spare stayed")
	}
	waitUntil(t, "the discard", func() bool { return len(s.logged("discarded")) == 1 })
}

func TestPrewarmCloseEndsSpares(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.warmUp(t)
	s.p.Close()
	if s.p.Ready() != 0 || len(s.logged("discarded")) != 1 {
		t.Fatalf("after Close: %d ready, log %v", s.p.Ready(), s.logged(""))
	}
	if left, _ := os.ReadDir(s.p.Dir); len(left) != 0 {
		t.Errorf("folders left: %v", left)
	}
	if res := s.run(t, s.opts()); res.ResultText != "executed" || s.p.Ready() != 0 {
		t.Errorf("after Close: %q", res.ResultText)
	}
}

func TestServeVersionGate(t *testing.T) {
	for ver, serves := range map[string]bool{"2.30.1": false, "2.29.9": false, "2.30.2": true, "2.30.10": true, "2.31.0": true, "3.0.0": true, "2.30.2-rc.1": true} {
		if got := serveUsable(NewCapabilitySet(ver, serveCaps()...)); got != serves {
			t.Errorf("%s: serveUsable=%v, want %v", ver, got, serves)
		}
	}
	if serveUsable(NewCapabilitySet("2.30.2", CapAgentExecTurnCost)) || serveUsable(nil) {
		t.Error("serve usable without the capability")
	}
}

// An old monomind that advertises agent-serve runs every turn on exec, silently and without starting serve.
func TestServeOldMonomindFallsBackToExec(t *testing.T) {
	s := newServeStub(t, serveCaps()...)
	s.ver = "2.30.1"
	// the stub script embeds the version at creation, so rebuild it
	b, _ := os.ReadFile(s.bin)
	os.WriteFile(s.bin, []byte(strings.ReplaceAll(string(b), `"version":"2.30.2"`, `"version":"2.30.1"`)), 0o755)
	for range 2 {
		if res := s.run(t, s.opts()); res.ResultText != "executed" {
			t.Fatalf("%q", res.ResultText)
		}
	}
	s.p.Close()
	if got := s.logged("serve "); len(got) != 0 {
		t.Fatalf("serve started on a too-old monomind: %v", got)
	}
}

// A served turn is cancelled by serve's own frame: the flag is `agent exec`'s.
func TestServeTurnOmitsStdinCancel(t *testing.T) {
	s := newServeStub(t, append(serveCaps(), "exec-stdin-cancel")...)
	s.warmUp(t)
	if res := s.run(t, s.opts()); res.ResultText != "served" {
		t.Fatalf("second turn: %q", res.ResultText)
	}
	if exec, turn := s.logged("exec ")[0], s.logged("turn ")[0]; !strings.Contains(exec, "--stdin-cancel") || strings.Contains(turn, "--stdin-cancel") {
		t.Errorf("exec %q\nserved %q", exec, turn)
	}
}
