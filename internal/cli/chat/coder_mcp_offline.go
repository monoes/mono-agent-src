package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/monomind"
)

const preferOfflineEnv = "npm_config_prefer_offline"

// preferOfflineMCP makes the pinned monomind MCP server in dir/.mcp.json start
// from npm's cache: npx otherwise asks the registry about the pinned version on
// every turn, and waits a minute or more when it cannot reach it. A version not
// cached yet is still downloaded. The command and its pin stay as monomind wrote
// them, so monomind keeps repinning it. Only for monoagent's own folders: a
// value already set, a floating or custom entry, and a link are left alone.
func preferOfflineMCP(dir string) error {
	if monomind.MCPPin(dir) == "" {
		return nil
	}
	path := filepath.Join(dir, ".mcp.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return err
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	entry, _ := servers["monomind"].(map[string]any)
	if entry == nil || entry["command"] != "npx" {
		return nil
	}
	env, ok := entry["env"].(map[string]any)
	if !ok {
		if entry["env"] != nil {
			return nil
		}
		env = map[string]any{}
		entry["env"] = env
	}
	if _, set := env[preferOfflineEnv]; set {
		return nil
	}
	env[preferOfflineEnv] = "true"
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, out.Bytes(), info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
