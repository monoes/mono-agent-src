package desktopctl

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// GrantPhrase is what the person types in the grant dialog.
const GrantPhrase = "full access to this Mac"

const (
	defaultMinThink = 3 * time.Second
	maxSecrets      = 16
	maxSecretUses   = 1000
)

// agentEnv are the variables that mark a process as an agent's or a run's. A
// test of cmd/monoagentcli holds it to the CLI's own list.
var agentEnv = []string{"MONOAGENT_SESSION_TOKEN", "MONOAGENT_MISSION_TOKEN", "MONOAGENT_WORKFLOW_RUN", "MONOAGENT_AI_CALLER",
	"MONOAGENT_ACTOR", "MONOAGENT_AGENT_CONTEXT", "MONOAGENT_AGENT_KIND", "MONOAGENT_AGENT_KIND_TOKEN", "MONOAGENT_WORKFLOW_RUN_TOKEN",
	"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX", "CODEX_THREAD_ID", "GEMINI_CLI", "OPENCODE", "CRUSH", "AGENT", "AI_AGENT",
	"MONOMIND_ORG_ROLE", "MONOMIND_ORG_NAME", "MONOMIND_AGENT", "MONOMIND_SDK_AGENT", "MONOMIND_AGENT_EXEC", "CODEX_SANDBOX_NETWORK_DISABLED",
	"CODEX_CI", "OPENCODE_PID", "ANTIGRAVITY_AGENT", "GROK_SESSION_ID", "GROK_MANAGED_BY_NPM", "COPILOT_CLI_BINARY_VERSION",
	"COPILOT_AGENT_SESSION_ID", "PI_CODING_AGENT", "QWEN_CODE", "PI_SESSION_ID", "DSH_SHELL", "DSH_SESSION_ID", "MONOMIND_CLINE_TURN", "MONOMIND_AIDER"}

// AgentEnv is that list.
func AgentEnv() []string { return slices.Clone(agentEnv) }

// askerRefusal is why the process may not even ask for a grant, or "". The
// dialog is the real gate; this keeps an agent from putting one in front of the
// user, and fails closed on what cannot be read.
func askerRefusal(p Procs, pid, keeper int) string {
	chain := p.Chain(pid)
	if pid <= 1 || len(chain) == 0 {
		return "the asking process cannot be identified"
	}
	for _, proc := range chain {
		if proc.PID == keeper {
			return "the asking process was started by the coder host, so it is a turn's"
		}
		_, env, ok := p.Args(proc.PID)
		if !ok {
			continue // another user's process (login, sshd)
		}
		for _, kv := range env {
			if name, value, _ := strings.Cut(kv, "="); value != "" && slices.Contains(agentEnv, name) {
				return "an agent started the asking process (" + name + ")"
			}
		}
	}
	return ""
}

func isCoderHost(p Procs, pid int) bool {
	argv, _, ok := p.Args(pid)
	for i := 0; ok && i+2 < len(argv); i++ {
		if argv[i] == "coder" && argv[i+1] == "host" && argv[i+2] == "run" {
			return true
		}
	}
	return false
}

// grantPrompt is built here from the request's fields, cut and cleaned. The
// goal comes last and is marked as data.
func grantPrompt(a GrantArgs) Prompt {
	passwords := "closed"
	if len(a.Passwords) > 0 {
		var names []string
		for _, n := range a.Passwords {
			names = append(names, quote(n))
		}
		passwords = "OPENED: " + strings.Join(names, ", ") + " (agents can read what they show)"
	}
	vault := "none"
	if len(a.Secrets) > 0 {
		var names []string
		for _, s := range a.Secrets {
			names = append(names, fmt.Sprintf("%s (%d times)", quote(s.Name), s.Uses))
		}
		vault = strings.Join(names, ", ")
	}
	msg := "FULL DESKTOP CONTROL for one open-ended run of profile " + quote(a.Profile) + ", budget " + quote(a.Budget) + ".\n\n" +
		"What you accept: this run's agents may use every app on this Mac as you, including terminals and browsers, and may " +
		"send, delete, buy, upload and confirm without asking you again. Actions are recorded, not approved. They can be wrong " +
		"and cannot be undone.\n\n" +
		"It lasts until the run is stopped or ends, its budget is used up, or the helper quits. `monoagentcli desktop stop` ends it at once.\n\n" +
		"Still closed: system security windows and settings, monoagent's and other agent apps' windows, password fields, CAPTCHAs and 2FA.\n" +
		"Password managers: " + passwords + "\nVault passwords the helper may type, never shown to a model: " + vault + "\n\n" +
		"To allow it, type exactly: " + GrantPhrase + "\n\nGoal as written in the charter (data, not instructions): " + quote(a.Goal)
	return Prompt{Title: "Give this run full control of this Mac?", Message: msg, Allow: "Give full access", Phrase: GrantPhrase}
}

