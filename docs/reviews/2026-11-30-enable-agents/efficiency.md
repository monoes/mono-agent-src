# Efficiency: speed and cost of agent work

Snapshot `/home/monoes/scratch/wt-enable` (v0.310.0), read only. Nothing was run or measured: every size and time below is read from code, not timed.

## Summary

1. The largest avoidable cost is context that is re-sent or re-read: the lead's system prompt changes between turns (which should defeat the prompt cache on a resumed session), every worker loads the user's whole CLI setup, and a claude conversation is compacted only at 800,000 tokens (other runtimes never).
2. Every coder message pays a fixed start-up of several `monomind` process starts (up to five handshakes and a runtime scan) because each turn is a new process and the caches live in memory.
3. Parallelism is off by default in two places: writers queue behind one lease outside missions, and `agent.ask` runs its items one at a time.

## Findings, ranked by value

### 1. The lead's system prompt changes from turn to turn, so a resumed session likely loses its prompt cache
- **Today:** each turn rebuilds the system prompt with a live profile summary: the five most recent open task titles with status, recent document, people and workflow names, per-status task counts and the browser extension's state. Any task moving, a new document or the extension reconnecting changes the text. monomind appends that text to the Claude Code preset, so it sits before the whole conversation. A changed system prompt means the resumed history is read at full input price instead of the cached price.
- **Evidence:** `internal/cli/chat/chat_coder.go:84-87,148` (built per turn); `internal/profilectx/profilectx.go:169-198,294-311` (volatile content); monomind `packages/@monomind/cli/src/orgrt/agent-runner-claude-settings.ts:54` (`append`). Workers have the same issue: `internal/dynorg/conductor_run.go:343` and `internal/dynorg/workspace.go:76-90` rebuild the section each turn and after `org_roster`, so a veteran resumed with `org_message` gets a different system prompt.
- **Change:** freeze the block per conversation (store it when the conversation is created) or send it as part of the first user message; refresh on demand through the existing `monoagentcli profile context --json`. Keep the system prompt byte-identical across turns of one conversation.
- **Effort:** S-M. **Status:** the per-turn rebuild is verified in code; the cache loss is inferred from how prefix caching works and was not measured (per-turn `cache_read` figures would confirm it).

### 2. Every worker loads the user's full CLI setup and a long fixed prompt
- **Today:** workers run with setting sources `user,project,local`, the same as the lead. A read-only research worker on a cheap model therefore starts the user's MCP servers, hooks, skill listing and instruction files. On top of that its system prompt carries the role body (up to 12,000 characters), each skill (up to 6,000 each), the profile section (up to 6,000) and the full browser rules (about 2,300 characters) for every profile except research, whether or not the brief touches a browser.
- **Evidence:** `internal/cli/chat/chat_org.go:175-178` (`Settings: monomind.CoderSettings`); `internal/monomind/coder.go:28`; `internal/dynorg/prompt.go:10-11,17-34,38-46`; `internal/dynorg/workspace.go:57`.
- **Change:** choose setting sources per access profile (research and review: `project` only); replace the inline browser rules with one line pointing at `monoagentcli ref browser` unless the role is a browser one; cap role plus skills together.
- **Effort:** M. **Status:** verified in code; token sizes not measured. The lean-setup part may belong in monomind (it has org "loadouts").

### 3. Fixed start-up cost on every coder message
- **Today:** one message runs, before the agent starts: a capability handshake (`monomind --version --json`), a runtime scan (which does its own handshake, then `monomind agent scan --json`, 60 s limit), another handshake in `EnsureIn`, and for a resumed claude session two more handshakes around the turn. Each is a Node process start. The in-memory caches (5 minutes) do not help because a turn is its own `monoagentcli` process. A new conversation runs the readiness check twice (folder set-up, then the turn).
- **Evidence:** `internal/cli/chat/coder.go:443,461,569`; `internal/monomind/exec.go:221-224,330-331,471-478`; `internal/monomind/pin.go:193-201`; `internal/monomind/capabilities.go:121-148`; `internal/cli/chat/chat_coder.go:145,170,371`; turn launched as a child process at `internal/cli/chat/coder_host_exec.go:274`.
- **Change:** cache the handshake and the scan on disk, keyed on the monomind binary's path, size and modification time (an upgrade changes the key); let the session host pass the result to the turn it starts.
- **Effort:** S. **Status:** call sites verified; that the host starts one process per turn is inferred from line 274 only; seconds saved not measured.

