package integrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexForwardsTheSessionToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	path := filepath.Join(home, ".codex", "config.toml")
	writeAgentCfg(t, path, "model = \"o3\"\n\n[mcp_servers.monoagent]\ncommand = \"/b/monoagentcli\"\nargs = [\"mcp\", \"--allow-mutations\"]\n\n[other]\nx = 1\n")
	for range 2 {
		if err := forwardCodexSessionToken(home, "monoagent"); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	if strings.Count(string(b), "env_vars") != 1 || !strings.Contains(string(b), "[mcp_servers.monoagent]\n"+codexEnvVars+"\n") {
		t.Fatalf("%s", b)
	}
}
