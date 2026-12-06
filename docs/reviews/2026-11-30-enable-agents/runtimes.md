# Runtimes and models: what would enable agents more

Area: runtimes and models through the monomind runner (Codex, Gemini, OpenRouter and others versus Claude), and the OpenAI-compatible API.
Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). Runner: local monomind checkout, `package.json` 2.29.6. Paths below are relative to the snapshot unless they start with `monomind:` (= `packages/@monomind/cli/src/orgrt/` in the monomind checkout).

## Summary

1. Claude is the only runtime with native caller tools, native images and PDFs, context compaction and reliable cost; every other runtime gets tools through a text protocol capped at 10 rounds per turn, and files only as paths.
2. The OpenAI-compatible API is text-only chat: it refuses image input and `json_schema`, has no `/v1/responses` or embeddings, and tool calling restarts the agent process after every single call.
3. Smaller gaps cost turns: the `agent.ask` node cannot pass files or effort, there is no Gemini CLI runtime, model lists for OpenRouter runtimes are five hard-coded ids, and spend is unknown on most non-Claude runtimes.

## Findings, ranked by value

### 1. Non-Claude runtimes get caller tools through a text protocol with a fixed 10-round cap (monomind + mono-agent)
- Today: on every runtime except claude and vercel, the tools mono-agent hands a turn (`org_*`, mission and session tools, `agent.ask` tool nodes) are rendered into the system prompt and parsed back out of fenced text. A message stops running tool calls after 10 rounds. A Codex or OpenCode lead of a dynamic org or mission is cut off mid-plan with `tool_round_cap`; mono-agent only reports it as "limit reached".
- Evidence: `monomind:tool-fence.ts:1-15` (why fences), `:84` (`MAX_TOOL_ROUNDS = 10`), `:104-118`; `monomind:runner-access.ts:24-31`. The cap is overridable only for org roles (`monomind:session-stream.ts:191`); `monomind:agent-exec.ts:331` passes `maxTurns` and no `maxToolRounds`. mono-agent has no field for it (`internal/monomind/exec_options.go:16-104`) and only labels the stop (`internal/ai/chatevents/normalize.go:46`).
- Change: (a) small: `agent exec --max-tool-rounds N`, an `ExecOptions.MaxToolRounds` field, and a high value for lead turns. (b) larger: for runtimes that load MCP servers (codex, opencode, qwen, grok, copilot, cline per `monomind:agent-exec-settings.ts:138-156`), serve the caller tools as a per-turn stdio MCP server so they are native tool calls with schemas.
- Effort: S for (a), L for (b). Verified in code. No existing issue found.

### 2. The OpenAI-compatible API refuses image input (mono-agent)
- Today: a client or agent that sends an `image_url` content part gets a 400 "text only". The runner already takes files for a turn (`--attach`: native image and PDF blocks on claude, `--image` on codex).
- Evidence: `internal/openaiapi/types.go:61-113` (only `text` parts kept), `internal/openaiapi/translate.go:52-55` (refusal); `internal/openaiapi/runner.go:217-234` builds `ExecOptions` without `Attach`; capability exists at `internal/monomind/capabilities.go:47-50` and the page-read chat already uses it (`internal/cli/chat/chat_run.go:299`, checks in `internal/cli/chat/chat_attach.go:259-302`).
- Change: accept `image_url` data URLs (and `file` parts for PDFs), write them into the turn's slot folder, reuse the page-read image checks, pass them as `Attach`; add a `vision` capability to `GET /v1/models` for claude and codex.
- Effort: M. Verified in code. No existing issue found.

### 3. API tool calling: one call per response, and each call kills and restarts the agent process (mono-agent)
- Today: a "leg" ends at the model's first tool call: the turn is cancelled, the process is killed, and the follow-up request starts a new process that resumes the session or replays the transcript. `parallel_tool_calls` is accepted and treated as false. A 10-call task costs 10 process starts and 10 re-reads of the context. Tool calling is served on claude and codex only by default.
- Evidence: `internal/openaiapi/tools_leg.go:14-20` and `:91-95`; `internal/openaiapi/types.go:27-29`; `internal/openaiapi/tools_config.go:11-16` (default list, antigravity measured 8 of 10).
- Change: keep the leg's process alive for a short time with the call pending on the stdio bridge, and answer it from the follow-up request (match on `tool_call_id`); fall back to today's restart when the follow-up lands late. Return every call the model made in one message when they arrive together.
- Effort: L. Verified in code (design read from comments and the collector; not measured).