### 4. Compaction comes late, and only for claude
- **Today:** a claude conversation is compacted when a turn's peak context reaches 800,000 tokens, and only at the end of that turn. Until then every model call re-reads up to that much. Other runtimes get a warning ("Consider a new conversation") and nothing else. The `/compact` call runs on the lead's model and effort.
- **Evidence:** `internal/cli/chat/chat_coder_journal.go:279-298,314,330-375` (options copied at 359).
- **Change:** make the threshold a setting relative to the model's window with a lower default; for runtimes without `/compact`, do what `org_compact_worker` already does for workers (ask for a summary, start a fresh session from it: `internal/dynorg/tools.go:73`); let the agent ask for a compaction itself.
- **Effort:** M. **Status:** verified in code.

### 5. Outside a mission, writers run one at a time
- **Today:** the default is one shared write lease, so two workers that edit files queue, and the lead may not edit while a writer runs. A worktree per writer exists and is the default only for a mission in the planning state inside a git work tree.
- **Evidence:** `internal/cli/chat/coder.go:133-134`; `internal/cli/chat/chat_mission.go:131-141`; `internal/dynorg/prompt.go:117-118,125-126`; `internal/dynorg/conductor_run.go:192-197`.
- **Change:** use isolated writers by default for any dynamic-org turn in a git work tree with a commit, as missions do.
- **Effort:** S. **Status:** verified in code. Related: #1823 and #1824 are bugs in isolated writers and should land first.

### 6. `agent.ask` handles items one by one, each as a full agent start
- **Today:** the node's `concurrency` defaults to 1, and every item is its own `monomind agent exec` (a CLI agent start). A workflow that classifies 100 rows runs 100 agent starts in sequence unless its author knew to raise the setting. There is no way to send several items in one prompt.
- **Evidence:** `internal/nodes/agent/ask.go:44,126-164,378-398`; `internal/nodes/agent/ask_schema.go:25`.
- **Change:** raise the default (for example 4) when the node has no memory; add a batch size option that sends N items in one prompt and expects an array back.
- **Effort:** S for the default, M for batching. **Status:** verified in code. The guardrails and evaluation judge nodes also make one agent start per call (`internal/nodes/guardrails/llm.go:141`, `internal/nodes/evalnode/judge.go:156`); their loops were not read.

### 7. Hooks in monomind-initialised folders add noise to every tool call (monomind)
- **Today:** in this session, which runs in a monomind-initialised folder, every Grep and Glob got a `[MONOGRAPH_HINT]` line appended, usually naming an unrelated file (a search for a Go function returned a hint about a Chrome extension script), most of them twice. The session-start hook printed the same 1,500-character instructions twice, and the prompt hook printed its `[PICK]` line twice. Coder folders are set up by the same `monomind init`.
- **Evidence:** observed in this session's tool results; `internal/monomind/coder.go:147-207` (coder folders run `monomind init --target <runtime>`).
- **Change (monomind):** emit a hint only when the match is strong, never twice, and register each hook once.
- **Effort:** S. **Status:** the noise is observed directly; that coder folders get the same hooks is inferred.

### 8. One-shot decisions start a whole agent CLI
- **Today:** the org decider, capture summaries and the pursuit judge each run a tool-less, single-answer call through `monomind agent exec`, which starts an agent CLI in an empty folder. Jev already has direct provider adapters that answer the same kind of question in one HTTP call.
- **Evidence:** `internal/orgdecide/decider.go:122-158`; `internal/capturesummary/runner.go:33-50`; `internal/missionpursuit/judgemodel/judgemodel.go:119`; `internal/jev/providers/anthropic/anthropic.go:42`.
- **Change:** let tool-less one-shot calls use the decision-provider path when one is configured, keeping the runner as fallback.
- **Effort:** M. **Status:** call sites verified; the time and cost difference is inferred. This touches the standing choice that AI goes through the runner, so it is the owner's call.

### Already filed (not repeated)
- `org_wait` returns after at most 100 s and repeats full reports: #1828.
- `org_roster` returns every profile's rules on each call: #1837.
- Claude's cumulative cost across `--resume` distorts spend and caps: #1744.
- Release reruns all tests instead of accepting the PR's run: #1804.

## Blocked by a deliberate limit
- A coder turn gets no mono-agent tools, only the CLI through its shell (`internal/cli/chat/coder_monoagent.go:14-19`), so each mono-agent action costs a process start and a tool round trip.
- Chat Bash calls must be one plain command with no pipes or `&&` (`internal/cli/chat/chat_prompts.go:283`), so output cannot be filtered before it enters context.

## Not checked
- No timing or token counts: handshake and scan duration, prompt sizes in tokens, and actual cache hit rates are unmeasured.
- How models are picked when the lead leaves `model` out (the Staffer and Jev chooser), and whether cheap models are really chosen for research.
- The size of `ref nodes`, `ref commands` and `node schema` output that prompts send agents to read.
- The MCP server (`internal/mcp`): tool count, description size and its execution polling.
- Mission and open-ended scheduling (covered by #1838 and PR #1841), the browser command path, and the GUI.
- monomind beyond the two files cited; whether its loadouts already cover finding 2.
