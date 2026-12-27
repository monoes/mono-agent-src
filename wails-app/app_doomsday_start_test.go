//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/opgate"
)

const dmCharter = `{"goal":"g","limits":{"budget_micro":1000000},"lines":["spending"]}`

func parseStartDoc(t *testing.T, s string) (d struct {
	OK      bool   `json:"ok"`
	Started bool   `json:"started"`
	Output  string `json:"output"`
	Detail  string `json:"detail"`
	Code    string `json:"code"`
	State   string `json:"state"`
}) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("not a start document: %q", s)
	}
	return d
}

// The preview and the start hand the charter to the CLI on stdin and nothing else of it: the argv is fixed, the page
// supplies a charter, the render's token and a boss session number, and none of them is a flag.
func TestDoomsdayRenderAndStartRunExactArgvWithTheCharterOnStdin(t *testing.T) {
	g := newGrantRig(t)
	g.startBehaves(`echo '{"run_id":"work/1"}'`)
	tok := g.render(dmCharter)
	d := parseStartDoc(t, g.a.DoomsdayStart(dmCharter, tok, "chat-5", ""))
	if !d.OK {
		t.Fatalf("%+v", d)
	}
	want := []string{
		"--profile|work|--json|doomsday|render|--charter|-|",
		"--profile|work|--json|doomsday|start|--charter|-|--gui-phrase=" + gPhrase + "|--chat=chat-5|--expect-mode=bound|", // the dialog showed a bound start: the CLI refuses if the machine now gives an unbound one
	}
	if got := loggedArgs(t, g.log); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("argv:\n%q\nwant:\n%q", got, want)
	}
	if b, _ := os.ReadFile(g.stdin); string(b) != dmCharter {
		t.Fatalf("stdin = %q", b)
	}
}

func TestDoomsdayStartAnswersWithTheCLIsWords(t *testing.T) {
	g := newGrantRig(t)
	g.startBehaves(`echo '{"run_id":"work/1","hash":"h","generation":1}'`)
	tok := g.render(dmCharter)
	d := parseStartDoc(t, g.a.DoomsdayStart(dmCharter, tok, "chat-5", ""))
	if !d.OK || !d.Started || d.State != "started" || !strings.Contains(d.Output, "work/1") {
		t.Fatalf("%+v", d)
	}
	g.startBehaves(`echo '{"error":"the phrase does not match; nothing started","code":"invalid_input"}'; exit 2`)
	tok = g.render(dmCharter)
	d = parseStartDoc(t, g.a.DoomsdayStart(dmCharter, tok, "chat-5", ""))
	if d.OK || d.Started || d.Code != "invalid_input" || !strings.Contains(d.Detail, "does not match") {
		t.Fatalf("%+v", d)
	}
}

// What cannot be a charter or a boss session never reaches the CLI.
func TestDoomsdayStartRefusesBadInputBeforeTheCLI(t *testing.T) {
	g := newGrantRig(t)
	tok := g.render(dmCharter)
	before := g.calls()
	for name, c := range map[string]struct {
		charter, chat string
	}{
		"empty charter": {"", "chat-5"},
		"not an object": {`["x"]`, "chat-5"},
		"not json":      {`goal: x`, "chat-5"},
		"huge charter":  {`{"goal":"` + strings.Repeat("x", doomsdayCharterMax) + `"}`, "chat-5"},
		"spaced chat":   {dmCharter, "a b"},
		"no chat":       {dmCharter, ""},
	} {
		d := parseStartDoc(t, g.a.DoomsdayStart(c.charter, tok, c.chat, ""))
		if d.OK || d.Code != "invalid_input" {
			t.Errorf("%s: %+v", name, d)
		}
	}
	if g.calls() != before || g.dialogs != 0 {
		t.Fatal("the CLI or the dialog ran for a refused input")
	}
}

// Both are the operator's: a process that is not the user's own is refused here and the CLI is not run.
func TestDoomsdayRenderAndStartNeedTheOperator(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "an agent's shell" })
	log, _ := taskCLIFake(t, `{}`, 0)
	a := newTaskTestApp(t)
	if d := parseStartDoc(t, a.DoomsdayStart(dmCharter, "", "chat-5", "")); d.OK || d.Code != "operator_only" {
		t.Fatalf("start: %+v", d)
	}
	if got := a.DoomsdayRender(dmCharter, "chat-5", ""); !strings.Contains(got, "operator_only") {
		t.Fatalf("render: %q", got)
	}
	if got := a.DoomsdayOpenEntry(); !strings.Contains(got, "operator_only") {
		t.Fatalf("open entry: %q", got)
	}
	if callCount(t, log) != 0 {
		t.Fatal("the CLI ran for a refused caller")
	}
}

func TestDoomsdayOpenEntryRunsTheProbeVerb(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	log, _ := taskCLIFake(t, `{"mode_available":true,"platform":"linux"}`, 0)
	a := newTaskTestApp(t)
	doomsdayEntry.invalidate("work")
	if got := a.DoomsdayOpenEntry(); got != `{"mode_available":true,"platform":"linux"}` {
		t.Fatalf("%q", got)
	}
	if got := loggedArgs(t, log); len(got) != 1 || got[0] != "--profile|work|--json|doomsday|probe|" {
		t.Fatalf("argv %q", got)
	}
}

