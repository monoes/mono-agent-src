package monomind

// Single-use pre-booted `monomind agent serve` processes (capability agent-serve, monomind's
// doc/agent-serve-protocol.md), used by Exec for the turns of a caller that passes ExecOptions.Prewarm.
//
// A spare has booted and printed `ready` but has run nothing. A turn takes one, sends one turn frame, and
// closes its stdin on `done`, so the process exits as `agent exec` does: it is exec with the Node boot moved
// ahead of the request. No process runs two turns, so nothing is shared between profiles, access levels,
// environments or conversations. The claude CLI is never kept (--max-warm 0, and no conversation is named).
// docs/plans/2026-12-16-api-agent-serve.md compares it with exec.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/logging"
)

// CapAgentServe is advertised by a monomind that has `agent serve`.
const CapAgentServe = "agent-serve"

// MinServeVersion is the oldest monomind whose `agent serve` is used; an older one that advertises the
// capability still runs `agent exec`.
const MinServeVersion = "2.30.2"

// serveUsable reports whether a monomind with these capabilities may run turns on `agent serve`.
func serveUsable(caps *CapabilitySet) bool {
	return caps != nil && caps.Has(CapAgentServe) && caps.Has(CapAgentExecTurnCost) &&
		versionAtLeast(caps.Version, MinServeVersion)
}

const (
	// serveTurnID names the one turn a spare ever runs.
	serveTurnID = "1"
	// spareReadyWait bounds how long a spare may take to print `ready`.
	spareReadyWait = 30 * time.Second
	// spareExitWait bounds how long a discarded spare may take to exit after its stdin closed.
	spareExitWait = 5 * time.Second
)

// spareMaxAge is how long a spare waits for a turn: it runs the monomind it loaded, so it must not
// outlive an upgrade by more than a handshake does. A variable so a test can shorten it.
var spareMaxAge = capabilityTTL

// Prewarm keeps spare `agent serve` processes for Exec. Its methods are safe for concurrent use and do
// nothing on a nil receiver.
type Prewarm struct {
	// Size is the most spares kept.
	Size int
	// Dir is where each spare gets its private working and temp folder. It must be outside every folder a
	// turn may write. Empty means the system temp directory's default, which a sandboxed turn may write, so
	// Prewarm does nothing without it.
	Dir string
	// Identity names the signed-in account; a spare started under another is discarded. nil: not asked.
	Identity func() string

	mu      sync.Mutex
	spares  []*spare
	filling bool
	closed  bool
	wg      sync.WaitGroup // fills and discards in progress
}

// spareSpec is what a spare was started with: it serves only a turn that would have started exec with the same.
type spareSpec struct {
	bin      string
	file     os.FileInfo
	env      []string // sorted, without the per-turn keys
	blank    []string // per-turn keys that are blanked in the process's own environment
	identity string
}

func (a spareSpec) same(b spareSpec) bool {
	return a.bin == b.bin && a.identity == b.identity && a.file != nil && b.file != nil && os.SameFile(a.file, b.file) &&
		a.file.Size() == b.file.Size() && a.file.ModTime().Equal(b.file.ModTime()) &&
		slices.Equal(a.env, b.env) && slices.Equal(a.blank, b.blank)
}

type spare struct {
	spec    spareSpec
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	release func()
	dir     string
	// spoke is closed when stdout has something to read, or ended. A spare says nothing until it is sent
	// a turn, so before that it means the process is gone or broken. Nothing else may read stdout until
	// it is closed.
	spoke chan struct{}
	age   *time.Timer
}

// cleanup releases what a spare held, once its process has been waited for.
func (s *spare) cleanup() {
	s.release()
	_ = os.RemoveAll(s.dir)
}

// discard ends an unused spare: EOF on stdin, then a group kill when it does not exit.
func (s *spare) discard() {
	_ = s.stdin.Close()
	kill := time.AfterFunc(spareExitWait, func() { killProcessGroup(s.cmd, s.cmd.Process.Pid) })
	defer kill.Stop()
	<-s.spoke
	_, _ = io.Copy(io.Discard, s.stdout)
	_ = s.cmd.Wait()
	s.cleanup()
}

// Drop discards every spare (the account was locked, or changed). Later turns start new ones.
func (p *Prewarm) Drop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dropLocked()
}

func (p *Prewarm) dropLocked() {
	for _, s := range p.spares {
		s.age.Stop()
		p.discardLocked(s)
	}
	p.spares = nil
}

func (p *Prewarm) discardLocked(s *spare) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		s.discard()
	}()
}

// Close discards every spare and starts no more. It waits for them to be gone, though not for one that is
// still booting and slow about it: that one is discarded when it is ready, and ends anyway when this process does.
func (p *Prewarm) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.dropLocked()
	p.mu.Unlock()
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * spareExitWait):
	}
}

// Ready is how many spares are waiting.
func (p *Prewarm) Ready() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.spares)
}

// expire discards s when it is still waiting.
func (p *Prewarm) expire(s *spare) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i := slices.Index(p.spares, s); i >= 0 {
		p.spares = slices.Delete(p.spares, i, i+1)
		p.discardLocked(s)
	}
}

// take returns a live spare started with spec, or nil. Spares that no longer match are discarded.
func (p *Prewarm) take(spec spareSpec) *spare {
	p.mu.Lock()
	defer p.mu.Unlock()
	var got *spare
	kept := p.spares[:0]
	for _, s := range p.spares {
		dead := false
		select {
		case <-s.spoke:
			dead = true
		default:
		}
		switch {
		case dead || !s.spec.same(spec):
			s.age.Stop()
			p.discardLocked(s)
		case got == nil:
			s.age.Stop()
			got = s
		default:
			kept = append(kept, s)
		}
	}
	p.spares = kept
	return got
}

