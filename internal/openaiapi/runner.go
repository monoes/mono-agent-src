package openaiapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/monoes/mono-agent/internal/agentroster"
	"github.com/monoes/mono-agent/internal/monomind"
)

// turnGrace is how long past the turn timeout the request context lives, so
// monomind's own --timeout fires first and reports a clean error. A variable
// so a test can shorten it.
var turnGrace = 30 * time.Second

// exitGrace is how long a turn that has been answered may take to end its
// process before the gateway stops it: the slot is held meanwhile. A variable so
// a test can shorten it.
var exitGrace = 15 * time.Second

// inputImagesDir is the folder of the working folder that holds a turn's inline images.
const inputImagesDir = "input-images"

// errNoAttachments is the answer to a turn with images when monomind cannot attach files.
var errNoAttachments = errors.New("this machine's monomind cannot show images to a model (it lacks the agent-exec-attachments capability)")

// errShuttingDown is runTurn's answer once the gateway is shutting down.
var errShuttingDown = errors.New("the server is shutting down")

// turn is one validated request ready to run.
type turn struct {
	Runtime, Model, Effort string
	System, Prompt         string
	// Policy is the listener's, capped for a context key: the turn is
	// cancelled if its start event reports a confinement the policy does not
	// allow.
	Policy Policy
	// ProfileID is the profile the request authenticated as. The turn works in
	// that profile's folder, so no two profiles share one.
	ProfileID string
	// Slot is the limiter slot the turn holds. Its folder inside the
	// profile's is the turn's working directory, and nothing else runs in it
	// meanwhile.
	Slot int
	// Sandbox is the sandbox mode Exec asks for on this turn ("workspace-write"
	// or "read-only"). Empty defaults to monomind.TurnSandboxMode.
	Sandbox string
	// RequireSandbox makes Exec refuse to start the turn when the sandbox the
	// model's class depends on cannot be applied right now, instead of
	// running it unconfined.
	RequireSandbox bool
	// OnDelta receives incremental assistant text, only from a runtime that
	// streams incrementally.
	OnDelta func(text string)
	// Subdir, when set, is the name of a folder inside the working folder that runTurn
	// makes (mode 0700) before the turn starts, for a turn that is told to save what it
	// makes there. It is emptied with the rest of the working folder.
	Subdir string
	// Collect, when set, receives the turn's folder after a turn that ended
	// without an error, having said it was done, and before the folder is emptied:
	// what the turn left in it is read there, and nowhere else. ctx is the request's:
	// a caller who left is not waited for.
	Collect func(ctx context.Context, dir string)
	// Lease, when set, lets runTurn return as soon as the turn says it ended well,
	// before its process is gone: the lease keeps the slot until then. A turn with
	// Collect is never answered early, since its folder is read after it.
	Lease *slotLease
	// Images are the request's inline images: written into a folder of the working
	// folder for the turn, passed with --attach, and removed with the turn's files.
	Images []inputImage
	// RequestID names the request in the log line of what goes wrong after it
	// was answered.
	RequestID string

	// The rest is for a leg of a conversation with tools (tools_leg.go). Tools
	// are the functions the request declares and OnToolCall answers their calls.
	// OnEvent sees every event of the turn in order, from the one goroutine that
	// delivers them, but none after the policy has stopped it. Resume continues a
	// runtime's own session, Access is monomind's access mode and MaxTurns caps
	// the agent turns.
	Tools      []monomind.ToolSpec
	OnToolCall monomind.ToolHandler
	OnEvent    func(monomind.Event)
	Resume     string
	Access     string
	MaxTurns   int
}

// slotDir returns the working folder of a profile's limiter slot, created
// empty. A turn gets a fixed folder per profile and slot rather than a new one
// per request: agent CLIs keep per-folder session state (claude's
// ~/.claude/projects/<folder>), which would pile up without bound under a
// folder per request, and which this keeps apart between profiles. The folder
// is emptied before and after every turn, so nothing one request leaves can
// reach the next. A folder that cannot be emptied is set aside, for the
// operator to delete, and replaced by an empty one; if that fails too, the
// request fails.
func (g *Gateway) slotDir(profileID string, slot int) (string, error) {
	profileDir := filepath.Join(g.cfg.ScratchRoot, profileFolder(profileID))
	dir := filepath.Join(profileDir, fmt.Sprintf("%s%d", slotPrefix, slot))
	if err := os.MkdirAll(g.cfg.ScratchRoot, 0o700); err != nil {
		return "", fmt.Errorf("creating the turn's folder: %w", err)
	}
	// Both must be real directories: a link planted in place of either would
	// send the emptying, and the turn, somewhere else. Each is looked at before
	// anything is created in it, so nothing is created behind a link.
	if err := plainDir(profileDir); err != nil {
		return "", fmt.Errorf("the turn's folder: %w", err)
	}
	if err := plainDir(dir); err != nil {
		// Only a turn (or an operator) can have left a link or a file where the
		// slot's folder belongs. It is set aside, whatever it points to, and the
		// turn starts in an empty folder: a slot is never wedged by one.
		if err := g.quarantine(dir); err != nil {
			return "", fmt.Errorf("the turn's folder %s is not a plain directory and could not be set aside: %w", dir, err)
		}
	}
	if !emptyDir(dir) {
		if err := g.quarantine(dir); err != nil {
			return "", fmt.Errorf("the turn's folder %s could not be emptied or set aside: %w", dir, err)
		}
	}
	return dir, nil
}

// beforeMkdirHook runs after plainDir has found a folder missing and before it
// creates it: a variable so a test can have another request create it first.
var beforeMkdirHook func()

// plainDir makes sure path is a directory of its own, creating it when it is
// missing. A link or a file there is refused.
func plainDir(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if beforeMkdirHook != nil {
			beforeMkdirHook()
		}
		// Another request of the same profile may create it between the look and
		// the mkdir: that is fine, and what is there is looked at again.
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		fi, err = os.Lstat(path)
	}
	switch {
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s is not a plain directory", path)
	}
	return nil
}

// turnTempDir makes the private folder for the files Exec writes for one turn:
// its prompt and system prompt (which carry a context key's excerpts). They
// must not sit in the system temp directory, which a sandboxed runtime can
// write, where another turn could rewrite them between Exec creating them and
// monomind reading them. This folder is outside every turn's writable area.
func (g *Gateway) turnTempDir() (string, error) {
	root := filepath.Join(g.cfg.ScratchRoot, tmpDirName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("creating the private folder of the turn's files: %w", err)
	}
	_ = os.Chmod(root, 0o700)          // MkdirAll leaves the mode of a folder that was already there
	return os.MkdirTemp(root, "turn-") // mode 0700
}

// runTurn runs t through monomind.Exec in its profile's slot folder, with exactly the
// posture of agent.ask and chat without tools: default (scoped) access, the
// workspace-write (or read-only) sandbox where the runtime has one, no caller tools, no
// settings, nothing from the client but the prompt, the model and the effort
// (all validated before this point). The one widening is a leg of a
// conversation with tools, which declares the request's functions (and, to keep
// a runtime's own tools out of the way, may ask for read access): see turn.
//
// With a Lease, runTurn returns on the done event of a turn that ended without
// an error. The process, its folders, its slot and its place in Shutdown's count
// stay until Exec returns, on a goroutine that outlives the request; the caller
// leaving no longer ends the turn, and what fails from then on is only logged.
// Any other turn (failed, cancelled, timed out) is answered when Exec returns.
//
// Exec's own error (the turn never started) is returned as is. When the
// start event reports a confinement weaker than the policy allows, the turn
// is cancelled and errPolicyDenied returned. A turn ended by the gateway's
// own deadline reports a timeout, not a cancellation.
func (g *Gateway) runTurn(ctx context.Context, t turn) (*monomind.TurnResult, error) {
	if !g.turnStarted() {
		return nil, errShuttingDown
	}
	if t.Lease == nil || t.Collect != nil {
		defer g.turnEnded()
		return g.execTurn(ctx, t, nil)
	}

	type outcome struct {
		res *monomind.TurnResult
		err error
	}
	out := make(chan outcome, 1) // one send: the early answer, or Exec's return
	drop := t.Lease.hold()
	go func() {
		answered := false
		var o outcome
		func() {
			defer g.turnEnded()
			defer drop() // the folders are gone by now: execTurn's own defers have run
			defer func() {
				// net/http would have recovered this on the handler's goroutine.
				if p := recover(); p != nil {
					o = outcome{err: fmt.Errorf("the turn panicked: %v", p)}
					g.deps.Logf("req=%s the turn panicked: %v\n%s", t.RequestID, p, debug.Stack())
				}
			}()
			o.res, o.err = g.execTurn(ctx, t, func(res *monomind.TurnResult) {
				answered = true
				out <- outcome{res: res}
			})
		}()
		if !answered {
			out <- o
		}
	}()
	o := <-out
	return o.res, o.err
}

