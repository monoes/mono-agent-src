# coder-chat: what would enable agents more

Area: coder chat and coder sessions (tools of confined and full turns, resume, attachments, images, long tasks, session host control of child sessions).
Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). Paths below are relative to it unless they start with `monomind/`.

## Summary

1. A master session can start children but cannot wait for them, is not told when they end unless the operator made it unattended, and gets no result text or stop reason back; it is also never told that the session verbs exist.
2. Long work stops silently: a turn that hits the 200-turn or 60-minute limit ends as "completed" and nothing continues it, only claude sessions are compacted, and a lost runtime session has no reset.
3. Files and images travel one way and only on some paths: no attachments on scoped turns, on a master's send or on worker briefs, native image input for claude and codex only, and no way for an agent to show a picture or file in the chat.

## Findings, ranked by value

### 1. A master cannot wait for a child, is not woken when it ends, and gets no result
- Today: the session tools are spawn, list, status, send, pause, resume, stop, set, answer, park, record. None blocks until a child's turn ends and none returns what the child said. The host's check-in is the only wake-up, and it skips every master that is not `Unattended` (an operator-only flag). An attended master that spawns three children has to sleep and poll from its shell.
- Evidence: `internal/mcp/session_tools.go:78-127` (tool list); `internal/coderhost/checkin.go:76` (`!m.Unattended` returns); `internal/coderhost/children_control.go:91-108` (`ChildStatus`: host records only, `lastTurnStatus` is one word).
- Change: add `session_wait {sessions, timeout_s}` that returns when a named child's turn ends; queue one host-made turn to an idle attended master on `child_finished` / `child_failed`; add `session_result {session}` that returns the child's last assistant text sealed as quoted data, the way ask replies already are (`internal/coderhost/ask_reply.go:42`).
- Effort M. Verified in code. Related: #1828 (the same 100 s polling in `org_wait`), #1001.
- Note: keeping agent text out of the digest is deliberate (`checkin.go:17-19`). `chat history turns|events` carries no operator or token gate (`internal/cli/chat/chat_history_turns.go`, only `refused` is gated at :248), so a master with a shell can probably read a child's transcript already; that it works from a master's turn is inferred, not run.

### 2. A master session is never told it can spawn or steer sessions
- Today: the lead's system prompt has the coder preamble, the monoagentcli section, the browser section, the profile block and the publication rules. Nothing names `coder sessions spawn|status|send|stop`. The `session_*` MCP tools exist only if the user registered the monoagent MCP server in that runtime with `--allow-mutations`. The one hint is a line in the check-in digest, which only an unattended master that already has children receives.
- Evidence: `internal/cli/chat/chat_coder.go:75-90`; `internal/cli/integrations/mcp.go:43-56`; `internal/coderhost/checkin.go:322-331`. A search of the chat prompt files and `internal/dynorg` for the session verbs found no other mention.
- Change: when a turn carries a session token and its session may have children (`max_children` > 0), add a short prompt section with the exact commands (the profile-pinned prefix is already built by `monoagentInvocation`, `coder_monoagent.go:29`). Better: bridge the session tools as caller tools through `opts.Tools`, as the dynamic org tools are (`chat_org.go:218-220`), so they do not depend on the user's MCP setup.
- Effort S for the prompt, M for the bridge. Verified in code.

### 3. A turn that hits a limit ends as "completed" and nothing continues it
- Today: `max_turns` (default 200) and `tool_round_cap` become status `completed` with reason "limit reached"; the wall-clock cap is 60 minutes per message. No code in the host reads those stop reasons, so the session goes idle with the work half done. A master sees only `lastTurnStatus: completed` and cannot tell "finished" from "cut off".
- Evidence: `internal/ai/chatevents/normalize.go:43-46`; `internal/cli/chat/coder.go:100-103`; `StopMaxTurns` / `StopTimeout` are referenced nowhere under `internal/coderhost` or the host files of `internal/cli/chat`.
- Change: add the last turn's stop reason and spend to `ChildStatus`; let the host queue one host-made "continue from where you stopped" turn after a limit stop on an unattended session, counted like a check-in so the existing streak limit bounds it.
- Effort M. Verified in code. Related: #1826 (queues the next turn for missions only), #1811.

