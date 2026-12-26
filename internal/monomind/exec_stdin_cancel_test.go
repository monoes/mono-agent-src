//go:build !windows

package monomind

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// execArgv runs one turn against a monomind advertising caps and returns the
// `agent exec` arguments it got.
func execArgv(t *testing.T, opts ExecOptions, caps string) []string {
	t.Helper()
	ResetCapabilityCache()
	t.Cleanup(ResetCapabilityCache)
	dir := t.TempDir()
	bin, argv := filepath.Join(dir, "monomind"), filepath.Join(dir, "argv")
	script := "#!/bin/sh\n" +
		`if [ "$1" = "--version" ]; then echo '{"v":1,"version":"9.0.0","capabilities":["agent-exec","agent-scan","org-json-v1"` + caps + `]}'; exit 0; fi` + "\n" +
		`printf '%s\n' "$@" > '` + argv + "'\n" +
		`echo '{"v":1,"type":"done","exit_code":0}'` + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	opts.Bin, opts.Runtime, opts.Prompt, opts.Cwd = bin, "codex", "hi", t.TempDir()
	if _, err := Exec(context.Background(), opts, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(argv)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// monomind reads the cancel frame of a turn without --tools stdio only when
// asked with --stdin-cancel, and an older one does not know the flag.
func TestExecAsksForStdinCancel(t *testing.T) {
	const has = `,"exec-stdin-cancel"`
	tools := ExecOptions{Tools: []ToolSpec{{Name: "t"}}, OnToolCall: func(context.Context, string, json.RawMessage) (string, error) { return "", nil }}
	for _, c := range []struct {
		name, caps string
		opts       ExecOptions
		want       bool
	}{
		{"advertised", has, ExecOptions{}, true},
		{"not advertised", "", ExecOptions{}, false},
		{"tools stdio reads stdin already", has, tools, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := execArgv(t, c.opts, c.caps)
			if got := slices.Contains(args, "--stdin-cancel"); got != c.want {
				t.Fatalf("--stdin-cancel passed = %v, want %v: %q", got, c.want, args)
			}
		})
	}
}