### 4. `agent.ask` cannot pass files, images, effort, turn or spend limits (mono-agent)
- Today: a workflow that needs a model to read a screenshot, PDF or generated image cannot hand it over, and cannot choose reasoning effort. The node sets runtime, model, prompts, resume, timeout, sandbox and tools only.
- Evidence: `internal/nodes/agent/ask.go:383-398`; no match for effort, attach, image, budget or max_turns in `internal/nodes/agent/` (non-test files).
- Change: add `attachments` (file paths or binary fields of the item), `effort`, `max_turns` and `budget_usd` options, mapped to `ExecOptions.Attach`, `Effort`/`EffortFlag`, `MaxTurns`, `BudgetUSD`. Same four for `evalnode` and `guardrails` where useful.
- Effort: S. Verified in code. No existing issue found.

### 5. No Gemini CLI runtime (monomind)
- Today: an agent cannot run a turn on the Gemini CLI. Google models are reachable only through Antigravity (`agy`) or the browser-automation nodes `gemini.generate_text` / `gemini.generate_image`. mono-agent already half-assumes the runtime: it registers its MCP server into `~/.gemini/settings.json` and prices a `gemini` runtime.
- Evidence: `monomind:runner-resolve.ts:31-53` and `monomind:runner-specs.ts:67-394` list no `gemini`; `internal/cli/integrations/runtimes.go:155-193`; `internal/agentroster/prices.go:66-70`; `internal/cli/node/run.go:53-56`.
- Change: add a `gemini` runner in monomind (its CLI has headless stream-json output and MCP config), with scan entry, model listing and init target.
- Effort: M. Verified in the local monomind checkout; I could not confirm which branch it is on.

### 6. API surface gaps: `json_schema`, `/v1/responses`, embeddings (mono-agent)
- Today: `response_format` of type `json_schema` is refused, so clients that want structured output must fall back to `json_object` and validate themselves. Only chat completions, models and image generation are mounted; clients built on the Responses API (newer OpenAI SDK defaults, Codex-style clients) and anything needing embeddings cannot use the server.
- Evidence: `internal/openaiapi/translate.go:78-80`; `internal/openaiapi/register.go:8-15`. Schema validation with one re-ask already exists for the node: `internal/nodes/agent/ask.go:289-312`, `:341-363`.
- Change: reuse the node's schema instruction, validation and re-ask for `json_schema`; add `/v1/responses` as a thin mapping onto the chat handler; consider `/v1/embeddings` backed by the knowledge store's embedder.
- Effort: S for `json_schema`, M for responses, M for embeddings (inferred: I did not check what embedder is available).

### 7. Model lists for OpenRouter runtimes are five hard-coded ids (monomind + mono-agent)
- Today: pi, aider, cline and dsh have no live model listing, so pickers, the roster and the API catalog offer five free OpenRouter models fixed on 2026-09-29. Any other model must be added one at a time with `agent roster add`, and an agent has to know the exact id first.
- Evidence: `internal/monomind/models.go:51-61`, `:80-105`, `:174-177`; manual path `internal/cli/agent/validate.go:318-339` and `internal/openaiapi/catalog.go:262-268`. The comment at `models.go:52-53` notes that `pi --list-models` exists.
- Change: in monomind, implement `agent models` for pi (`pi --list-models`) and for OpenRouter-backed runtimes from `openrouter.ai/api/v1/models` with tool-support and price fields; in mono-agent, add `agent models <runtime> --search` so an agent can find an id, and let `agent roster add` take several.
- Effort: M. Verified in code. The built-in claude lists also still name Fable 5.1 as newest (`models.go:44-49`, `internal/modelname/modelname.go:28`); the live list overrides it, so that part is minor.

### 8. Spend is unknown on most non-Claude runtimes (mono-agent + monomind)
- Today: codex, antigravity, kimicode, qwen, copilot, dsh and crush report no cost. mono-agent estimates from a small built-in table that knows `gpt-5`, `gpt-4o`, `gpt-4o-mini` and `gemini-2.5-pro` only. Antigravity ids (`gemini-N-pro-high`) match nothing, so those workers count as zero toward an org budget, and the auto model and staffing rank them without cost.
- Evidence: `monomind:runner-features.ts:48-131` (`reportsCost`); `internal/agentroster/prices.go:31-52`, `:126-151`; id shapes at `internal/modelname/modelname.go:34-35`; `internal/dynorg/estimate.go:8-14`, `:26-40`.
- Change: have monomind return an estimated `cost_usd` with a `cost_estimated` flag from its own pricing table, so one table is kept current; until then refresh `modelPrices` with the ids runtimes list today.
- Effort: S for the table, M for the runner change. Verified in code. Related: #1744, monomind#860 (resumed-session cost), #1699.

