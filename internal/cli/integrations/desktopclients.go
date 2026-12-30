package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// --- Antigravity (agy) -------------------------------------------------

func agyConfigPath(home string) string {
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

func agyMCPState(home string) mcpRuntimeState {
	path := agyConfigPath(home)
	st := mcpRuntimeState{Where: path}
	if _, err := agentLookPath("agy"); err != nil {
		return st
	}
	st.Installed = true
	if b, err := os.ReadFile(path); os.IsNotExist(err) || (err == nil && len(strings.TrimSpace(string(b))) == 0) {
		return st
	}
	root, err := readJSONObject(path)
	if err != nil {
		st.Err = err
		return st
	}
	var servers map[string]stdioServer
	if raw, ok := root["mcpServers"]; ok {
		_ = json.Unmarshal(raw, &servers)
	}
	st.pickEntry(sortedEntries(servers, stdioServer.cmd))
	return st
}

// registerAgyMCP sets mcpServers.monoagent in agy's MCP config, keeping the rest.
func registerAgyMCP(_ context.Context, home, exe string, st mcpRuntimeState, progress func(string)) error {
	path := agyConfigPath(home)
	progress("editing " + path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) == 0 {
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			return err
		}
	}
	return editJSONObject(path, func(root map[string]json.RawMessage) error {
		return setServer(root, "mcpServers", st, func(e map[string]any) {
			e["command"] = exe
			e["args"] = mcpServeArgs
		})
	})
}

// --- Codex session token -----------------------------------------------

const codexEnvVars = `env_vars = ["MONOAGENT_SESSION_TOKEN"]`

// forwardCodexSessionToken makes Codex pass the session token to monoagent's
// server: it forwards no variable it is not told to. An env_vars line the user
// wrote is left as it is.
func forwardCodexSessionToken(home, entry string) error {
	path := filepath.Join(codexHome(home), "config.toml")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	header := -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if header >= 0 {
			if strings.HasPrefix(t, "[") {
				break
			}
			if strings.HasPrefix(t, "env_vars") {
				return nil
			}
			continue
		}
		if name, ok := strings.CutPrefix(t, "[mcp_servers."); ok && strings.Trim(strings.TrimSuffix(name, "]"), `"'`) == entry {
			header = i
		}
	}
	if header < 0 {
		return nil
	}
	out := append(append(append([]string{}, lines[:header+1]...), codexEnvVars), lines[header+1:]...)
	if err := os.WriteFile(path+".bak", b, 0o600); err != nil {
		return fmt.Errorf("back up %s: %w", path, err)
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600)
}
