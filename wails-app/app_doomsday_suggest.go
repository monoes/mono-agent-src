package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	suggestCriteriaMaxCount  = 3
	suggestCriterionMaxRunes = 500
	suggestMaxDisplayRunes   = 2000 // mirrors the CLI's MaxDisplayRunes cap
	suggestFallbackPrefix    = "The goal is completely achieved and verified: "
)

type suggestedCriterion struct {
	Kind     string `json:"kind"`
	Text     string `json:"text,omitempty"`
	Command  string `json:"command,omitempty"`
	Expected string `json:"expected,omitempty"`
}

type suggestCriteriaRequest struct {
	Runtime string
	Model   string
	Prompt  string
	Timeout time.Duration
}

// Injectable test seams for DoomsdaySuggestCriteria.
var (
	suggestCriteriaRun     = runSuggestCriteriaCLI
	suggestCriteriaScan    = scanSuggestRuntimeCLI
	suggestCriteriaTimeout = 35 * time.Second
	// suggestCriteriaGrace gives the CLI's own --timeout a few seconds to
	// finish cleanly before the app-side context fires SIGTERM.
	suggestCriteriaGrace = 10 * time.Second
)

// DoomsdaySuggestCriteria asks an AI runtime (through `monoagentcli chat`) to
// propose 1-2 clear, verifiable success criteria (rubric or command) for the
// given open-ended run goal. It is read-only and raises no authority. If the AI
// call fails, times out, or produces unparseable output, it returns a clean
// fallback rubric criterion derived from the goal so the user always gets a
// valid starting point.
func (a *App) DoomsdaySuggestCriteria(goal, runtimeID, model string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return `{"error":"a goal is required to suggest success criteria"}`
	}

	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	runtimeID = strings.TrimSpace(runtimeID)
	if runtimeID == "" {
		runtimeID = resolveSuggestRuntime(baseCtx, a)
	}
	model = strings.TrimSpace(model)

	ctx, cancel := context.WithTimeout(baseCtx, suggestCriteriaTimeout+suggestCriteriaGrace)
	defer cancel()

	resultText, err := suggestCriteriaRun(ctx, a, suggestCriteriaRequest{
		Runtime: runtimeID,
		Model:   model,
		Prompt:  buildSuggestCriteriaPrompt(goal),
		Timeout: suggestCriteriaTimeout,
	})

	if err == nil && strings.TrimSpace(resultText) != "" {
		if criteria := parseSuggestedCriteria(resultText); len(criteria) > 0 {
			return marshalSuggestedCriteria(criteria, "ai")
		}
	}

	return marshalSuggestedCriteria([]suggestedCriterion{fallbackCriterion(goal)}, "fallback")
}

func resolveSuggestRuntime(ctx context.Context, a *App) string {
	scanCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if rt, err := suggestCriteriaScan(scanCtx, a); err == nil && strings.TrimSpace(rt) != "" {
		return strings.TrimSpace(rt)
	}
	return "claude"
}

// runSuggestCriteriaCLI runs a single tool-less, no-history `monoagentcli chat`
// turn with the prompt on stdin and returns the assistant/result text.
func runSuggestCriteriaCLI(ctx context.Context, a *App, req suggestCriteriaRequest) (string, error) {
	cliBin, err := findMonoAgentCLI()
	if err != nil {
		return "", err
	}
	chatArgs := []string{
		"chat",
		"--no-history",
		"--prompt-stdin",
		"--runtime=" + req.Runtime,
		"--timeout=" + req.Timeout.String(),
	}
	if req.Model != "" {
		chatArgs = append(chatArgs, "--model="+req.Model)
	}
	var full []string
	if a != nil {
		if pid, err := a.profileID(); err == nil && pid != "" {
			full, _ = scopedCLIArgs(pid, chatArgs...)
		}
	}
	if len(full) == 0 {
		full = unscopedCLIArgs(chatArgs...)
	}

	cmd := cliCommandContext(ctx, cliBin, full...)
	cmd.Stdin = strings.NewReader(req.Prompt)
	out, errb := &cappedBuffer{max: doomsdayMaxOutput}, &headTailBuffer{head: 8 << 10, tail: 8 << 10}
	cmd.Stdout, cmd.Stderr = out, errb
	if err := cmd.Run(); err != nil {
		if text, perr := extractChatStreamText(string(out.buf)); perr == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
		return "", fmt.Errorf("chat cli failed: %w (%s)", err, strings.TrimSpace(errb.String()))
	}
	return extractChatStreamText(string(out.buf))
}

