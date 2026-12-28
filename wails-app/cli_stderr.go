package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// cliWarningPrefixes start the advisory lines the CLI prints on stderr ahead
// of any real error: the account-gate notices (cmd/monoagentcli
// account_gate_refusal.go announce) and zerolog's JSON warnings. The GUI shows
// the account state on its own, so these lines only bury the actual error —
// and they tell a GUI user to run a terminal command.
var cliWarningPrefixes = []string{
	"A monoes.me login will be required from ",
	"monoes.me is unreachable; this login works offline until ",
	"This login can no longer be renewed on this machine",
	`{"level":"warn"`,
	`{"level":"info"`,
	`{"level":"debug"`,
	`{"level":"trace"`,
}

// cliStderr is the CLI's stderr with advisory lines and Cobra usage dumps
// dropped and the rest trimmed — the text a GUI error message should carry.
func cliStderr(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	kept := make([]string, 0, len(lines))
	hasContent := false
	for _, l := range lines {
		if isCLIWarningLine(l) {
			continue
		}
		trimmed := strings.TrimSpace(l)
		// Cobra prints "Error: ...\nUsage:\n  monoagentcli ..." and/or
		// "Run 'monoagentcli ... --help' for usage." on flag/arg errors.
		// Once we already have the error text above it, drop the usage block
		// so the GUI surfaces a concise, readable error instead of a wall of
		// CLI flags.
		if hasContent && isCobraUsageStart(trimmed) {
			break
		}
		if hasContent && isCobraHelpHint(trimmed) {
			continue
		}
		if trimmed != "" {
			hasContent = true
		}
		kept = append(kept, l)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func isCobraUsageStart(trimmed string) bool {
	return trimmed == "Usage:" || trimmed == "Flags:" || trimmed == "Available Commands:"
}

func isCobraHelpHint(trimmed string) bool {
	return (strings.HasPrefix(trimmed, "Run '") && strings.HasSuffix(trimmed, "--help' for usage.")) ||
		(strings.HasPrefix(trimmed, `Use "`) && strings.HasSuffix(trimmed, `for more information about a command.`))
}

func isCLIWarningLine(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range cliWarningPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// decodeCLIOutput unmarshals a CLI subprocess's stdout into result (no-op when
// result is nil), returning a clear, bounded error when stdout is empty or
// invalid JSON instead of a bare "unexpected end of JSON input".
func decodeCLIOutput(label string, out []byte, result any) error {
	if result == nil {
		return nil
	}
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return fmt.Errorf("%s: empty output", label)
	}
	if err := json.Unmarshal(trimmed, result); err != nil {
		snippet := string(trimmed)
		if len(snippet) > 120 {
			snippet = snippet[:120] + "…"
		}
		return fmt.Errorf("%s: unexpected output: %w (%s)", label, err, snippet)
	}
	return nil
}
