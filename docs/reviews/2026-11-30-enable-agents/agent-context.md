# agent-context: what an agent knows inside a turn

## Summary

- The coder lead is well briefed; the scoped assistant chat, dynamic-org workers and MCP clients are not: they get type names without config schemas, pointers to commands that do not exist, and a reference manual that omits whole command groups.
- Most fixes are small text or wiring changes: reuse what `node schema`, `workflow validate`, `profilectx` and `ref` already produce in the places that lack them.
- Everything below was read in the snapshot (`/home/monoes/scratch/wt-enable`, v0.310.0). Nothing was run, so output sizes and agent behaviour are inferred where marked.

Paths are relative to the snapshot root.

## Findings (ranked by value)

### 1. The scoped assistant chat cannot learn a node's config, validate, wire or parametrise a workflow
- **Today:** the tools chat is told to build with `create_workflow` + `add_workflow_node` + `run_workflow`. `list_node_types` returns bare type strings. There is no schema tool, no validate tool, and `run_workflow` takes no input and has no dry run. `add_workflow_node` stores any config unchecked and has no connection argument; `connect_nodes` exists only in the canvas tool set. The Bash scope allows `monoagentcli workflow …` and `org …` only, so `node schema` is out of reach and the prompt never mentions `workflow validate`. The agent guesses config keys from one sentence ("username/credential_id, targets, keywords, message").
- **Evidence:** `internal/ai/chat/monoagent_tools_defs.go:31-58` (tool list); `internal/ai/chat/monoagent_tools_workflows.go:351-369` (types only), `:378-404` (no config check, no edges), `:283-314` (run: id + confirm only); `internal/cli/chat/chat_prompts.go:269-278` (Bash prefixes), `:282-292` (Bash prompt). The MCP server already has `node_schema`, `workflow_validate`, `workflow_inputs`.
- **Change:** add `get_node_schema`, `validate_workflow` and `connect_workflow_nodes` tools, plus `input` and `dry_run` on `run_workflow`, backed by the same code as the MCP tools. Have `add_workflow_node` return validate's issues for the new node. Add one line on `workflow validate` to the Bash prompt.
- **Effort:** M. **Verified in code.** No existing issue found.

### 2. Prompts point at commands that do not exist
- **Today:** (a) the profile block ends its vault line with "ask `monoagentcli vault`" and the workspace rules say "credentials -> the vault", but there is no `vault` command; the command is `secret` (`list`, `get`, `agent-access`). (b) The send rule tells the lead and workspace workers to "queue it with `monoagentcli hil ...`", but `hil` has no subcommand that queues a send: it has list, pending, approve, reject, resolve, sends, show, edit, attachment, recipient, allow, expire. An agent spends turns on `--help` and "unknown command" errors.
- **Evidence:** `internal/profilectx/profilectx.go:302`; `internal/dynorg/workspace.go:94-100`, `:110-113`; root command list `cmd/monoagentcli/root.go:103-157` (no vault); `internal/cli/hil/hil.go:82,349,396`, `internal/cli/hil/send.go:140-412`, `internal/cli/hil/pending.go:109`; `internal/cli/secret/secret.go:164-329`.
- **Change:** name `secret list` / `secret get <name>` in both texts. Replace "`hil ...`" with the real path: which send commands and nodes create the pending item, and `hil sends` / `hil show <id>` to check it. Add a test like the existing command-tree test for `monoagentPrompt` that resolves every backticked command in `profilectx.Block`, `workspaceRules`, `sendRule` and `BrowserRules` against the real tree.
- **Effort:** S. **Verified in code** (the missing commands). How a send is actually queued is **inferred** from `agentSendEnv` (`internal/cli/chat/chat_coder.go:476-485`).

