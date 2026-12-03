# Enable review: memory and knowledge (2026-11-30)

Area: documents search, vault, task sessions, task board, capture, learning across runs and profiles.
Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). All paths below are relative to it.

## Summary

1. Agents can write knowledge but mostly cannot read it back: the knowledge graph has one reader (the general chat), agent-written documents are never indexed, and nothing records what a coder session, mission or task session learned.
2. The MCP surface for this area is thin next to the CLI: one search tool with one argument, no document, capture or media write tools, no task paging, no artifacts on `task_get`, no session creation.
3. Several small prompt and output defects cost turns today: a command that does not exist in the profile block, a capture reader that returns up to 25 MB of base64, two tool descriptions that contradict the code.

No open issue covers any of these (searched open issues for knowledge, documents, memory, capture, vault, task board).

## Findings, ranked by value

### 1. The knowledge graph is written by five sources and readable by one agent kind
- Today: people, messages, media vault items and workflow-run outcomes (including failure classes and "edited after failure, then succeeded" fixes) are ingested into the profile knowledge graph. Only the general chat can search it. Coder sessions, mission leads and workers, org roles and external MCP clients have no tool and no CLI command for it, and their prompt does not mention it. Run memory in particular is collected and then never shown to the agents that build and repair workflows.
- Evidence: writers at `internal/storage/repository.go:93,307`, `internal/storage/repository_messages.go:187`, `internal/vault/vault.go:218`, `internal/cli/people/import.go:197`, `internal/monomind/runmemory.go:223`. Only reader: `internal/cli/chat/chat_run.go:371,426` (`memory_kg_search` in `internal/cli/chat/kgtools.go:35`). No `memory`/`kg` CLI command exists (`Use:` grep: only `org memory <name>`, statistics, `internal/cli/org/org.go:378`). No such tool in `internal/mcp` (tool-name grep). `SearchKnowledge` drops every non-excerpt result (`internal/monomind/docsync.go:365`).
- Change: add `monoagentcli memory search <query>` (wraps `runKGTool`'s profile scoping), an MCP `memory_search` tool, and one line in `profilectx.Block`. Give workflow authoring agents the run-memory entity of the workflow they are editing.
- Effort: S-M. Verified in code.

### 2. Documents an agent writes are never indexed, so later agents cannot find them
- Today: `save_document` and any file an agent writes into the profile folder are registered as documents but not indexed. Only `upload-document` and a per-id `documents index <id>` index a non-capture document; `documents index --all` covers browser captures only. Captures index themselves through the bridge. So a report from one run is invisible to `search-knowledge` in the next unless a person clicks Index.
- Evidence: `internal/ai/chat/monoagent_tools_vault.go:205` (register only); `IngestDocument` has one caller, `internal/cli/profile/documents.go:37`, reached from lines 87 and 327; `--all` goes to `captureindex` which skips rows without a capture dir (`internal/cli/profile/documents.go:299,370`, `internal/captureindex/captureindex.go:178`); `documents sync` reconciles rows only (`internal/cli/profile/documents_sync.go:88-97`).
- Change: index on `save_document`; make `documents index --all` include unindexed and stale non-capture documents; have `documents sync` (or the daemon) queue new discovered documents for indexing.
- Effort: S-M. Verified in code.

### 3. Nothing is learned from coder sessions, missions or task sessions
- Today: when a task session closes or a task is verified or fails, its goal, result, verdict notes and artifacts stay in the tasks tables. No agent in a later session is told "this was tried before, here is what worked". There is also no way for an agent to leave a note for future agents of the same profile.
- Evidence: the only graph writers are the five in finding 1; a grep of `internal/` for lesson/learned/learning finds no feature; `profilectx.tasksSection` lists personal-board titles only (`internal/profilectx/profilectx.go:171,185`).
- Change: on session close and on task verify or fail, ingest a short outcome record (goal, acceptance, result, verdict, artifact refs) into the profile knowledge store; add an agent `note add` / `note search` pair (CLI and MCP) for profile-scoped lessons; surface the closest few in the lead's first turn.
- Effort: M-L. Absence verified by grep; the design is a proposal.

### 4. Reading a capture returns the screenshot as base64, and there is no way to read in sections
- Today: `profile documents capture <id> --json` always inlines `screenshot.png` as a data URL (up to 25 MB) next to up to 2 MB each of readable, summary and transcript. Text mode prints only the readable text, so summary and transcript are reachable only through the JSON that carries the screenshot. The profile block tells agents to read "in sections, not cut off with head", but no flag selects a part or a range.
- Evidence: `internal/cli/profile/documents_view.go:114-120,122-147,183-184` (no flags on the command); prompt text at `internal/profilectx/profilectx.go:297`.
- Change: `--part readable|summary|transcript|meta` (default: all text, no screenshot), `--offset/--limit` in characters or headings, `--screenshot-path` returning the file path instead of bytes.
- Effort: S. Verified in code.

### 5. Search results cannot be followed up, filtered or bounded
- Today: `search-knowledge` and `profile_document_search` take one query string. Results are `{Path, Excerpt, Score}` (PascalCase, no JSON tags): no document id, title, URL, source kind or tags, so an agent cannot go from a hit to `documents get/capture <id>` without listing every document and matching paths. No limit, no tag or source filter, although documents carry tags (`documents tag search`). Each search starts two monomind processes with a 30 s timeout each. An empty result does not say how many documents are unindexed.
- Evidence: `internal/monomind/docsync.go:227-231,290-296,336`; `internal/cli/profile/documents.go:404-436`; `internal/mcp/monoagent_tools.go:153-159`; tags at `internal/cli/profile/documents_tag.go:126`.
- Change: join hits to `vault_documents` and return `id, title, url, source, tags, indexed_at`; add `limit`, `tag`, `source` (documents or captures); on zero hits report indexed and unindexed counts. Latency cost is inferred, not measured.
- Effort: S-M. Verified in code (latency inferred).

### 6. MCP has no document, capture or media write tools
- Today: an external or mission agent on MCP can search documents and list media, nothing else. The CLI has `documents list/get/capture/index/tag`, `upload-document`, `media add/search/label`, `capture list`; chat has `save_document` and `save_image`. None is adapted. `vault_item_list` takes only `limit`: no search, kind or label filter, while `media search` exists.
- Evidence: full tool-name list of `internal/mcp` (non-test); `internal/mcp/monoagent_tools.go:133-160`; chat tools at `internal/ai/chat/monoagent_tools_defs.go:70-78`; CLI at `internal/cli/profile/documents.go:124-127`, `internal/cli/image/image.go:35-48`.
- Change: adapt `document_list`, `document_get` (with the part and range options of finding 4), `document_save`, `document_index`, `document_tag`, `vault_item_add`, and add `query`/`kind` to `vault_item_list`. `chatToolHandler` already makes each a few lines.
- Effort: M. Verified in code.

### 7. The profile block points agents at a command that does not exist, and omits half the area
- Today: every coder lead, dynamic-org worker and mission agent is told to "ask `monoagentcli vault`" for vault items. There is no `vault` command; the section counts `vault_secrets`, whose command is `secret list`. The block never mentions the media vault (`monoagentcli media`), task sessions (it counts `session_id IS NULL` tasks only) or the knowledge graph.
- Evidence: `internal/profilectx/profilectx.go:108,171,302`; no `Use: "vault"` or alias anywhere (grep of `cmd/` and `internal/cli`); media command at `internal/cli/image/image.go:27`.
- Change: fix the command to `monoagentcli secret list`; add lines for media, open task sessions and memory search.
- Effort: S. Verified in code.

### 8. `task_list` over MCP cannot page or search
- Today: at most 200 tasks per call, with `truncated: true` and no offset or cursor. A board may hold 2,000 open tasks, so tasks past the first 200 of a column are unreachable through MCP. There is no text search in MCP or CLI, so "is there already a task about X" means reading the whole board. The store already filters by source, claimant and stale lease; MCP does not expose those.
- Evidence: `internal/mcp/task_read.go:32-36,68-104`; `internal/tasks/model.go:244-250`; CLI flags at `internal/cli/task/read.go:344-349`.
- Change: add `query` (title and notes), `after` (id cursor), `source`, `claimed_by`, `stale` to `task_list`; add `--query` to the CLI.
- Effort: S-M. Verified in code.

### 9. `task_get` over MCP hides a session task's artifacts
- Today: a worker attaches evidence with `task_artifact`; a verifier on MCP cannot read it back. `task_get` loads the session task detail and keeps only the task. The CLI's `task show --json` returns the artifacts.
- Evidence: `internal/mcp/task_read.go:135-142` (drops `det.Artifacts`); `internal/tasks/session_model.go:217-220`; `internal/cli/task/read.go:447-453`.
- Change: add `artifacts` to `taskGetResult` for session tasks.
- Effort: S. Verified in code. Touches the same path as #1819; not the same defect.

### 10. MCP agents cannot open a draft session or add a dependency later
- Today: the CLI lets an agent start a draft session (`task session new`) and add dependencies to an existing task (`task depend`). MCP has `task_session_list/get` and `depends_on` only at `task_add`, so an MCP agent that discovers an ordering constraint after planning has no tool for it.
- Evidence: `internal/cli/task/session.go:213-259`, `internal/cli/task/session_task.go:336-371` (both agent-callable); MCP tool list in `internal/mcp/task_session.go:29-121`, `internal/mcp/task_write.go:112-131`.
- Change: add `task_session_new` (draft only, as the CLI) and `task_depend`.
- Effort: S. Verified in code.

### 11. Two tool descriptions contradict the code
- Today: chat's `save_image` says content may be "a local file path"; the handler rejects anything that is not base64 or SVG, so an agent that passes a path loses a turn. Chat's `search_profile_documents` is described as searching "résumé, cover letters, etc.", so the model does not use it for captured pages, which it also searches (the MCP description was updated, the chat one was not).
- Evidence: `internal/ai/chat/monoagent_tools_defs.go:67,74-76` against `internal/ai/chat/monoagent_tools_vault.go:236-252` and `internal/mcp/monoagent_tools.go:154`.
- Change: correct both strings; consider accepting a path inside the profile folder for `save_image`, since base64 of a generated image is costly in tokens.
- Effort: S. Verified in code.

### 12. Saving a page to the second brain needs an open browser tab
- Today: `capture page` captures a tab of the connected browser. An agent holding a URL or fetched text has no single command to store it as a searchable capture with URL and title; it must write a file and upload it, which loses the capture metadata.
- Evidence: `internal/cli/capture/page.go:22-49,65-71` (bridge required, `--tab` or active tab only).
- Change: `capture add --url U --title T --file readable.md` that writes a capture envelope directly and queues indexing.
- Effort: M. Verified that no such command exists; the value is inferred.

## Blocked by a deliberate limit

- A task claim belongs to one MCP server process (`agent:<client>#<random>`): after a restart the agent cannot comment on, finish or release its own task until the lease ends (`internal/mcp/task_actor.go:22-28,85-92`, `internal/mcp/task_write.go:49-50`).
- MCP agents add personal-board tasks to Inbox only and cannot edit, move, approve or archive (`internal/mcp/task_write.go:33-35`).
- Knowledge search is one profile at a time; there is no cross-profile search (`internal/monomind/docsync.go:257-268`, `internal/profilectx/profilectx.go:284`).
- `memory.runs` is operator-only to change.

## Not checked

- Nothing was run: no build, tests, CLI or monomind. Latency and behaviour claims are from reading code.
- monomind's side of `knowledge_search`, `knowledge_ingest` and `memory_kg_*` (ranking, chunking, limits). Findings 1, 2 and 5 may need a matching change there; none is confirmed as a monomind defect.
- Mission tools in `internal/dynorg` (`mission_status` and the rest), covered by #1838 and PR #1841; I did not diff that branch against these findings.
- The capture pipeline beyond the CLI entry points (classify, export/import, summaries, `capture task`), the extension side, and the desktop app's documents and task screens.
- Credential vault behaviour (`secret` commands and agent-access), people and messages.
- Whether org roles (monomind org runtime) get any memory tools of their own from monomind.