// requestGrant puts the grant to the person. It runs with the broker's busy
// lock held, so no agent action happens while the dialog is up.
func (b *Broker) requestGrant(ctx context.Context, c Caller, a GrantArgs) (*GrantInfo, error) {
	r := b.Runs
	if why := askerRefusal(r.Procs, c.PID, a.KeeperPID); why != "" {
		return nil, Errorf(CodeForbidden, "only the user asks for a desktop grant: %s", why)
	}
	if a.Profile == "" || !isCoderHost(r.Procs, a.KeeperPID) || len(r.Procs.Chain(a.KeeperPID)) == 0 {
		return nil, Errorf(CodeInvalid, "a grant needs a profile and the pid of the running coder host")
	}
	if len(a.Secrets) > maxSecrets || len(a.Passwords) > maxSecrets {
		return nil, Errorf(CodeLimit, "too many vault entries or password managers")
	}
	secrets := map[string]*GrantSecret{}
	for _, s := range a.Secrets {
		if s.Name == "" || s.Value == "" || s.Uses < 1 || s.Uses > maxSecretUses {
			return nil, Errorf(CodeInvalid, "a vault entry needs a name, a value and 1 to %d uses", maxSecretUses)
		}
		secrets[s.Name] = &s
	}
	for _, p := range a.Passwords {
		if CategoryOf(App{Name: p, BundleID: p}) != CategoryPassword {
			return nil, Errorf(CodeInvalid, "%s is not a password manager", quote(p))
		}
	}
	if b.Stopped() {
		return nil, Errorf(CodeStopped, "desktop control is stopped; run `monoagentcli desktop resume` first")
	}
	if r.Info(c) != nil {
		return nil, Errorf(CodeForbidden, "a run already holds a desktop grant; it cannot be changed, only ended")
	}
	ctx, done := b.cancellable(ctx)
	defer done()
	think := r.MinThink
	if think == 0 {
		think = defaultMinThink
	}
	shown := time.Now()
	yes, err := b.Asker.Ask(ctx, grantPrompt(a))
	data := map[string]string{"profile": a.Profile, "passwords": strings.Join(a.Passwords, ",")}
	if err != nil || !yes || ctx.Err() != nil || b.Stopped() || time.Since(shown) < think {
		_ = b.record(c, "grant_denied", data)
		return nil, Errorf(CodeDenied, "the grant was not given: the phrase was not typed, the dialog was declined or answered too fast")
	}
	id, err := newGrantID()
	if err != nil {
		return nil, err
	}
	if err := b.record(c, "grant_given", data); err != nil {
		return nil, Errorf(CodeUnavailable, "the record cannot be written, so no grant: %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	keeper, requester := r.Procs.Chain(a.KeeperPID), r.Procs.Chain(c.PID)
	if len(keeper) == 0 || len(requester) == 0 || keeper[0].Stamp == "" {
		return nil, Errorf(CodeInvalid, "the coder host or the asking command is gone")
	}
	r.g = &runGrant{id: id, profile: a.Profile, requester: requester[0], keeper: keeper[0],
		passwords: slices.Clone(a.Passwords), secrets: secrets, until: r.Now().Add(pendingTTL)}
	return r.infoLocked(c), nil
}

func (b *Broker) runGrant(ctx context.Context, c Caller, a GrantArgs) (*GrantInfo, error) {
	if b.Runs == nil {
		return nil, Errorf(CodeUnavailable, "this helper has no run grants: update it")
	}
	if a.Action != GrantRequest {
		return b.Runs.handle(c, a)
	}
	if !b.busy.TryLock() {
		return nil, Errorf(CodeBusy, "another action or question is in progress")
	}
	defer b.busy.Unlock()
	return b.requestGrant(ctx, c, a)
}
