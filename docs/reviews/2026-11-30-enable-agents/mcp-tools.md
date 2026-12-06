# mcp-tools: what would enable agents more through the MCP server

Snapshot: `/home/monoes/scratch/wt-enable` (origin/master, v0.310.0). All paths below are relative to it.

## Summary

1. The MCP server covers workflow authoring, tasks and coder sessions well, but an MCP-only agent hits three dead ends in the core loop: outputs over 4 KB are dropped whole, a run cannot be cancelled, detached or retried, and browser nodes cannot run at all.
2. Whole CLI areas have no tool: connections, profiles, data tables, the library, org runs, documents, the browser, crawl. An agent without a shell cannot see what it needs to build a working workflow.
3. Discovery costs turns and tokens: no way to list profiles except by failing a call, about 25 session/boss/mission tools listed to clients that can never use them, docs that point at CLI commands and are stale in one place.

## Findings (ranked by value)

### 1. An output item over 4 KB is replaced by a stub, with no way to read it
- Today: `workflow_run`, `workflow_status` and `node_run` pass every item through `RedactAndTruncateItems`. An item whose JSON is over 4 KB becomes `{truncated, original_bytes, note}`; nothing of the content is kept. A fetched web page, a model answer or a spreadsheet read is therefore invisible to the agent, and no tool reads the rest.
- Evidence: `internal/workflow/redact.go:64` (4 KB), `:165-186` (whole item replaced); `internal/mcp/tools_workflow.go:266`, `:360`; `internal/mcp/node_run.go:189`.
- Change: keep a head of the item (first N bytes plus its top-level keys), and add `workflow_output` (execution_id, node_id, item index, offset, limit, optional field path) to page through one item; or an `output_file` option that writes the full redacted item under the profile folder and returns its path.
- Effort: M. Verified in code. No issue found.

### 2. No tool lists or tests connections
- Today: an agent building a workflow cannot see which platforms are connected, which connection id to put in `credential_id`, or whether a token still works. It learns this only from a failed run. The CLI has `connect list`, `connect show`, `connect test`, `connect for-node <type>`, `connect resources <id>` (lists sheets, channels and the like).
- Evidence: no `connection_*` tool in `internal/mcp` (tool names: `tools.go:140-273`, `monoagent_tools.go:63-448`, `authoring.go:27-145`); CLI commands in `internal/cli/connect/connect.go`, `direct.go`, `resources.go`, `show.go`. `node_run` only reports "no connection found" after the fact (`node_run.go:288`).
- Change: add read-only `connection_list` (id, platform, label, status, expiry; no secrets), `connection_for_node` (type), `connection_test` (id), `connection_resources` (id).
- Effort: S-M. Verified in code. No issue found.