// #1863: under --json the start prints its warning that the boss's runtime has no monoagent MCP server on stderr; the start
// document carries it as boss_tools_missing (the page words it), and only a line that begins with the warning counts.
func TestStartCarriesTheBossToolsWarning(t *testing.T) {
	for name, c := range map[string]struct {
		stderr string
		want   bool
	}{
		"warned": {`echo 'warning: claude has no monoagent MCP server in its settings, so the boss may find none of its tools' >&2`, true},
		"silent": {`echo 'CHARTER abc' >&2`, false},
		"echoed": {`echo 'Goal: say warning: claude has no monoagent MCP server in its settings' >&2`, false},
	} {
		g := newGrantRig(t)
		g.startBehaves(c.stderr + "\necho '{\"run_id\":\"work/1\"}'")
		raw := g.a.DoomsdayStart(dmCharter, g.render(dmCharter), "chat-5", "")
		var d struct {
			OK      bool `json:"ok"`
			Missing bool `json:"boss_tools_missing"`
		}
		if json.Unmarshal([]byte(raw), &d) != nil || !d.OK || d.Missing != c.want {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

func TestDoomsdayStartUsesCharterBossPinForNewChat(t *testing.T) {
	opgate.SetForTest(t, func(bool) string { return "" })
	g := newGrantRig(t)
	g.startBehaves(`case "$*" in *"create --workflow"*) echo '{"id":"new-chat-boss","runtime_id":"antigravity","model":"gemini-3.8-neon-high","access":"full","cwd":"` + newChatCwd + `","mode":"open"}';; *) echo '{"run_id":"work/1"}';; esac`)

	charter := `{"goal":"g","limits":{"budget_micro":1000000},"lines":["spending"],"pins":{"boss":{"provider":"antigravity","model":"gemini-3.8-neon-high","version":"1.0"}}}`
	spec := `{"runtime":"claude","model":"haiku","effort":"medium","access":"full","cwd":"` + newChatCwd + `"}`

	tok := g.renderFor(charter, "", spec)
	raw := g.a.DoomsdayStart(charter, tok, "", spec)

	var d struct {
		OK   bool `json:"ok"`
		Chat struct {
			ID        string `json:"id"`
			RuntimeID string `json:"runtimeId"`
			Model     string `json:"model"`
		} `json:"chat"`
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil || !d.OK {
		t.Fatalf("expected ok start, got: %s", raw)
	}
	if d.Chat.ID != "new-chat-boss" || d.Chat.RuntimeID != "antigravity" || d.Chat.Model != "gemini-3.8-neon-high" {
		t.Fatalf("unexpected created chat: %+v", d.Chat)
	}
	if len(g.asked) != 1 || !strings.Contains(g.asked[0], "a NEW chat on antigravity (model gemini-3.8-neon-high, effort default,") {
		t.Fatalf("dialog should show boss pin runtime/model and cleared effort, got: %q", g.asked)
	}
	if strings.Contains(g.asked[0], "claude") || strings.Contains(g.asked[0], "haiku") {
		t.Fatalf("dialog leaked chat pane runtime/model: %q", g.asked[0])
	}

	var createLine string
	for _, line := range loggedArgs(t, g.log) {
		if strings.Contains(line, "create|--workflow|") {
			createLine = line
			break
		}
	}
	if createLine == "" {
		t.Fatalf("no conversation create command logged:\n%s", readFile(t, g.log))
	}
	if !strings.Contains(createLine, "--runtime|antigravity|") || !strings.Contains(createLine, "--model|gemini-3.8-neon-high|") {
		t.Fatalf("create command did not use charter boss pin: %s", createLine)
	}
	if strings.Contains(createLine, "claude") || strings.Contains(createLine, "haiku") || strings.Contains(createLine, "--effort|") {
		t.Fatalf("create command leaked old chat spec fields: %s", createLine)
	}
}

func TestDoomsdayApplyCharterBossPin(t *testing.T) {
	baseSpec := `{"runtime":"claude","model":"haiku","effort":"high","access":"full","cwd":"` + newChatCwd + `"}`
	baseChat, err := parseChat("", baseSpec)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("same runtime overrides model and keeps effort", func(t *testing.T) {
		ch := `{"goal":"g","pins":{"boss":{"provider":"claude","model":"claude-opus-4-6","version":"1.0"}}}`
		got := applyCharterBossPin(ch, baseChat)
		if got.spec.Runtime != "claude" || got.spec.Model != "claude-opus-4-6" || got.spec.Effort != "high" {
			t.Fatalf("got spec %+v", got.spec)
		}
		if !strings.Contains(got.text, "a NEW chat on claude (model claude-opus-4-6, effort high,") {
			t.Fatalf("got text %q", got.text)
		}
	})

	t.Run("different runtime without model clears stale model and effort", func(t *testing.T) {
		ch := `{"goal":"g","pins":{"boss":{"provider":"antigravity"}}}`
		got := applyCharterBossPin(ch, baseChat)
		if got.spec.Runtime != "antigravity" || got.spec.Model != "" || got.spec.Effort != "" {
			t.Fatalf("got spec %+v", got.spec)
		}
		if !strings.Contains(got.text, "a NEW chat on antigravity (model default, effort default,") {
			t.Fatalf("got text %q", got.text)
		}
	})

	t.Run("existing chat id is unchanged", func(t *testing.T) {
		existing, err := parseChat("chat-5", "")
		if err != nil {
			t.Fatal(err)
		}
		ch := `{"goal":"g","pins":{"boss":{"provider":"antigravity","model":"gemini-3.8-neon-high"}}}`
		got := applyCharterBossPin(ch, existing)
		if got != existing {
			t.Fatalf("got %+v, want %+v", got, existing)
		}
	})

	t.Run("charter without pins leaves chat unchanged", func(t *testing.T) {
		got := applyCharterBossPin(dmCharter, baseChat)
		if got.key != baseChat.key || got.text != baseChat.text {
			t.Fatalf("got %+v, want %+v", got, baseChat)
		}
	})
}
