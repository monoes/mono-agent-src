//go:build !windows

package monomind

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A turn stays off monomind's agent mesh unless it is the user's own chat turn and they asked for it.
func TestExecMeshDefault(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "mesh")
	bin := filepath.Join(dir, "monomind")
	script := "#!/bin/sh\n" +
		`if [ "$1" = "agent" ] && [ "$2" = "exec" ]; then` + "\n" +
		`  printf '%s' "${MONOMIND_MESH_AUTOJOIN-unset}" > "` + out + `"` + "\n" +
		`  echo '{"v":1,"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","text":"ok"}'` + "\n" +
		`  echo '{"v":1,"type":"done","exit_code":0}'` + "\n" +
		"  exit 0\nfi\nexit 2\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, ambient string
		chat          bool
		env           map[string]string
		want          string
	}{
		{name: "default", want: "0"},
		{name: "not a chat turn, user set 1", ambient: "1", want: "0"},
		{name: "chat turn, unset", chat: true, want: "0"},
		{name: "chat turn, user set 1", ambient: "1", chat: true, want: "1"},
		{name: "chat turn, user set 0", ambient: "0", chat: true, want: "0"},
		{name: "not a chat turn, user set 0", ambient: "0", want: "0"},
		{name: "the call's own value wins", ambient: "1", chat: true, env: map[string]string{"MONOMIND_MESH_AUTOJOIN": "0"}, want: "0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("MONOMIND_MESH_AUTOJOIN", c.ambient)
			if c.ambient == "" {
				os.Unsetenv("MONOMIND_MESH_AUTOJOIN")
			}
			_ = os.Remove(out)
			_, err := Exec(context.Background(), ExecOptions{Bin: bin, Runtime: "claude", Prompt: "hi", Env: c.env, MeshFromEnv: c.chat, Stderr: io.Discard}, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(got)) != c.want {
				t.Errorf("MONOMIND_MESH_AUTOJOIN = %q, want %q", got, c.want)
			}
		})
	}
}