### 9. Streaming over the API is silent for whole-message runtimes (mono-agent, some monomind)
- Today: with `stream: true` on codex, qwen, grok, kimicode, copilot, dsh or kilo the client sees keep-alives only, then the whole answer in one chunk, although these runtimes emit complete assistant messages during the turn.
- Evidence: `internal/openaiapi/runner.go:264-267` (deltas only when the runtime streams incrementally), `internal/openaiapi/stream.go:131-140`; `streamsIncrementally: false` entries in `monomind:runner-specs.ts:106`, `:124`, `:202`, `:217`, `:279`, `:389`.
- Change: forward each whole assistant message as a chunk for non-incremental runtimes. In monomind, try grok's `streaming-messages-json` and re-check kimi and copilot, which the spec comments mark as unconfirmed (`runner-specs.ts:196-201`, `:118-123`, `:274-278`).
- Effort: S in mono-agent (needs a decision on narration before the final message), M in monomind. Verified in code.

### 10. Files are native only on claude and codex (monomind)
- Today: on every other runtime an attached image or PDF is just a path appended to the prompt; the model must open it with its own tools, which a scoped or sandboxed turn may not allow. Codex gets images only on the first exec of a turn and PDFs as paths.
- Evidence: `monomind:agent-exec-attach.ts:8-17`, `:185-207`.
- Change: pass images natively where the CLI supports it (opencode message file parts, antigravity, pi, and gemini once added) and report `attachments: native | paths` per runtime in `agent scan --json`, so mono-agent can warn or pick a runtime that can see the file.
- Effort: M. Verified for what monomind does; which other CLIs accept images is inferred.

### 11. `chat` without `--runtime` fails as soon as two runtimes are ready (mono-agent)
- Today: an agent that calls `chat` on a machine with claude and codex both validated gets "--runtime is required: more than one runtime can run it" and must retry.
- Evidence: `internal/cli/chat/chat_default_runtime.go:42-76`.
- Change: a saved default runtime and model (or a `chat` purpose in `agent purposes`), used when the flag is absent; keep the error only when nothing is saved and nothing ranks first.
- Effort: S. Verified in code. May be deliberate strictness; if so, at least name the exact retry command in the error.

### 12. No MCP tool lists runtimes, roster or purposes; no compaction off Claude (mono-agent)
- Today: an MCP-only agent building a workflow with `agent.ask` cannot see which runtime and model are installed and validated; `api_models_list` is the nearest and describes the API, not the roster. Separately, context warnings and automatic `/compact` are keyed to claude, so long sessions on other runtimes just grow.
- Evidence: read-only tool list at `internal/cli/integrations/mcp.go:35-41`; `internal/cli/chat/chat_coder_journal.go:283-284`, `:322-359`.
- Change: a read-only `agent_roster` MCP tool (roster plus scan flags: access modes, caller tools, resume, effort, cost). For compaction, use each runtime's own command where one exists, or start a fresh session from a summary at a token threshold.
- Effort: S for the tool, M for compaction. Tool gap verified; the compaction gap on other runtimes is inferred from the claude-specific code path.

## Blocked by a deliberate limit

- API tool calling needs read access plus the sandbox, so only claude, codex and pi can qualify (`internal/openaiapi/tools_config.go:76-88`, `monomind:runner-access.ts:8-22`). The same `readAccess` list decides which runtimes can be read-only research workers.
- Keys created with `--context` are refused tools (`internal/openaiapi/tools_config.go:91-115`).
- `vercel`, `hermes` and `qwen-rpc` have no full access, so no coder mode (`monomind:runner-specs.ts:164`, `:245`, `:339`).

## What I did not check

- Nothing was run: no turn on any runtime, no API request. Every claim is from reading code.
- The monomind checkout's branch and whether 2.29.6 is what the snapshot pins.
- monomind org runs (`org run/serve`) per runtime, the image generation route in depth, Jev decision providers (#1740 covers them), the GUI's model pickers.
- Whether the Gemini, OpenCode, Antigravity and pi CLIs accept native image input today.
- PR #1841 and the #1838 issue set, beyond avoiding overlap by title.