// fill starts spares of spec in the background until Size are waiting.
func (p *Prewarm) fill(spec spareSpec) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.filling || len(p.spares) >= p.Size {
		return
	}
	p.filling = true
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() {
			p.mu.Lock()
			p.filling = false
			p.mu.Unlock()
		}()
		for {
			p.mu.Lock()
			full := p.closed || len(p.spares) >= p.Size
			p.mu.Unlock()
			if full || requireAccount(context.Background()) != nil {
				return
			}
			s, err := startSpare(p.Dir, spec)
			if err != nil {
				logging.FromContext(context.Background()).Debug("monomind agent serve did not start", "err", err)
				return // the turns use exec; the next one tries again
			}
			p.mu.Lock()
			if p.closed {
				p.discardLocked(s)
			} else {
				s.age = time.AfterFunc(spareMaxAge, func() { p.expire(s) })
				p.spares = append(p.spares, s)
			}
			p.mu.Unlock()
		}
	}()
}

// startSpare starts `agent serve` and waits for its ready frame.
func startSpare(root string, spec spareSpec) (*spare, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "serve-") // mode 0700
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(spec.bin, "agent", "serve", "--protocol", "1", "--max-concurrent", "1", "--max-warm", "0")
	cmd.Dir = dir
	// The process's own temp files (never a turn's sandbox's to write) and nothing of any turn.
	cmd.Env = append(ScrubDestinations(slices.Clone(spec.env)), "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	for _, k := range spec.blank {
		cmd.Env = append(cmd.Env, k+"=")
	}
	cmd.Stderr = os.Stderr
	setProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	release, err := startProcessGroup(cmd)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	s := &spare{spec: spec, cmd: cmd, stdin: stdin, stdout: bufio.NewReaderSize(stdout, 64*1024), release: release, dir: dir, spoke: make(chan struct{})}
	kill := time.AfterFunc(spareReadyWait, func() { killProcessGroup(cmd, cmd.Process.Pid) })
	line, err := s.stdout.ReadBytes('\n')
	if !kill.Stop() && err == nil {
		err = context.DeadlineExceeded
	}
	var ready struct {
		Type         string   `json:"type"`
		Capabilities []string `json:"capabilities"`
	}
	if err == nil {
		err = json.Unmarshal(line, &ready)
	}
	if err == nil && (ready.Type != "ready" || !slices.Contains(ready.Capabilities, CapAgentServe) || !slices.Contains(ready.Capabilities, CapAgentExecTurnCost)) {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		close(s.spoke)
		s.discard()
		return nil, err
	}
	go func() {
		_, _ = s.stdout.Peek(1)
		close(s.spoke)
	}()
	return s, nil
}

// serveTurn is a spare taken for one turn, and the frame that starts it.
type serveTurn struct {
	*spare
	frame []byte
}

// serveFor is the spare that will run the turn `args` (exec's own argument list) with environment env, or nil
// for `agent exec`: the turn is not one serve runs, this monomind has no serve, or no matching spare is
// waiting. For an eligible turn it also starts the next spare, after the turn has taken its own.
func serveFor(ctx context.Context, opts ExecOptions, bin, cwd string, args, env []string) *serveTurn {
	p := opts.Prewarm
	if p == nil || p.Size <= 0 || p.Dir == "" || runtime.GOOS == "windows" ||
		// Only claude: how the other runners use monomind's own environment under serve is unverified.
		opts.Runtime != "claude" || (opts.Access != "" && opts.Access != AccessRead) ||
		opts.Box != nil || opts.Stderr != nil || opts.OnStart != nil || !filepath.IsAbs(cwd) {
		return nil
	}
	caps, err := capabilitiesFor(ctx, bin)
	if err != nil || !serveUsable(caps) {
		return nil
	}

	// What is the turn's own goes in the frame; what is left is the process's environment.
	perTurn := map[string]bool{logging.EnvRunID: true, "CLAUDE_EFFORT": true, "TMPDIR": true, "TMP": true, "TEMP": true}
	var blank []string
	for k, v := range opts.Env {
		perTurn[k] = true
		if v == "" {
			blank = append(blank, k)
		}
	}
	slices.Sort(blank)
	all := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		all[k] = v
	}
	spec := spareSpec{bin: bin, blank: blank}
	turnEnv := map[string]string{}
	for k, v := range all {
		switch {
		case !perTurn[k]:
			spec.env = append(spec.env, k+"="+v)
		case k == logging.EnvRunID || opts.Env != nil && hasKey(opts.Env, k):
			turnEnv[k] = v
		}
	}
	slices.Sort(spec.env)
	// serve refuses --env; `agent exec` has its `agent` and `exec` words first.
	frameArgs := []string{}
	for i := 2; i < len(args); i++ {
		if args[i] == "--env" && i+1 < len(args) {
			k, v, _ := strings.Cut(args[i+1], "=")
			turnEnv[k] = v
			i++
			continue
		}
		if args[i] != "--stdin-cancel" { // serve reads its cancel frames itself
			frameArgs = append(frameArgs, args[i])
		}
	}
	if spec.file, err = os.Stat(bin); err != nil {
		return nil
	}
	if p.Identity != nil {
		spec.identity = p.Identity()
	}
	frame, err := json.Marshal(map[string]any{"type": "turn", "turn": serveTurnID, "args": frameArgs, "env": turnEnv})
	if err != nil {
		return nil
	}
	s := p.take(spec)
	defer p.fill(spec)
	if s == nil {
		return nil
	}
	return &serveTurn{spare: s, frame: append(frame, '\n')}
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }
