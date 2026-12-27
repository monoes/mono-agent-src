// wails-app: the start form of the open-ended chat mode
//
// The start form of the open-ended chat mode: the preview of a charter, the start the person approves with one button
// (and the native dialog), and the entry screen's availability. They are the CLI's own verbs (`doomsday render`, `start`,
// `probe`): the app holds no authority. The charter goes to the CLI on stdin, the phrase as --gui-phrase (the app derives
// it from the preview's facts; the person types nothing; the CLI derives it again from the charter it rendered and
// compares), and the chat as --chat. The argv is fixed here
// (doomsdayCharterArgv); nothing the page sends is a flag.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

const (
	// doomsdayCharterMax mirrors the CLI's charter cap.
	doomsdayCharterMax = 1 << 20
	// doomsdayPhraseMax bounds a typed phrase (the mission pursuit start still takes one; the open start types none): the real one is about 45 characters.
	doomsdayPhraseMax = 200
	// doomsdayRenderTimeout and doomsdayStartTimeout cover the real containment probe, which on Windows and macOS runs
	// its host checks (up to about 30 seconds) before anything is shown or created.
	// doomsdayProbeGrace is how long a timed-out preview, probe or start has to end after SIGTERM before it is killed.
	doomsdayProbeGrace = 8 * time.Second
	// doomsdayRenderPerMinute bounds previews per profile: each runs the real containment probe.
	doomsdayRenderPerMinute = 10
)

// The timeouts are variables so a test can shorten them.
var (
	doomsdayRenderTimeout = 2 * time.Minute
	doomsdayStartTimeout  = 3 * time.Minute
)

// renderLimiter allows doomsdayRenderPerMinute previews per profile in any minute.
type renderLimiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

var doomsdayRenders renderLimiter

// doomsdayRenderMu keeps previews one at a time: each runs the real containment probe.
var doomsdayRenderMu sync.Mutex

func (l *renderLimiter) reset() { l.mu.Lock(); l.seen = nil; l.mu.Unlock() }

func (l *renderLimiter) allow(profile string) bool {
	now := doomsdayNow()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string][]time.Time{}
	}
	recent := l.seen[profile][:0:0]
	for _, t := range l.seen[profile] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= doomsdayRenderPerMinute {
		l.seen[profile] = recent
		return false
	}
	l.seen[profile] = append(recent, now)
	return true
}

// doomsdayStartMu keeps two starts from running at once; a second click while one runs is refused, not queued.
var doomsdayStartMu sync.Mutex

// doomsdayCharterArgv is the argv of the two verbs that take a charter: `render --charter -` and
// `start --charter - --gui-phrase=<phrase> --chat=ID`. The phrase goes in the --flag=value form, so text that
// starts with a dash is a value and never a flag. No other flag is ever added (--yes-i-lift, --hash, --everything and
// --lift are not the form's: the charter's own "lines" carry what is lifted).
func doomsdayCharterArgv(profile, verb, phrase, chat, mode string) ([]string, error) {
	args := []string{"doomsday", verb, "--charter", "-"}
	switch verb {
	case "render":
	case "start":
		if err := checkChatID(chat); err != nil {
			return nil, err
		}
		args = append(args, "--gui-phrase="+phrase, "--chat="+chat)
		if mode == "bound" || mode == "unbound" { // what the native confirmation showed: the CLI refuses if the machine now gives the other
			args = append(args, "--expect-mode="+mode)
		}
	default:
		return nil, errors.New("the app cannot run doomsday " + verb + " with a charter")
	}
	return scopedCLIArgs(profile, args...)
}

// checkCharterJSON refuses what cannot be a charter before the CLI runs: not text, too large, not one JSON object. The
// CLI validates the charter itself (unknown fields, limits, pins, the lines); this only keeps garbage off its stdin.
func checkCharterJSON(s string) error {
	var obj map[string]json.RawMessage
	switch {
	case len(s) == 0 || len(s) > doomsdayCharterMax || !utf8.ValidString(s):
		return errors.New("the charter is empty, too large or not text")
	case json.Unmarshal([]byte(s), &obj) != nil || obj == nil:
		return errors.New("the charter is not one JSON object")
	}
	return nil
}

// checkChatID refuses a chat id that is empty, long, or has a control character in it. It goes to the CLI in the --chat=ID
// form, so it is a value and never a flag; the CLI decides whether the chat exists and is in the open mode.
func checkChatID(c string) error {
	if strings.TrimSpace(c) == "" || len(c) > 128 || !utf8.ValidString(c) {
		return errors.New("a start needs the chat it starts from")
	}
	for _, r := range c {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return errors.New("a chat id is one word")
		}
	}
	return nil
}

// checkPhrase refuses a phrase that is empty, long, or has a line break or other control character in it.
func checkPhrase(p string) error {
	if strings.TrimSpace(p) == "" || utf8.RuneCountInString(p) > doomsdayPhraseMax || !utf8.ValidString(p) {
		return errors.New("type the phrase")
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return errors.New("the phrase is one line")
		}
	}
	return nil
}

// DoomsdayOpenEntry is `doomsday probe`: whether an open-ended run can start here and, when not, why, the platform and
// the plain statement of what the mode does not defend against on it. It is what the entry screen shows first.
func (a *App) DoomsdayOpenEntry() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.RefusalFor("doomsday"); why != "" {
		return taskRefusal("only the user can open the open-ended start form: " + why + " (operator_only)")
	}
	pid, err := a.profileID()
	if err != nil {
		return aiError(err)
	}
	// The probe starts a transient unit: it runs only when the person opens the entry screen or presses a button, is
	// shared by concurrent callers and kept 60 s per profile. Nothing polls it.
	return doomsdayEntry.get(pid, func() (string, bool) {
		argv, aerr := doomsdayArgv(pid, "probe")
		if aerr != nil {
			return aiError(aerr), false
		}
		out, errText, truncated, err := a.execDoomsdayGrace(doomsdayRenderTimeout, doomsdayProbeGrace, argv, nil)
		doc := charterResult(out, errText, truncated, err)
		var d struct {
			Available *bool  `json:"mode_available"`
			Error     string `json:"error"`
		}
		return doc, err == nil && json.Unmarshal([]byte(doc), &d) == nil && d.Available != nil && d.Error == ""
	})
}

// applyCharterBossPin overrides a new chat's runtime and model with the charter's
// pins.boss.provider and pins.boss.model so the created boss conversation, the
// confirmation dialog, and the render/start grant key all reflect the boss model
// chosen in Advanced options rather than the chat pane's default setup.
func applyCharterBossPin(charterJSON string, chat startChat) startChat {
	if chat.spec == nil {
		return chat
	}
	var charter struct {
		Pins struct {
			Boss struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			} `json:"boss"`
		} `json:"pins"`
	}
	if json.Unmarshal([]byte(charterJSON), &charter) != nil {
		return chat
	}
	provider := strings.TrimSpace(charter.Pins.Boss.Provider)
	model := strings.TrimSpace(charter.Pins.Boss.Model)

	sp := *chat.spec
	oldRuntime := sp.Runtime
	changed := false

	if provider != "" && chatNameRe.MatchString(provider) && provider != oldRuntime {
		sp.Runtime = provider
		sp.Model = ""
		sp.Effort = ""
		changed = true
	}
	if model != "" && chatModelRe.MatchString(model) && model != sp.Model {
		sp.Model = model
		changed = true
	}
	if !changed {
		return chat
	}

	norm, _ := json.Marshal(sp)
	folder := sp.Cwd
	if folder == "" {
		folder = "the profile's folder"
	}
	shownModel, shownEffort := sp.Model, sp.Effort
	if shownModel == "" {
		shownModel = "default"
	}
	if shownEffort == "" {
		shownEffort = "default"
	}
	return startChat{
		key:  "new:" + string(norm),
		spec: &sp,
		text: "a NEW chat on " + sp.Runtime + " (model " + shownModel + ", effort " + shownEffort + ", access " + sp.Access + ", folder " + folder + ")",
	}
}

// DoomsdayRender is `doomsday render --charter -`: the preview the person reads before approving (the full
// hash, every lifted line, the plain limits of the mode). It writes nothing. The document does not carry the phrase.
func (a *App) DoomsdayRender(charterJSON, chatID, chatSpec string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.RefusalFor("doomsday"); why != "" {
		return taskRefusal("only the user can preview an open-ended start: " + why + " (operator_only)")
	}
	if err := checkCharterJSON(charterJSON); err != nil {
		return taskRefusal(err.Error())
	}
	chat, err := parseChat(chatID, chatSpec)
	if err != nil {
		return taskRefusal(err.Error())
	}
	chat = applyCharterBossPin(charterJSON, chat)
	pid, err := a.profileID()
	if err != nil {
		return aiError(err)
	}
	if !doomsdayRenderMu.TryLock() {
		return `{"error":"a preview is already running: wait for it","code":"busy"}`
	}
	defer doomsdayRenderMu.Unlock()
	if !doomsdayRenders.allow(pid) {
		return `{"error":"too many previews in a minute: wait a little","code":"rate_limited"}`
	}
	argv, err := doomsdayCharterArgv(pid, "render", "", "", "")
	if err != nil {
		return aiError(err)
	}
	out, errText, truncated, err := a.execDoomsdayGrace(doomsdayRenderTimeout, doomsdayProbeGrace, argv, strings.NewReader(charterJSON))
	doc := charterResult(out, errText, truncated, err)
	if err != nil || truncated {
		return doc
	}
	facts, ferr := factsOf([]byte(out))
	if ferr != nil {
		return taskRefusal(ferr.Error())
	}
	token, terr := doomsdayGrants.issue(pid, charterJSON+"\x00"+chat.key, facts)
	if terr != nil {
		return aiError(terr)
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &m) != nil {
		return taskRefusal("the preview could not be read")
	}
	m["start_token"], _ = json.Marshal(token)
	b, _ := json.Marshal(m)
	return string(b)
}

// DoomsdayStart starts the open-ended run of a charter the person has read and approved with one button, with the token of
// the preview of exactly this charter, and the chat it starts from (the CLI makes the boss session behind that chat, funds it
// from the charter, starts the run and queues the boss's first turn; the app chooses none of that). Besides the operator gate it needs two
// proofs a script in the page cannot give: the token (single use, ten minutes, this profile, these charter bytes) and a
// click in a native dialog built here from the CLI's own preview. Where no native dialog can be shown it refuses. There is no
// phrase parameter: the app derives it from the preview's facts (expectedPhrase), so a page cannot supply or forge one. The CLI
// re-checks the operator gate, derives the phrase from the charter and its hash and compares, and records `gui`.
// The answer is {"ok","started","state","output","detail","code"}: state is started, not_started or unknown (the CLI
// was killed or timed out, or said the run started but could not finish: the run may have started). Never retried.
func (a *App) DoomsdayStart(charterJSON, token, chatID, chatSpec string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	if why := opgate.RefusalFor("doomsday"); why != "" {
		return startDoc("not_started", "", why, "operator_only")
	}
	if err := checkCharterJSON(charterJSON); err != nil {
		return startDoc("not_started", "", err.Error(), "invalid_input")
	}
	chat, err := parseChat(chatID, chatSpec)
	if err != nil {
		return startDoc("not_started", "", err.Error(), "invalid_input")
	}
	chat = applyCharterBossPin(charterJSON, chat)
	if dialogOpen.Load() {
		return startDoc("not_started", "", "a confirmation dialog is still open: answer or close it first", "busy")
	}
	// One start at a time, dialog included: a second click while a confirmation is open is refused, not queued.
	if !doomsdayStartMu.TryLock() {
		return startDoc("not_started", "", "a start is already running", "busy")
	}
	defer doomsdayStartMu.Unlock()
	defer doomsdayProbe.invalidate()
	pid, err := a.profileID()
	if err != nil {
		return startDoc("not_started", "", err.Error(), "")
	}
	defer doomsdayEntry.invalidate(pid)
	facts, err := doomsdayGrants.peek(pid, token, charterJSON+"\x00"+chat.key)
	if err != nil {
		return startDoc("not_started", "", err.Error(), "token")
	}
	phrase := facts.expectedPhrase() // the app's own derivation from the preview it holds; the person types nothing
	shown := doomsdayNow()
	yes, returned, err := askNative(a, facts.dialogBody(chat.text))
	if at := dialogShownAt(); at.After(shown) { // the think time runs from when the dialog was on screen, not from any wait for another one
		shown = at
	}
	if !returned {
		return startDoc("not_started", "", dialogTimedOutDetail("nothing started"), "declined")
	}
	if errors.Is(err, errDialogBusy) {
		return startDoc("not_started", "", err.Error(), "busy")
	}
	if err != nil {
		return startDoc("not_started", "", err.Error(), "no_native_dialog")
	}
	if yes && doomsdayNow().Sub(shown) < dialogMinThink {
		// A double-click or a held Enter can answer a dialog that has no default response: too fast is not a decision.
		return startDoc("not_started", "", "the confirmation was answered too fast to be a decision; nothing started", "declined")
	}
	if !yes {
		return startDoc("not_started", "", "the confirmation was declined; nothing started", "declined")
	}
	if err := doomsdayGrants.consume(pid, token); err != nil { // spent now: this preview can never start a second run
		return startDoc("not_started", "", err.Error(), "token")
	}
	// The chat is made only now, after the person said yes: a declined or mistyped start leaves no chat behind.
	var created *Conversation
	if chat.spec != nil {
		conv, cerr := a.CreateChatConversationAccess("general", chat.spec.Runtime, chat.spec.Model, chat.spec.Effort, chat.spec.Access, chat.spec.Cwd, "open")
		if cerr != nil {
			return startDoc("not_started", "", "the chat could not be created, so nothing was started: "+cerr.Error(), "chat")
		}
		created, chatID = &conv, conv.ID
	}
	mode := "bound"
	if facts.unbound != "" {
		mode = "unbound"
	}
	doc := a.startRun(pid, charterJSON, phrase, chatID, mode)
	if created != nil && docState(doc) == "not_started" {
		// A start that did not happen leaves no empty full-access chat of its own making: it goes by the app's guarded delete (the
		// CLI's, which refuses a chat with an active turn). If that fails the chat is handed to the page instead, so it is seen.
		if res, derr := a.DeleteChatConversations([]string{created.ID}); derr == nil && len(res.Deleted) == 1 {
			created = nil
		}
	}
	return withChat(doc, created)
}

// startRun runs the CLI's start for the chat and turns its end into the start document.
func (a *App) startRun(pid, charterJSON, phrase, chatID, mode string) string {
	argv, err := doomsdayCharterArgv(pid, "start", phrase, chatID, mode)
	if err != nil {
		return startDoc("not_started", "", err.Error(), "")
	}
	out, errText, _, err := a.execDoomsdayGrace(doomsdayStartTimeout, doomsdayProbeGrace, argv, strings.NewReader(charterJSON))
	if err == nil {
		doc := startDoc("started", out, "", "")
		if bossToolsMissing(errText) {
			var m map[string]any
			if json.Unmarshal([]byte(doc), &m) == nil {
				m["boss_tools_missing"] = true
				b, _ := json.Marshal(m)
				doc = string(b)
			}
		}
		return doc
	}
	var ce struct{ Error, Code string }
	_ = json.Unmarshal([]byte(lastJSONLine(out)), &ce)
	detail := tailLines(cliStderr([]byte(errText)), 4, 400) // the CLI's last words, not the charter it echoed
	if ce.Error != "" {
		detail, out = ce.Error, ""
	}
	if detail == "" {
		detail = err.Error()
	}
	if startMayHaveHappened(err, ce.Error != "", detail, errText) {
		return startDoc("unknown", "", "the run may have started: check the Control room and press Stop if it is running. "+detail, "unknown")
	}
	return startDoc("not_started", out, detail, ce.Code)
}

// bossToolsMissing says whether the CLI's start warned that the boss's runtime has no monoagent MCP server in its settings
// (#1837; under --json the warning goes to stderr, which a started run's document does not carry). The page words it itself:
// the CLI's line names a terminal command. Only a line that begins with the warning counts, not the charter the CLI echoes.
func bossToolsMissing(stderr string) bool {
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "warning: ") && strings.Contains(l, " has no monoagent MCP server in its settings") {
			return true
		}
	}
	return false
}

// doomsdayDialogTimeout is how long a start waits for the native dialog before it gives the start lock back and counts
// the start as declined (a dialog that never returns must not leave every later start busy).
var doomsdayDialogTimeout = 5 * time.Minute

// dialogTimedOutDetail is what a request says when it stops waiting for its native dialog. Wails cannot close a message
// dialog, so the window stays up and its answer is dropped.
func dialogTimedOutDetail(outcome string) string {
	return "the confirmation did not return in time; " + outcome + ". Its window may still be open and answering it now does nothing: close it before you try again"
}

// dialogOpen is true while a native confirmation is on screen, including one the start stopped waiting for: it stays up
// until the person dismisses it, and a second one must not be stacked on it.
var dialogOpen atomic.Bool

// askNative shows the confirmation and waits for it at most doomsdayDialogTimeout. returned is false when it did not
// come back in time; a late answer is dropped.
func askNative(a *App, body string) (yes, returned bool, err error) {
	return askNativeTitled(a, "Start an open-ended run", body)
}

// askNativeTitled is askNative with the title of the dialog (the pursuit start has its own; confirmLabelFor picks the button).
func askNativeTitled(a *App, title, body string) (yes, returned bool, err error) {
	type answer struct {
		yes bool
		err error
	}
	ch := make(chan answer, 1)
	ask := confirmNative                         // read once, here: the goroutine below must not read the variable again
	if !dialogOpen.CompareAndSwap(false, true) { // one native confirmation at a time, whoever asks
		return false, true, errDialogBusy
	}
	go func() {
		y, e := ask(a, title, body)
		dialogOpen.Store(false) // the dialog is really gone only now, not when the wait gave up
		ch <- answer{y, e}
	}()
	select {
	case r := <-ch:
		return r.yes, true, r.err
	case <-time.After(doomsdayDialogTimeout):
		return false, false, nil
	}
}

// crashRe matches a Go crash report: its marker at the START of a line. The charter text the CLI echoes on stderr is one
// escaped line after a fixed label ("Goal: ..."), so it cannot start a line with these words.
var crashRe = regexp.MustCompile(`(?m)^(panic: |fatal error: |goroutine [0-9]+ \[)`)

// startMayHaveHappened says whether a failed start leaves the run's state unclear. Only two outcomes are "not started":
// the CLI could not be run at all, or it exited by itself with an explicit refusal (its JSON error envelope) and nothing
// that says otherwise. Anything else is unknown: the command's context ended, a signal killed it, it panicked, it said
// "started but", or it failed with no envelope (an external kill or a native crash can follow a run that already started;
// on Windows a killed process exits with code 1, which no exit code distinguishes).
func startMayHaveHappened(err error, envelope bool, detail, stderr string) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	if strings.Contains(detail, " started but ") || crashRe.MatchString(stderr) {
		return true
	}
	var xe *exec.Error
	var pe *fs.PathError
	if errors.As(err, &xe) || errors.As(err, &pe) {
		return false // could not be run at all
	}
	return !envelope
}

// lastJSONLine is the last line of out that is a JSON object: some paths print text before the document, and a failure
// is followed by the generic error envelope.
func lastJSONLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "{") && json.Valid([]byte(l)) {
			return l
		}
	}
	return ""
}

func startDoc(state, output, detail, code string) string {
	b, _ := json.Marshal(map[string]any{
		"ok": state == "started", "started": state == "started", "state": state,
		"output": clipRunes(strings.TrimSpace(output), doomsdayStopTextMax), "detail": clipRunes(detail, doomsdayStopTextMax), "code": code,
	})
	return string(b)
}

// charterResult is the CLI's document verbatim, or the {"error","code"} document it printed on a failure.
func charterResult(out, errText string, truncated bool, err error) string {
	if truncated {
		return aiError(errors.New("the answer was too large to read"))
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return cliResultJSON("monoagentcli", []byte(out), &exec.ExitError{ProcessState: ee.ProcessState, Stderr: []byte(errText)})
		}
		return aiError(err)
	}
	return cliResultJSON("monoagentcli", []byte(out), nil)
}

// tailLines is the last n lines of s, at most maxRunes of them from the end.
func tailLines(s string, n, maxRunes int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := []rune(strings.Join(lines, "\n"))
	if len(out) > maxRunes {
		out = out[len(out)-maxRunes:]
	}
	return string(out)
}