### 4. Only claude sessions are compacted; other runtimes are told to start over
- Today: at 800k tokens a claude session is compacted with `/compact`. Every other runtime gets the notice "Consider a new conversation", which an unattended agent cannot act on: a new conversation above scoped is operator-only.
- Evidence: `internal/cli/chat/chat_coder_journal.go:279-288` and `:330-375`.
- Change: for the other runtimes do what `org_compact_worker` already does for workers (`internal/dynorg/tools.go:73`): ask the session for a summary, clear the stored session id, and open the next turn with that summary.
- Effort M. Verified in code.

### 5. A lost runtime session breaks the conversation for good
- Today: every journaled turn resumes `conv.SessionID`. The id is cleared only when access moves between scoped and coder. If the runtime no longer has that session (its store was cleaned, the folder moved, the machine was restored) each further turn fails the same way, and no command resets it.
- Evidence: `internal/cli/chat/chat_run.go:138`; `internal/ai/chat_access.go:90-93` and `:130-132`; `BindConversationSession` is the only other writer (`chat_journal.go:264`). Only cline's runner falls back to a new session (`monomind/packages/@monomind/cli/src/orgrt/cline-runner.ts:188`).
- Change: on a "session not found" error retry once without `--resume`, seeding the turn with a digest of the journal; add `chat history reset-session <conversation>`. The typed error belongs in monomind.
- Effort M. The stale-id path is verified in code; the failure on a lost session is inferred (nothing was run). Part monomind.

### 6. Attachments do not reach scoped turns, child sessions or workers
- Today: `--attach` is refused on a scoped conversation and on a plain assistant turn, so the general assistant cannot be shown a file or picture (only the extension's page-read turn takes images). A master's send with an attachment is refused, and `session_spawn`, `session_send` and `org_spawn` have no file argument, so an image the user gave the lead reaches a child or worker only as a path.
- Evidence: `internal/cli/chat/chat_attach.go:75-76`; `chat_run.go:166-168`; `coder_sessions_master.go:138-139`; `internal/mcp/session_tools.go:89-100`, `:112`; `internal/dynorg/tools.go:83-96`.
- Change: pass a scoped turn's attachments straight to `agent exec --attach` as page-read does (`chat_run.go:299`); add `attach` (paths inside the caller's folder) to `session_spawn`, `session_send` and `org_spawn`.
- Effort S to M. Verified in code.

### 7. Native image and PDF input exists for claude and codex only, and the prompt says otherwise (monomind)
- Today: monomind sends image and PDF blocks to claude and `--image` to codex; every other runtime gets a list of paths. mono-agent tells every runtime "Open them with your file-reading tool; it shows you images as well as text", which is false where the read tool is text only, so the agent answers about a picture it never saw.
- Evidence: `monomind/packages/@monomind/cli/src/orgrt/agent-exec-attach.ts:8-15`; `internal/cli/chat/chat_attach.go:210-214`.
- Change: in monomind, add native image passing for the runtimes whose CLI takes images and report `image_input` per runtime in `agent scan`; in mono-agent, word the attachment block from that flag and journal a warning when an image goes to a runtime without it.
- Effort M. Verified in code; which other CLIs take images is not checked. Belongs to monomind.

