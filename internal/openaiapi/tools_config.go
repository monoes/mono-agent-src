package openaiapi

import (
	"fmt"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/monomind"
)

// defaultToolRuntimes serve tool calling when MONOAGENT_API_TOOL_RUNTIMES is not
// set. Which runtimes call a declared function reliably is measured, not known:
// in the spike claude and codex did (9 of 10 each), antigravity went for its own
// tools instead (8 of 10, and its file edits bypass the declared ones), so the
// list is the operator's to change and not knowledge of any CLI. Read only.
var defaultToolRuntimes = []string{"claude", "codex"}

// ToolRuntimeList is the runtimes that serve tool calling: the configured ones,
// or the defaults when none were configured. A list configured with nothing in it
// is empty, not the default. The result is read only.
func (c Config) ToolRuntimeList() []string {
	if c.ToolRuntimes == nil {
		return defaultToolRuntimes
	}
	return c.ToolRuntimes
}

// ToolsOff reports whether tool calling is switched off: the list is empty, which
// MONOAGENT_API_TOOL_RUNTIMES=none makes it.
func (c Config) ToolsOff() bool { return len(c.ToolRuntimeList()) == 0 }

// toolsOffBy says that tool calling was switched off, and by what: the list can be set to none
// in the environment or in the saved settings (`monoagentcli api config`).
const toolsOffBy = "switched off on this server (the operator set MONOAGENT_API_TOOL_RUNTIMES to none, in the environment or with `monoagentcli api config`)"

// ParseToolRuntimes reads MONOAGENT_API_TOOL_RUNTIMES: runtime ids separated by
// commas. Case and spaces do not matter, "agy" means antigravity and a repeat
// counts once. An empty value is the default list, and "none" alone is the off
// switch: a list with nothing in it, so that no model serves tool calling.
func ParseToolRuntimes(v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return slices.Clone(defaultToolRuntimes), nil
	}
	if strings.EqualFold(strings.TrimSpace(v), "none") {
		return []string{}, nil
	}
	var out []string
	for _, part := range strings.Split(v, ",") {
		rt := strings.ToLower(strings.TrimSpace(part))
		if rt == "none" {
			return nil, fmt.Errorf("MONOAGENT_API_TOOL_RUNTIMES: none switches tool calling off and is not a runtime to list with others, got %q", v)
		}
		if alias, ok := aliases[rt]; ok {
			rt = alias
		}
		if !runtimeRE.MatchString(rt) {
			return nil, fmt.Errorf("MONOAGENT_API_TOOL_RUNTIMES must be a comma-separated list of runtime ids, such as claude,codex, got %q", v)
		}
		if !slices.Contains(out, rt) {
			out = append(out, rt)
		}
	}
	return out, nil
}

// ServesTools reports whether a request that declares tools may run on m. It is
// the one question behind the refusal of such a request and behind the tools
// capability of a model in GET /v1/models, so the two cannot disagree.
func (c Config) ServesTools(m ModelInfo) bool { return c.toolsRefusal(m) == nil }

// toolsRefusal is the 400 for a request that declares tools for a model that
// cannot serve them, nil when it can: its runtime is in the list, either its
// own tools are gated by monomind (chat-only) or monomind can run it read-only
// (which keeps its native tools from being used instead of the declared ones), and
// monomind can apply the sandbox that every leg requires.
func (c Config) toolsRefusal(m ModelInfo) *apiError {
	list := c.ToolRuntimeList()
	switch {
	case len(list) == 0:
		return errUnsupported("tools", "tool calling is "+toolsOffBy)
	case !slices.Contains(list, m.Runtime):
		return errUnsupported("tools", fmt.Sprintf("tool calling is not available on model %s: it is served on %s only (the operator sets that list with MONOAGENT_API_TOOL_RUNTIMES)", m.ID, strings.Join(list, ", ")))
	case m.Class != ChatOnly && !m.ReadAccess:
		return errUnsupported("tools", fmt.Sprintf("tool calling is not available on model %s here: it needs the runtime to run read-only, which this machine's monomind cannot do for it (monomind's agent-exec-access-read)", m.ID))
	case !m.Sandboxable:
		return errUnsupported("tools", fmt.Sprintf("tool calling is not available on model %s here: a turn with tools requires monomind's sandbox, which this machine's monomind cannot apply to its runtime (monomind's agent-exec-sandbox, and %s or %s in the runtime's scan entry)", m.ID, monomind.SandboxWorkspaceWrite, monomind.SandboxReadOnly))
	}
	return nil
}

// contextToolsRefused says whether a key created with --context is refused tools: it is, unless
// the operator raised --context-confinement above chat-only (eff is the policy the key is held
// to, the listener's capped at that).
func contextToolsRefused(pr Principal, eff Policy) bool { return pr.Context && eff.Max <= ChatOnly }

// contextToolsRefusal is the 403 for a request that declares tools with a key that
// contextToolsRefused. Such a key puts excerpts of the profile's knowledge, which includes
// captured web pages nobody vetted, into the system prompt, and an instruction in one of them
// could steer which calls the model proposes, which the client runs with its own authority. The
// answer is fixed and names no function, and it names the flag that would change it: the key
// is held to the lower of the listener's --confinement and --context-confinement, so on a
// listener that is chat-only raising --context-confinement alone changes nothing.
func contextToolsRefusal(pr Principal, listener, eff Policy) *apiError {
	if !contextToolsRefused(pr, eff) {
		return nil
	}
	const why = "Tool calling is not available to a key created with --context: its requests carry excerpts of the profile's knowledge, which includes captured web pages nobody vetted, and an instruction in one of them could steer the calls the model asks you to run. Use a key created without --context, or ask the operator to "
	switch {
	case listener.Max > ChatOnly:
		return errPolicy(why + "raise --context-confinement.")
	case listener.ContextMax > ChatOnly:
		return errPolicy(why + "raise --confinement: this server is chat-only, and a key created with --context is held to the lower of the two.")
	}
	return errPolicy(why + "raise --confinement and --context-confinement: this server is chat-only, and a key created with --context is held to the lower of the two.")
}