// scanSuggestRuntimeCLI invokes `monoagentcli --json agent scan --installed`
// and returns the first installed runtime ID.
func scanSuggestRuntimeCLI(ctx context.Context, _ *App) (string, error) {
	cliBin, err := findMonoAgentCLI()
	if err != nil {
		return "", err
	}
	cmd := cliCommandContext(ctx, cliBin, unscopedCLIArgs("agent", "scan", "--installed")...)
	out := &cappedBuffer{max: doomsdayMaxOutput}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	var doc struct {
		Agents []struct {
			ID        string `json:"id"`
			Installed bool   `json:"installed"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(out.buf, &doc); err != nil {
		return "", err
	}
	for _, ag := range doc.Agents {
		if ag.Installed && strings.TrimSpace(ag.ID) != "" {
			return strings.TrimSpace(ag.ID), nil
		}
	}
	return "", errors.New("no installed agent runtime found")
}

// extractChatStreamText reads the NDJSON event stream emitted by
// `monoagentcli chat` and extracts the final result text (falling back to
// concatenated assistant text).
func extractChatStreamText(stdout string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(stdout))
	sc.Buffer(make([]byte, 0, 64<<10), doomsdayMaxOutput)
	var assistantBuf strings.Builder
	var resultText string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Type       string `json:"type"`
			Text       string `json:"text"`
			IsError    bool   `json:"is_error"`
			ErrMessage string `json:"message"`
			Error      string `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "assistant":
			assistantBuf.WriteString(ev.Text)
		case "result":
			if ev.IsError {
				msg := strings.TrimSpace(ev.Text)
				if msg == "" {
					msg = "chat turn failed"
				}
				return "", errors.New(msg)
			}
			if strings.TrimSpace(ev.Text) != "" {
				resultText = ev.Text
			}
		case "error":
			msg := strings.TrimSpace(ev.ErrMessage)
			if msg == "" {
				msg = "chat error"
			}
			return "", errors.New(msg)
		default:
			if ev.Type == "" && strings.TrimSpace(ev.Error) != "" {
				return "", errors.New(strings.TrimSpace(ev.Error))
			}
		}
	}
	if strings.TrimSpace(resultText) != "" {
		return resultText, nil
	}
	if strings.TrimSpace(assistantBuf.String()) != "" {
		return assistantBuf.String(), nil
	}
	return "", errors.New("empty chat output")
}

func buildSuggestCriteriaPrompt(goal string) string {
	return fmt.Sprintf(`Return ONLY a JSON array of 1 to 2 concrete, verifiable success criteria for the following goal.
Each item must be either:
- {"kind":"rubric","text":"..."}
- {"kind":"command","command":"...","expected":"..."}

Rules:
- Prefer a clear plain-language "rubric" when no obvious shell command exists.
- Use "command" + "expected" for code, build, or test goals where a command cleanly verifies completion.
- Keep each field concise (under 300 characters) with no hidden/control characters.
- Output ONLY the raw JSON array, with no markdown prose or explanation.

Goal:
%s`, sanitizeCharterText(goal, suggestMaxDisplayRunes))
}

func parseSuggestedCriteria(raw string) []suggestedCriterion {
	extracted := extractJSONArray(raw)
	if extracted == "" {
		return nil
	}
	var parsed []suggestedCriterion
	if err := json.Unmarshal([]byte(extracted), &parsed); err != nil {
		return nil
	}
	out := make([]suggestedCriterion, 0, min(len(parsed), suggestCriteriaMaxCount))
	for _, c := range parsed {
		if len(out) >= suggestCriteriaMaxCount {
			break
		}
		switch strings.ToLower(strings.TrimSpace(c.Kind)) {
		case "rubric":
			text := sanitizeCharterText(c.Text, suggestCriterionMaxRunes)
			if text != "" {
				out = append(out, suggestedCriterion{Kind: "rubric", Text: text})
			}
		case "command":
			cmd := sanitizeCharterText(c.Command, suggestCriterionMaxRunes)
			exp := sanitizeCharterText(c.Expected, suggestCriterionMaxRunes)
			if cmd != "" && exp != "" {
				out = append(out, suggestedCriterion{Kind: "command", Command: cmd, Expected: exp})
			}
		}
	}
	return out
}

func extractJSONArray(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.IndexByte(s, '[')
	end := strings.LastIndexByte(s, ']')
	if start < 0 || end <= start {
		return ""
	}
	return strings.TrimSpace(s[start : end+1])
}

func fallbackCriterion(goal string) suggestedCriterion {
	maxGoalRunes := suggestCriterionMaxRunes - len([]rune(suggestFallbackPrefix))
	if maxGoalRunes < 1 {
		maxGoalRunes = 1
	}
	clean := sanitizeCharterText(goal, maxGoalRunes)
	if clean == "" {
		return suggestedCriterion{
			Kind: "rubric",
			Text: "The goal is completely achieved and verified.",
		}
	}
	return suggestedCriterion{
		Kind: "rubric",
		Text: suggestFallbackPrefix + clean,
	}
}

func marshalSuggestedCriteria(criteria []suggestedCriterion, source string) string {
	b, _ := json.Marshal(struct {
		Criteria []suggestedCriterion `json:"criteria"`
		Source   string               `json:"source"`
	}{
		Criteria: criteria,
		Source:   source,
	})
	return string(b)
}

// sanitizeCharterText strips hidden/control characters forbidden by
// doomsday.ValidateCharterTexts and caps the result to maxRunes.
func sanitizeCharterText(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if unicode.Is(unicode.Zs, r) && r != ' ' {
			b.WriteRune(' ')
			continue
		}
		if isHiddenCharterRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if maxRunes > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxRunes {
			cleaned = strings.TrimSpace(string(runes[:maxRunes]))
		}
	}
	return cleaned
}

// isHiddenCharterRune mirrors doomsday.hiddenRune so sanitized text always
// passes doomsday.ValidateCharterTexts.
func isHiddenCharterRune(r rune) bool {
	switch {
	case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp):
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF, r >= 0xE0000 && r <= 0xE007F:
		return true
	}
	switch r {
	case 0x2800, 0x3164, 0x115F, 0x1160, 0xFFA0, 0x034F, 0x180B, 0x180C, 0x180D, 0x180F, 0x17B4, 0x17B5:
		return true
	}
	if unicode.Is(unicode.Zs, r) && r != ' ' {
		return true
	}
	return !unicode.IsPrint(r) && r != ' ' && !unicode.IsSpace(r)
}
