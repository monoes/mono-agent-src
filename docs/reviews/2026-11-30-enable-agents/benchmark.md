# Benchmark: what other agent platforms let agents do that mono-agent does not

Compared against Claude Code, Devin, n8n AI agents, OpenHands and Manus (web, 2026-11-30), then checked in the v0.310.0 snapshot.
mono-agent already matches most of the list: agent tools from nodes, MCP client node, sub-sessions, missions, HIL, vector nodes, evaluation nodes, n8n import.
The real gaps are around the session, not inside it: nothing starts, wakes, follows up or learns from a session except a person at the app.

Paths are relative to `/home/monoes/scratch/wt-enable`. "Verified" means I read the code or a search of the snapshot came back empty; "inferred" is marked.

## Findings, ranked by value

### 1. A session cannot be scheduled or started by an event
- **Others:** Claude Code scheduled tasks run on a cron, an API call or a GitHub event; Devin has recurring and one-time scheduled sessions; Manus has scheduled tasks.
- **Today:** the only timer in the coder host is the check-in of an existing master (`internal/coderhost/checkin.go:14`). The workflow route, `ai.task`, only queues a task that a person must start (`internal/nodes/aitask/node.go:1-5`). There is no "run this prompt in this folder every weekday at 08:00".
- **Change:** an operator-created schedule on a session (`coder sessions schedule <conv> --cron ... -- "prompt"`, plus one-time `--at`), run by the host's existing scheduler and listed in `sessions list`. The operator creates it, so it uses no new authority.
- **Effort:** M. **Verified** (search for schedule/cron in `internal/coderhost` finds only check-ins). Related: #1811, #1820 (wake-ups inside missions), not the same thing.

### 2. No workflow trigger fires on agent events
- **Others:** Claude Code hooks run a script, HTTP call or MCP tool on lifecycle events (turn end, tool use, session start); n8n chains anything after an agent step.
- **Today:** triggers are schedule, local_file, manual, webhook, form, chat, sse, execute_workflow, evaluation, error, org (`internal/cli/ref/catalog/nodes_core.go:9`, `nodes_more.go:9-239`) and the queue/database ones (`internal/nodes/db/triggers.go:22-27`). Nothing fires on "turn finished", "session waits for a person", "mission done", "task moved to review" or "HIL item created", so agent work cannot start the next automation.
- **Change:** `trigger.session` (events: turn_done, waiting_user, mission_done, failed) and `trigger.task` (status change), fed from the tables the host already writes.
- **Effort:** M. **Verified** (no `trigger.session|task|hil|message` type anywhere in `internal/`).

### 3. A waiting session reaches nobody outside the app
- **Others:** Devin and Manus message the person in Slack or email and take the answer there; Claude Code sends push notifications and can be steered from a phone.
- **Today:** a parked question moves the session to `waiting_user` (`internal/coderhost/parked.go:255`, `host.go:180`) and stops there. The workflow HIL node can already send through a comms channel (`internal/nodes/control/human_in_loop_comms.go`), but the coder host has no outbound path, so parked questions, budget requests and plan approvals wait until someone opens the app.
- **Change:** send parked questions and budget requests through the same channel HIL uses (Telegram first, `internal/nodes/comm/telegram.go`), and accept the reply as the answer.
- **Effort:** M. **Verified** for the host having no sender; **inferred** that the desktop app shows no system notification (I saw `Notification` use in `wails-app/frontend/src/lib/usePendingCount.js` but did not read it). Related: #1833 covers telling the person inside the app only.

### 4. AGENTS.md is 495 KB and cannot be read in one go
- **Others:** Claude Code's guidance is to keep the always-loaded file under 200 lines and move reference material to skills loaded on demand; MCP tool schemas are deferred until used.
- **Today:** `AGENTS.md` is about 5,300 lines; my own read of it was refused for size (limit 256 KB) and the session-start hook cuts it at 1,500 characters. Operator-only rules and command lists sit in single paragraphs of several thousand words (`AGENTS.md:738`). An agent either pays a very large context cost or works from fragments.
- **Change:** keep a short AGENTS.md (what this is, start here, exit codes, pointer table) and move each section to a topic served by the existing `docs` MCP tool and `ref` command. Generate the operator-only list from the code that enforces it.
- **Effort:** M. **Verified**.