### 3. `ref commands` omits whole command groups and is one unfiltered dump
- **Today:** workers are told "`monoagentcli ref commands` lists what it can do" and the lead is told to prefer `ref` to `--help`. The catalogue is hand-written and has no entry for `hil`, `secret`, `documents`, `application`, `aitask`, `chat`, `automation`, `summary`, `doctor`, `extension`, `capture`, `crawl`, `table`, `image`, `record`, `jev`, `mcp`, `httpapi`, `api`, `doomsday`, `update`, or `agent scan` (only `agent purposes`); `org` and `browser` have their own pages but no entry. The command takes no argument, so every call prints the full catalogue: about 95 KB of source text, of which about 48 KB is `coder sessions` and `task session` operator commands.
- **Evidence:** `internal/cli/ref/catalog/catalog.go:24-27`; entry names in `internal/cli/ref/catalog/commands*.go`; `internal/cli/ref/commands.go:12-39` (args ignored); `cmd/monoagentcli/root.go:103-157`; `internal/dynorg/workspace.go:95`, `internal/dynorg/prompt.go:41-43`.
- **Change:** `ref commands` prints a one-line-per-group index generated from the cobra tree, so nothing can be missing; `ref commands <group>` prints that group, with the hand-written examples layered on top. Add `--json`.
- **Effort:** M. **Verified in code** (missing entries, no filter). Token cost of the dump is **inferred** from file sizes.

### 4. The profile block lists social logins only, not the connections a workflow needs
- **Today:** "Connected accounts" reads `crawler_sessions` only. OAuth and API-key connections (Gmail, Slack, GitHub, Linear and the rest) live in the `connections` table and are never mentioned, so an agent cannot tell which service nodes will work without probing. The block also says nothing about whether the daemon is running (active triggers fire only then) or how many approvals wait for the user.
- **Evidence:** `internal/profilectx/profilectx.go:99`, `:201-215`, `:280-312`; `internal/connections/storage.go:214` (`ListAll` by profile); `internal/cli/chat/coder_monoagent.go:72` (daemon caveat is prose only).
- **Change:** add "Connections: gmail, slack, … - ask `connect list`" (platform names only), a daemon line (running or not), and a pending-approvals count. Each is a single query or probe.
- **Effort:** S. **Verified in code** (the gap). Daemon and approval probes being cheap is **inferred**.

### 5. MCP `docs` covers 8 topics, is hand-copied, and tells agents social nodes are missing
- **Today:** the MCP server's `docs` tool has publication, commands, nodes, expressions, workflow, templates, connections, org. `ref` has 15 topics; `tasks`, `browser`, `examples`, `crawling`, `api`, `account` are absent, although the server's own instructions send agents to the task board. The `nodes` topic says social nodes are "NOT in the default build", which is the opposite of the current default; an MCP agent will not try them. The `commands` topic is a second hand-kept list.
- **Evidence:** `internal/mcp/docs.go:3-6` (hardcoded mirror), `:100-101` (stale line), `:29-63`; `internal/cli/ref/ref.go:68-84`.
- **Change:** move the `ref` page texts into a package both `ref` and `internal/mcp` import, serve every topic, and fix the social line now.
- **Effort:** S for the line, M for the shared source. **Verified in code.**

### 6. Workers get a list of command names where the lead gets a build recipe
- **Today:** the lead's prompt has the discover, build, validate, dry-run recipe with the exact invocation. A worker's prompt is role + skills + profile rules + profile section; an `automation` worker is told only "`ref commands`, `workflow`, `automation`, `node`". The worker the lead delegates automation to therefore knows less than the lead and rediscovers the flow each time.
- **Evidence:** `internal/cli/chat/coder_monoagent.go:61-85`; `internal/dynorg/conductor_run.go:343`; `internal/dynorg/prompt.go:37-49`.
- **Change:** move the recipe into `dynorg` and append it for the workspace, automation and QA profiles.
- **Effort:** S. **Verified in code.**

### 7. The scoped assistant chat gets no profile block
- **Today:** coder leads and workers get the profile block. The tools chat gets the folder taxonomy, the tool notes and the Bash notes, with the profile id appearing only inside a command example. It does not know the profile's name, accounts, or what exists, and spends tool calls listing.
- **Evidence:** `internal/cli/chat/chat_run.go:306-421` (prompt assembly, no `profilectx`); `internal/cli/chat/chat_coder.go:84-88` (coder has it).
- **Change:** append `profilectx.Block` to tools turns, under the same setting that governs it for coder turns.
- **Effort:** S. **Verified in code.** Whether leaving it out was deliberate (messages can reach this turn) is not recorded in the code; if it was, move this to the section below.

