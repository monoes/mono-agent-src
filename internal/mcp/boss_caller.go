package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/accountdoor"
	"github.com/monoes/mono-agent/internal/monomind"
)

// The boss tools as caller tools of a boss's turn (#1746): the turn serves them itself, so it has them whether or not the
// user registered this server with their coding agent. They run through the same handlers, so every one still verifies the
// session token of the calling process and that a run is going.

// BossToolSpecs are the session_boss_* tools as caller tools. They take no profile: CallBossTool sets the turn's own.
func BossToolSpecs() []monomind.ToolSpec {
	var out []monomind.ToolSpec
	for _, t := range allTools() {
		if !isBossTool(t.name) {
			continue
		}
		schema := maps.Clone(t.schema)
		if props, ok := schema["properties"].(map[string]interface{}); ok {
			props = maps.Clone(props)
			delete(props, profileArg)
			schema["properties"] = props
		}
		if required, ok := schema["required"].([]string); ok {
			schema["required"] = slices.DeleteFunc(slices.Clone(required), func(n string) bool { return n == profileArg })
		}
		out = append(out, monomind.ToolSpec{Name: t.name, Description: t.description, Schema: schema})
	}
	return out
}

// CallBossTool runs one boss tool in this process for profile, replacing whatever profile the arguments name. Only a boss
// tool is run.
func CallBossTool(ctx context.Context, opts Options, profile, name string, args json.RawMessage) (string, error) {
	if !isBossTool(name) {
		return "", errors.New(name + " is not a boss tool")
	}
	if account.Require(ctx) != nil {
		return "", errors.New(accountdoor.Message)
	}
	m := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &m); err != nil {
			return "", errors.New("invalid_input: the arguments must be a JSON object")
		}
	}
	if m == nil { // the arguments were null
		m = map[string]json.RawMessage{}
	}
	m[profileArg], _ = json.Marshal(profile)
	scoped, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	opts.AllowBossTools = true
	s := NewServer(opts)
	// Never let ambient narrow-mode or dynamic workflow-tool env vars strip
	// session_boss_* tools or scan every workflow across profiles on boss calls.
	s.opts.APIOnly = false
	s.opts.TasksOnly = false
	s.opts.WorkflowTools = ""
	defer s.closeRuntime()
	return callTool(ctx, s, name, scoped)
}