### 5. Sessions leave nothing reusable behind
- **Others:** Devin turns a successful session into a `SKILL.md`, analyses past sessions for dead ends and time sinks, and drafts a better prompt; Claude Code loads skills on demand and keeps per-project memory.
- **Today:** no command or tool distils a session. Skills are only picked from the monomind library for a brief (`internal/dynorg/staff.go:14-27`). A search for playbook, retrospective, session analysis and lessons learned finds nothing in `internal/`.
- **Change:** `coder sessions distill <conv>` (writes a skill file into the folder's skills directory from the transcript and decisions ledger) and `coder sessions analyze <conv>` (where time and money went, what was refused, a revised prompt). The storage half belongs in **monomind**.
- **Effort:** M. **Verified** absent.

### 6. The MCP server is stdio only
- **Others:** n8n's MCP Server Trigger serves over streamable HTTP; Devin's capabilities are a remote MCP server any agent can use.
- **Today:** `monoagentcli mcp` is a stdio server (`internal/mcp/server.go:1`, `AGENTS.md:660`). An agent that is not a local child process (a cloud session, another machine, a phone client) cannot use the tools at all.
- **Change:** serve the same tool list over streamable HTTP on the existing `httpapi` listener, authenticated with the agent tokens it already has.
- **Effort:** M. **Verified**.

### 7. The HTTP API can run workflows but not build them
- **Others:** OpenHands and Devin expose their whole surface over REST/SDK.
- **Today:** the routes are list, get, validate, run, activate, HIL and reads (`internal/httpapi/server.go:193-226`); the AI task routes are status, result, complete, fail, cancel, with no submit (`internal/httpapi/handlers_aitask.go:42-47`). MCP has `workflow_create`, `workflow_save`, `workflow_node_add`, `workflow_generate`, `workflow_template_instantiate` (`internal/mcp/monoagent_tools.go:88-120`, `authoring.go:29-136`). An agent-mode agent (token, no CLI) cannot create or edit a workflow, run a single node or search templates.
- **Change:** add the authoring routes to the API behind the mutation opt-in, mirroring the MCP handlers.
- **Effort:** S to M. **Verified**.

### 8. No image input for agents outside the coder chat
- **Others:** all five take images in any turn.
- **Today:** `/v1/chat/completions` rejects every content part that is not text (`internal/openaiapi/types.go:61-69`, `AGENTS.md:1188-1190`). `agent.ask` has no image or file field (search of `internal/nodes/agent/ask_schema.go`). Only `coder sessions send` carries attachments (`internal/cli/chat/coder_sessions.go:215`). A workflow cannot ask an agent about a screenshot or a scanned document.
- **Change:** accept image parts in `/v1` and an `images` field on `agent.ask`, written as files into the turn's folder and named in the prompt. Passing them to the runtime natively is **monomind** work.
- **Effort:** M. **Verified**.

### 9. A workflow step cannot give an agent a folder to work in
- **Others:** Claude Code headless (`claude -p` in a repository) and OpenHands' SDK run a full agent in a chosen workspace as one step of a pipeline; n8n does the same through its agent node with tools.
- **Today:** every `agent.ask` turn runs sandboxed in one shared empty folder (`internal/nodes/agent/ask.go:391-394`). The only route to an agent with a folder from a workflow is `ai.task`, which waits for a person (finding 1).
- **Change:** optional `cwd` and `access` on `agent.ask` for workflows the user approved. This may touch a deliberate limit; I list it because the code comment gives a design reason, not a security one.
- **Effort:** M. **Verified**.

### 10. `session_spawn` offers a reason it then refuses
- **Others:** Claude Code sub-agents and Devin child sessions each choose their own model.
- **Today:** the tool lists `different_access_or_model` as a reason to spawn and takes `runtime` and `model` (`internal/mcp/session_tools.go:85-99`), but any model or runtime other than the parent's is refused (`internal/coderhost/children_tree.go:12-23`). A lead that wants a cheaper model for a research child spends a call to learn it cannot.
- **Change:** small: rename the reason and drop the two parameters. Larger: allow the models the operator already chose in agent purposes.
- **Effort:** S (text) or M. **Verified**. The refusal itself is deliberate (see below).

### 11. No built-in web search or fetch for workflows
- **Others:** built in for all five.
- **Today:** the node catalogue has no search node; search exists only as API packages that need the user's own key (`internal/apipkg/catalog/perplexity.json`, `jina_ai.json`).
- **Change:** a `web.search` / `web.fetch` node pair with a keyless default.
- **Effort:** S to M. **Verified** for the node catalogue; **inferred** for the scoped chat (I did not read its tool list).

### 12. AGENTS.md says `waiting_user` is never set, and it is
- **Today:** `AGENTS.md:3243-3244` says `waiting_user` and `stopped` "exist in the schema and nothing sets them yet"; `internal/coderhost/host.go:180` and `parked.go:255` set `waiting_user`. An agent reading the manual will not poll for that state.
- **Change:** correct the paragraph. **Effort:** S. **Verified**.

## Blocked by a deliberate limit
- Only the operator may send to, stop, pause or resume a session (`AGENTS.md:3239-3241`), so a workflow, a webhook or an API caller cannot start a coder turn. This is what findings 1 and 9 work around from the operator's side.
- `ai.task` refuses a run that is not the user's own and never starts the task (`internal/nodes/aitask/node.go:46-56`).
- Coder turns get none of mono-agent's own tools (`AGENTS.md:2521-2523`); they are pointed at the CLI instead.
- A child session always takes its parent's runtime and model (`internal/coderhost/children_tree.go:12-15`).

## What I did not check
- The monomind runner's code. Checkpoints and rewind of file edits, code intelligence (LSP) and plugin packaging are runner features in the other products; I did not look for them.
- Computer use (desktop control) and remote or cloud workspaces: a search for the obvious terms found nothing in `internal/`, but I did not look further, so both are **inferred** gaps. Publishing a result as a hosted page (Manus, Claude artifacts) likewise.
- PR #1841 and the issues under #1838, beyond avoiding overlap; the desktop frontend; the scoped chat's tool list; `internal/evaluation`.
- Web sources for Manus and OpenHands were mostly third-party articles; Claude Code and Devin claims come from their own documentation.

Sources: code.claude.com/docs/en/features-overview, docs.devin.ai/work-with-devin/advanced-capabilities, docs.n8n.io (langchain mcptrigger, toolmcp, agent), openhands.dev/blog/openhands-product-update---may-2026, metavert.io/compare/manus-vs-cognition-ai-devin.