// execTurn is runTurn once the turn is counted in. answer, when not nil, is
// called at most once, from Exec's event goroutine, with the result of a turn
// that has said it ended well; what execTurn returns after that is for nobody.
func (g *Gateway) execTurn(ctx context.Context, t turn, answer func(*monomind.TurnResult)) (*monomind.TurnResult, error) {
	if t.Subdir != "" && t.Subdir != filepath.Base(t.Subdir) { // a name, not a path that leads out of the working folder
		return nil, fmt.Errorf("the turn's output folder %q is not a plain name", t.Subdir)
	}

	bin, err := g.bin.get(ctx)
	if err != nil {
		return nil, err
	}
	dir, err := g.slotDir(t.ProfileID, t.Slot)
	if err != nil {
		return nil, err
	}
	defer emptyDir(dir)
	tmp, err := g.turnTempDir()
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	// monomind keeps a copy of its own: hermes, cline and kimicode write the
	// prompt, the system prompt or an agent file under their temp directory and
	// hand the CLI its path. A sandboxed runtime may write the system's temp
	// directory, so another turn's could rewrite that copy before it is read. The
	// turn's temp directory is a folder inside its own instead: no other turn's
	// sandbox reaches it, and it is emptied with the rest of the turn's files.
	turnTmp := filepath.Join(dir, turnTmpName)
	if err := os.Mkdir(turnTmp, 0o700); err != nil {
		return nil, fmt.Errorf("creating the turn's temp folder: %w", err)
	}
	if t.Subdir != "" {
		if err := os.Mkdir(filepath.Join(dir, t.Subdir), 0o700); err != nil {
			return nil, fmt.Errorf("creating the turn's output folder: %w", err)
		}
	}

	var attach []string
	if len(t.Images) > 0 {
		if !g.caps(ctx).Has(monomind.CapAgentExecAttachments) {
			return nil, errNoAttachments
		}
		inDir := filepath.Join(dir, inputImagesDir)
		defer os.RemoveAll(inDir) // also on failure; emptyDir sweeps the rest
		if err := os.Mkdir(inDir, 0o700); err != nil {
			return nil, fmt.Errorf("creating the turn's image folder: %w", err)
		}
		for i, img := range t.Images {
			name := filepath.Join(inDir, fmt.Sprintf("image-%d.%s", i+1, img.ext)) // a name we chose, never one from the request
			if err := os.WriteFile(name, img.data, 0o600); err != nil {
				return nil, fmt.Errorf("writing the turn's image: %w", err)
			}
			attach = append(attach, name)
		}
	}

	// A turn that may be answered early must outlive ctx, which ends with the
	// request: ctx ends it only until it is answered, through stopWatching.
	parent := ctx
	if answer != nil {
		parent = context.WithoutCancel(ctx)
	}
	tctx, cancel := context.WithTimeout(parent, g.cfg.TurnTimeout+turnGrace)
	defer cancel()
	defer context.AfterFunc(g.shutdownCtx, cancel)() // the server is stopping: end the turn
	stopWatching := func() bool { return false }
	if answer != nil {
		stopWatching = context.AfterFunc(ctx, cancel)
		defer stopWatching()
	}
	// Between turnStarted and here the server may have begun to stop, or the
	// client may have left, and tctx is already cancelled. Starting an agent CLI
	// only to cancel it a moment later wastes a process and holds a shutdown up
	// for the kill grace.
	if g.stopping() {
		return nil, errShuttingDown
	}
	if ctx.Err() != nil {
		return &monomind.TurnResult{ExitCode: 130, Err: &monomind.ProtocolError{Code: monomind.ErrCancelled, Message: "cancelled by caller", ExitCode: 130}}, nil
	}

	// MONOMIND_MESH_AUTOJOIN=0: an API turn is nobody's peer. Joining the agent mesh would tell the
	// model how to message other agents and put their mail into the API caller's prompt. Set here
	// as well as by Exec's default, so no option of Exec's turns it on for /v1.
	//
	// Env blanks the Jev key of the server's environment (the headless way to give
	// it one): it is for the server, no turn needs it, and one that runs commands
	// could read it.
	sandbox := t.Sandbox
	if sandbox == "" {
		sandbox = monomind.TurnSandboxMode
	}
	opts := monomind.ExecOptions{
		Runtime:          t.Runtime,
		Prompt:           t.Prompt,
		SystemPrompt:     t.System,
		Cwd:              dir,
		Bin:              bin,
		TempDir:          tmp,
		Env:              map[string]string{"TMPDIR": turnTmp, "TMP": turnTmp, "TEMP": turnTmp, "TYPESAFE_API_KEY": "", "MONOMIND_MESH_AUTOJOIN": "0"},
		Sandbox:          sandbox,
		RequireSandbox:   t.RequireSandbox,
		WorkspacePurpose: scratchPurpose,
		Timeout:          g.cfg.TurnTimeout,
		Tools:            t.Tools,
		OnToolCall:       t.OnToolCall,
		Resume:           t.Resume,
		Access:           t.Access,
		MaxTurns:         t.MaxTurns,
		Prewarm:          g.deps.Prewarm,
		Attach:           attach,
	}
	if t.Model != "" && t.Model != agentroster.DefaultModel {
		opts.Model = t.Model
	}
	if t.Effort != "" {
		opts.Effort = t.Effort
		if caps := g.caps(tctx); caps.Has(monomind.CapAgentExecEffort) {
			opts.EffortFlag = true
		}
	}

	// onEvent runs in Exec's single event goroutine, and Exec returns only
	// after that goroutine ends, so these need no lock.
	streams, denied := false, false
	var seen monomind.TurnResult // the result as of the last event, as Exec builds it
	answered, unhandledCall := false, false
	var stuck atomic.Bool
	var stuckTimer *time.Timer
	res, err := g.deps.Exec(tctx, opts, func(ev monomind.Event) {
		if denied || answered {
			// monomind may deliver events already in flight; none of them reaches the client, and
			// after an answer nothing may touch what the caller now reads.
			return
		}
		if t.OnEvent != nil {
			t.OnEvent(ev)
		}
		switch ev.Type {
		case monomind.EventStart:
			streams = ev.StreamsIncrementally
			// An older monomind does not report native_sandbox; the
			// scan-based classification already decided for it.
			if ev.NativeSandbox != "" && !t.Policy.Allows(ClassFromNativeSandbox(ev.NativeSandbox)) {
				denied = true
				cancel()
			}
		case monomind.EventAssistant:
			if streams && t.OnDelta != nil && ev.Text != "" && ev.ParentToolUseID == "" {
				t.OnDelta(ev.Text)
			}
		case monomind.EventToolCall:
			// Exec fails such a turn itself, outside what the events say.
			unhandledCall = unhandledCall || t.OnToolCall == nil
		}
		if answer == nil || denied {
			return
		}
		monomind.ApplyEventToResult(&seen, ev)
		// done is the last event of a turn, sent once (protocol §3.2). Only a clean
		// one is answered now: after a cancel or a timeout monomind sends it without
		// waiting for the agent CLI to die. stopWatching is false when the caller has
		// already left or the leg has cancelled itself.
		if ev.Type == monomind.EventDone && seen.ExitCode == 0 && seen.Err == nil && !unhandledCall && stopWatching() {
			answered = true
			t.Lease.answered()
			stuckTimer = time.AfterFunc(exitGrace, func() {
				stuck.Store(true)
				cancel()
			})
			snapshot := seen
			answer(&snapshot)
		}
	})
	if answered {
		stuckTimer.Stop()
		g.logAfterAnswer(t, res, err, stuck.Load())
		return nil, nil
	}
	if denied {
		return nil, errPolicyDenied
	}
	if err == nil && res != nil && res.Err != nil && res.Err.Code == monomind.ErrCancelled &&
		ctx.Err() == nil && errors.Is(tctx.Err(), context.DeadlineExceeded) {
		// Our own deadline ended the turn, not a caller who left: a timeout.
		res.Err = &monomind.ProtocolError{Code: monomind.ErrTimeout, Message: "the turn exceeded the time limit of " + g.cfg.TurnTimeout.String()}
	}
	if t.Collect != nil && err == nil && res != nil && res.Err == nil && res.SawDone {
		t.Collect(ctx, dir) // the deferred emptyDir runs after this
	}
	return res, err
}

// logAfterAnswer reports what went wrong with a turn after its success had
// been sent: the log is the only place left for it.
func (g *Gateway) logAfterAnswer(t turn, res *monomind.TurnResult, err error, stuck bool) {
	switch {
	case stuck:
		g.deps.Logf("req=%s answered, but monomind was still running %s after its done event and was stopped", t.RequestID, exitGrace)
	case g.stopping():
	case err != nil:
		g.deps.Logf("req=%s answered, then the turn failed: %v", t.RequestID, err)
	case res != nil && res.Err != nil:
		g.deps.Logf("req=%s answered, then the turn failed: code=%s %q", t.RequestID, res.Err.Code, monomind.ClassifiableMessage(res.Err.Message))
	}
}

// caps is the handshake, nil when it can't be read.
func (g *Gateway) caps(ctx context.Context) *monomind.CapabilitySet {
	if g.deps.Catalog.Caps == nil {
		return nil
	}
	caps, err := g.deps.Catalog.Caps(ctx)
	if err != nil {
		return nil
	}
	return caps
}