### 8. The workflow-builder (canvas) prompt lists no triggers and no node descriptions
- **Today:** the catalogue in the canvas system prompt comes from the executor registry, which has no `trigger.*` types, and every entry has an empty description. The builder is not told which triggers exist, though activation needs one; `list_available_nodes` suggests the categories 'trigger' and 'action', which return nothing useful. It has no schema tool either (finding 1).
- **Evidence:** `internal/cli/chat/chat_prompts.go:45-75`, `:218-230`; `internal/ai/chat/tools_nodes.go:200-212`; `internal/ai/chat/tools.go:221-229`; compare `internal/ai/chat/monoagent_tools_workflows.go:359` (adds triggers).
- **Change:** add `triggerNodeTypes()` to `registryNodeTypes`, fill descriptions from the node docs, fix the category hint.
- **Effort:** S. **Verified in code.**

### 9. Agent-facing knowledge that exists only in the repo's AGENTS.md
- **Today:** AGENTS.md is 507 KB and stays in the repo. An agent on an installed binary has `ref`, which has no page for: approvals from an agent's side (what `awaiting_approval` means, how to wait and resume), vault agent access (`secret agent-access` levels and what a refusal means), missions and coder sessions as a concept (only a flat command list), decision models, chat cards. Each is a section in AGENTS.md (lines 309, 2412, 2985, 4367, 4474, 4603).
- **Evidence:** `internal/cli/ref/ref.go:68-84`; AGENTS.md headings; no `go:embed` of AGENTS.md found under `internal/`.
- **Change:** add `ref hil`, `ref secrets`, `ref missions`, each a short agent-side page cut from the AGENTS.md section, and list them in the prompts next to `ref browser`.
- **Effort:** M. Topic list **verified in code**; "not embedded" is **inferred** (`cmd/` was not searched for an embed).

### 10. About 55 of 191 node schemas declare no outputs
- **Today:** `node schema` gives `outputs` "for most nodes". 136 of the 191 schema files contain an `outputs` key. For the rest an agent wiring `{{ $json.x }}` must run the node to learn its keys, and `workflow validate` cannot warn on an unknown upstream field.
- **Evidence:** `internal/workflow/schemas/*.json` (191 files; `"outputs"` in 136); AGENTS.md:169-178.
- **Change:** fill the missing ones (a test can require the key), starting with service and comm nodes.
- **Effort:** M-L. Counts **verified**; which nodes lack it was not listed.

### 11. A worker whose skill text cannot be loaded gets only the skill's name
- **Today:** when a skill's text is empty the worker prompt says "Use the X skill if it is available to you"; the worker has no skill tool of its own in most runtimes, so the skill is lost silently. Skill text is cut at 6000 runes and the role body at 12000 with a bare "…(cut)", with no path to read the rest.
- **Evidence:** `internal/dynorg/prompt.go:8-12`, `:63-70`, `:157-163`; `internal/dynorg/monomindlib.go:204-219`.
- **Change:** on a failed load, tell the lead in the `org_spawn` result; on a cut, append the file path so the worker can read the remainder.
- **Effort:** S. **Verified in code**; the effect on workers is **inferred**. Partly monomind's (`org skills show`).

## Already tracked, not repeated
- #1827: the mission lead prompt names tools and phases the turn does not have.
- #1812: the open-ended boss is given the mission lead's prompt.

## Blocked by a deliberate limit
- Coding-access and boxed turns get no mono-agent section and no profile block (`coder_monoagent.go:45-53`).
- With app access off, the profile block is withheld from lead and workers (`chat_coder.go:82-88`, `workspace.go:59-68`).
- The tools chat's Bash scope excludes `node`, `secret`, `connect` on purpose (`chat_prompts.go:232-241`); finding 1 proposes tools, not a wider scope.
- Synced messages and people threads never reach a shell turn or an AI task's context (`aitask/context.go:61-63`).

## Not checked
- PR #1841 (`origin/integration/modes-1128`) was not diffed; a finding here may already be touched there.
- monomind's own prompts, its org-role prompts and `agent exec` tool descriptions.
- The A2UI prompt snippet, the confined apply-task prompt, the page-read prompt, the wrap-up and isolated-lead prompts, the extension side panel.
- Error messages inside node executors and whether `--json` errors carry hints beyond `workflow validate`'s.
- The `ref node` pages for individual types, and the per-node catalogue's accuracy.
- Nothing was built or run: output sizes, token costs and how models behave with these prompts are inferred.