### 8. An agent cannot show an image or a file in the chat
- Today: chat blocks are choices, chart, table, card, steps and form, with "no images, HTML or other URLs". The only pictures the prompt says the user sees are `browser screenshot` files. An agent that makes a plot, a rendered design or a PDF can only print its path.
- Evidence: `internal/cli/chat/chat_blocks_prompt.go:7-16`; `chat_coder_browser.go:15-16`.
- Change: a `file` / `image` block that names a path inside the chat's folder, which the app renders or links.
- Effort M. Prompt verified; the app side was not read. A search of `wails-app` for `.monoagent/screenshots` found nothing, so the existing screenshot claim is unverified too.

### 9. The scoped chat's `run_workflow` kills any run longer than two minutes
- Today: the tool runs `workflow run` synchronously under a 2-minute cap; a longer workflow is killed mid-run and the model gets an error with no run id to follow.
- Evidence: `internal/ai/chat/monoagent_tools_workflows.go:261`, `:304-313`; `internal/cli/chat/chat_run.go:424` (`ToolTimeout` 2 minutes).
- Change: start the run detached, return its execution id at once, and let the model follow it with the existing execution read tools.
- Effort S to M. Verified in code; whether `workflow run` already has a detached form was not checked.

### 10. Confined tasks hand a whole result back on one command line
- Today: a confined turn has no file tool, so the result goes in as `aitask complete <id> --result-json '<json>'` on one line with apostrophes written as `'`. For workflow-generate that is a whole workflow on a command line: escaping mistakes cost turns and a large result can pass the argument limit.
- Evidence: `internal/cli/chat/chat_apply.go:242-270`; caller tools are removed for these turns at `:218-219`.
- Change: give confined turns one bridged caller tool, `task_complete {result}`, checked by the same validator; it needs no shell and no quoting.
- Effort M. Verified in code; how often it fails in practice is inferred.

### 11. `session_spawn` offers a reason it always refuses
- Today: a lead may give the reason `different_access_or_model`, and the tool lists `runtime` and `model` arguments, but any runtime or model other than the lead's own is refused. An agent that wants a cheaper or stronger model for a branch loses a call and is not told that `org_spawn` workers do take a runtime and model.
- Evidence: `internal/coderhost/spawnadvice.go:20`; `internal/mcp/session_tools.go:86`, `:98-99`; `internal/coderhost/children_tree.go:16-23`; `internal/dynorg/tools.go:88-89`.
- Change: rename the reason to `different_access`, drop the two arguments, and make the refusal point to `org_spawn`.
- Effort S. Verified in code. The restriction itself is deliberate (see below).

## Blocked by a deliberate limit

- A child session always runs its parent's runtime and model (`children_tree.go:12-15`).
- No agent text reaches a master through the host's status or digest (`checkin.go:17-19`); finding 1 proposes sealed data, not a change of that rule.
- A coder turn gets none of mono-agent's own tools, so synced messages never reach a turn with a shell (`coder_monoagent.go:14-19`).
- A workflow run or the chat's own run cannot start a coder chat, and creating a conversation above scoped is operator-only (`chat_coder.go:487-502`, `:417`).
- Confined kinds run on claude only (`chat_apply.go:34-39`).
- A master cannot change a child's limits, autonomy, access or budget, and a spawned session never gets full access (`children.go:64-68`, `:178-179`).
- Page-read turns take at most 3 images of 2 MB (`chat_attach.go:249-252`).

## What I did not check

- Nothing was built or run; every behaviour claim is from reading code. Inferred items are marked.
- PR #1841 and the issues indexed in #1838 were not read beyond their titles; findings 1 and 3 touch #1826 and #1828 and may overlap in part.
- The desktop app (`wails-app`) and the browser extension: how attachments, screenshots and blocks are drawn.
- Coder queue, coder projects, workspace commands, `coder stop-background`, the sandbox (`coder.box`), peer-credential binding and token code.
- Mission, pursuit and open-ended (boss) paths, which belong to other areas.
- Spend accounting (#1744) and the wrap-up allowance.
- monomind beyond `agent-exec-attach.ts` and one search for resume fallbacks; which runtimes' CLIs accept images.
- Windows and macOS variants of the host files.