### 3. A run cannot be cancelled, detached or retried, and it dies with the server
- Today: `workflow_run` waits at most 600 s, then the agent polls `workflow_status`, which has no wait option. There is no cancel tool, and the server drops `notifications/cancelled`, so a client-side cancel changes nothing. The run is owned by the MCP process (`TriggerWorkflow` with the process's pid) and its engine stops when the client closes stdin, so a long run ends when the agent's client restarts. The CLI has `workflow cancel`, `workflow retry` and `workflow run --no-wait` (a live daemon adopts the run).
- Evidence: `internal/mcp/tools_workflow.go:240` (TriggerWorkflow), `:394-405` (clamp to 600 s), `:334-378` (status, no wait); `internal/mcp/server_handle.go:44-48` (all notifications ignored); `internal/mcp/engine.go:218-239` (Close stops engines); `internal/workflow/engine_run.go:297-316` (PersistOnly exists); `internal/cli/workflowrun/execution.go:228`, `retry.go:24`, `run.go:389`.
- Change: add `workflow_cancel` and `workflow_retry`; add `detach: true` to `workflow_run` (uses `TriggerWorkflowPersistOnly`, returns the id at once, says whether a daemon is alive to adopt it); add `wait_seconds` to `workflow_status`; honour `notifications/cancelled` by ending that call's wait.
- Effort: M. Verified in code. No issue found.

### 4. Browser and social workflows cannot run through MCP
- Today: the server's engine has no browser session wired, so `workflow_run` and `node_run` fail for every browser, social and `browser.jev` node, and the answer is "run through the CLI or the daemon". An agent with no shell stops there. The whole `browser` command group (tabs, open, click, type, fill, screenshot, a11y, console, network) also has no tool.
- Evidence: `internal/mcp/engine.go:320-323` (comment: never wired), `internal/mcp/node_run.go:28-30`; `internal/nodes/browserjev/node.go:589`; CLI: `cmd/monoagentcli/browser*.go`.
- Change: when a workflow contains a browser node, hand the run to the daemon (the detach path of finding 3) and wait on its status, instead of running it in-process. Separately, consider `browser_*` tools that call the same bridge the CLI uses. Whether the missing wiring is deliberate is not stated in the code beyond "never launches Chrome"; the bridge to the user's own browser launches nothing.
- Effort: M (hand-off), L (browser tools). Verified in code that it fails; the hand-off design is inferred.

### 5. Whole CLI areas with no tool
- Today, CLI only (each has `--json`): data tables (`table list|show|rows|create`, `internal/cli/datatablecli/table.go`); library (`library list|show|install|installed`, `internal/cli/librarycli/`), so an agent cannot find or install a ready automation; org runs (`org run|status|report|send|questions|answer|logs|events|costs`, `internal/cli/org/org.go`, `process.go`), so MCP can design an org (`org_create`, `org_role_*`) but not start it or see what it did; profile documents (`profile documents list|get`, `upload-document`, `internal/cli/profile/documents*.go`), only search exists; `profile info get|set` and `profile context`; people tags, status, posts and message read/unread/drafts (`internal/cli/people/`); `crawl` and `capture page`; `workflow versions|restore`, `workflow import|convert` (n8n), `workflow evaluate`; media `add|search|label` (only `vault_item_list` and `vault_item_get_path` exist); `list show|create|add-item` (only `social_list_list`).
- Evidence: full tool list in `internal/mcp/tools.go:140-273` against the command files named above.
- Change: in order of value to an agent: `table_*` (read and write rows), `library_search`/`library_install`, `org_run`/`org_status`/`org_report`/`org_send`, `document_list`/`document_get`, `workflow_import` (with n8n convert), `workflow_versions`/`workflow_restore`, `crawl`. Most are thin wrappers; where the logic lives in a cobra command, the `doctor` tool's pattern (run the own binary with `--json`, `internal/mcp/doctor_tool.go:40-85`) gives a tool in about 50 lines each.
- Effort: S each, L in total. Verified in code. Whether org run/observe was left out on purpose: not stated; treat as inferred.

### 6. No `profile_list`; the agent learns profiles from an error
- Today: every scoped tool needs `profile`, and the only way to learn the names is to call without one and read the refusal. The server's instructions say "Start with docs(topic) or workflow_list", and `workflow_list` fails without a profile. One wasted call per session, more for weaker models that retry with a guess.
- Evidence: `internal/mcp/profile_arg.go:139-141` (list only in the error); `internal/mcp/server_handle.go:165` (instructions); no profile tool in `tools.go:140-273`.
- Change: add global `profile_list` (id, name, folder, counts); name it first in `instructions()`; when exactly one profile exists, put its name in the instructions text.
- Effort: S. Verified in code.

### 7. About 25 tools are listed to clients that can never call them, with repeated long preambles
- Today: the registered server (`mcp --allow-mutations`) lists every `session_*`, `session_boss_*`, `mission_child_*`, `mission_budget_request` and ask tool to every client. Outside a coder turn each one answers `no_session`. Each carries the same 400 to 500 character intro, as do the 13 task tools. An ordinary Claude Code or Codex session pays for all of it in every request, and tool choice gets harder (over 110 tools).
- Evidence: `internal/cli/integrations/mcpregister.go:26` (registered args); `internal/mcp/tools.go:262-272` (all appended); `internal/mcp/session_tools.go:19-20`, `:29` (token from env), `boss_tools.go:24-26`, `mission_child_tools.go:25-26`, `task_tools.go:12-16`; `internal/mcp/apionly.go:26-42` (no filter in the default mode).
- Change: leave the session, boss and mission tools out of `tools/list` when the process holds no session token (a direct call keeps its explanatory refusal). State each intro once (server instructions or a `docs` topic) and keep one sentence per tool. This removes nothing an agent can use.
- Effort: S. Verified in code.

### 8. New workflows cannot be tried, and the tool text says they can
- Today: `workflow_run` refuses an inactive workflow. `workflow_create`, `workflow_template_instantiate` and `workflow_generate` all produce inactive ones, and their descriptions say "run it with workflow_run". The MCP error is the bare `trigger workflow: engine: workflow: workflow is not active`; the CLI adds "activate it first". There is no `dry_run` (the CLI's `workflow run --dry-run` prints the execution plan) and no one-off template run (`workflow templates run`, nothing saved).
- Evidence: `internal/workflow/engine_run.go:332-334`; `internal/mcp/tools_workflow.go:240-243` (no hint); `internal/cli/workflowrun/run.go:337-339` (CLI hint), `:391` (dry-run), `:126` (templates run); descriptions at `internal/mcp/monoagent_tools.go:89`, `authoring.go:137`.
- Change: add `dry_run: true` to `workflow_run` (validate plus plan, works on inactive drafts); add the activation hint to the MCP error, including the approval route when activation needs the person; correct the three descriptions; add `workflow_template_run` if the one-off run is allowed for an agent caller.
- Effort: S. Verified in code. See "deliberate limit" below for activation itself.

### 9. Reference docs are thinner than `ref`, CLI-shaped, and stale in one place
- Today: `docs` has 9 topics; `monoagentcli ref` also has `examples`, `tasks`, `browser`, `crawling`, `account` and a page per node type. The `commands` topic lists CLI commands, and `workflow_search` returns a `command` field with a CLI line rather than the tool call to make. The `nodes` topic says browser/social nodes are "NOT in the default build", which contradicts the catalog ("Built in by default").
- Evidence: `internal/mcp/docs.go:6-231`, `:100-101` (stale line); `internal/cli/ref/catalog/nodes_more.go:330`; `internal/cli/ref/examples.go`, `tasks.go`, `browser.go`, `crawling.go`; `internal/mcp/authoring_read.go:73-95` (CLI commands in results).
- Change: generate the MCP topics from the same source as `ref` (one catalog, two renderers); add `examples` and a `tools` topic mapping goal to tool sequence; return `next_tool` with arguments in `workflow_search`; fix the social line.
- Effort: S-M. Verified in code.

### 10. List tools lack filters and paging that the CLI has
- Today: `message_list` takes only `person_id` and `limit` (CLI: `--status`, `--unread`, direction); `person_list` has no `offset` (CLI has it), so an agent cannot go past the first page; `vault_item_list` has only `limit` (CLI `media search`); `workflow_list` returns no description or trigger type and has no paging; `hil_list` returns pending items only, so an agent cannot check how an earlier item was decided.
- Evidence: `internal/ai/chat/monoagent_tools_people.go:29-33`, `:293-296`; `monoagent_tools_vault.go:37-39`; `internal/cli/people/messages.go:118-120`, `people.go:192-193`; `internal/mcp/tools_workflow.go:54-59`; `tools_nodes_hil.go:179`.
- Change: add `offset` everywhere a `limit` exists and return `total`/`truncated`; add `unread`, `status`, `since`, `search` to `message_list`; `search`/`kind` to `vault_item_list`; `description` and `triggers` to `workflow_list`; `status` to `hil_list`.
- Effort: S. Verified in code.

### 11. Errors are text only, and the tool list is declared static
- Today: a failed call returns one text block with `isError`; the code (`not_found`, `invalid_input`, `limit`) is a prefix inside the sentence for some tools and absent for others, so an agent cannot branch on it reliably. `tools/list` declares `listChanged: false` although `--workflow-tools` adds and removes `wf_*` tools as workflows change, so clients keep a stale list until restart. No prompts are served.
- Evidence: `internal/mcp/server_handle.go:131-139` (structured dropped on error), `:54` (listChanged false); `internal/cli/integrations/mcp.go:114-115` (workflows read at every tools/list).
- Change: return `structuredContent: {code, message, hint, retryable}` on errors, with one code table; send `notifications/tools/list_changed` when the workflow tool set changes; optionally serve two or three prompts (build a workflow, work the board).
- Effort: S-M. Verified in code.

### 12. Task board: two CLI verbs missing
- Today: `task depend`/`undepend` and `task digest` have no tool; a lead can set `depends_on` only when adding a task, not afterwards.
- Evidence: `internal/cli/task/session_task.go` (depend, undepend), `internal/cli/task/agent.go` (digest); `internal/mcp/task_write.go:112-131`, `task_session.go:69-105`.
- Change: add `task_depend` (id, on, remove) and `task_digest`.
- Effort: S. Verified in code. Related pending work on missions: #1838 (not checked for overlap item by item).

## Blocked by a deliberate limit

- Activating a workflow an agent wrote needs the person's approval (`internal/workflow/publish.go:29-31`, `:780`), so create-then-run always stops at a person.
- `hil_approve` refuses items of a run the same session started, and all sends, form submits and site requests (`internal/mcp/tools_nodes_hil.go:246-248`).
- `node_run` never runs a program for an AI caller (`internal/mcp/node_run.go:120-123`).
- API keys, `org_grant_set` approval none, autonomy level full and task approve/edit/move are the operator's.
- An org role's process is refused the full tool set (`internal/cli/integrations/mcp.go:130-132`).

## What I did not check

- Grant mode (`mcp --grant`), the `api_*` tools, publication tools and the boss/mission tools beyond their listing; the last group is covered by #1746, #1810-#1838 and PR #1841.
- Behaviour at run time: nothing was built or run, so the failure texts for browser nodes and inactive workflows are read from code, not observed.
- The HTTP API (`httpapi`) and the OpenAI-compatible API as alternative agent surfaces.
- How monomind passes this server to its runtimes (which flags, which env), and whether monomind filters the tool list; that part belongs to the monomind repo.
- Whether each missing area in finding 5 was left out on purpose; no design note was searched for beyond the code comments cited.
- Closed issues and merged PRs; only the open issue list was read, and no open issue covers the MCP tool surface.
