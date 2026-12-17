//go:build !windows

package openaiapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

// An API turn must not join monomind's agent mesh: a peer's mail would be put in its prompt. The switch is
// read by the monomind process itself, so it is looked for there, behind the real monomind.Exec and
// whatever the server's own environment says.
func TestATurnStaysOffTheAgentMesh(t *testing.T) {
	t.Setenv("MONOMIND_MESH_AUTOJOIN", "1")
	dir := t.TempDir()
	bin, seen := filepath.Join(dir, "monomind"), filepath.Join(dir, "seen")
	script := `#!/bin/sh
if [ "$1 $2" = "agent exec" ]; then
  echo "${MONOMIND_MESH_AUTOJOIN-unset}" >> '` + seen + `'
  echo '{"v":1,"type":"result","text":"ok"}'
  echo '{"v":1,"type":"done","exit_code":0}'
fi
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, monomind.Exec, func(d *Deps, _ *Config) {
		d.Bin = func(context.Context) (string, error) { return bin, nil }
	})
	res, err := h.g.runTurn(context.Background(), turn{Runtime: "claude", Prompt: "hello", Policy: anyPolicy, ProfileID: "alice"})
	if err != nil || res == nil || res.ResultText != "ok" {
		t.Fatalf("runTurn = %+v, %v", res, err)
	}
	got, err := os.ReadFile(seen)
	if err != nil || strings.TrimSpace(string(got)) != "0" {
		t.Fatalf("monomind saw MONOMIND_MESH_AUTOJOIN=%q (err %v), want 0", got, err)
	}
}
