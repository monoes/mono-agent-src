# Assistant chat & tools — mono-agent

Moved unchanged from `AGENTS.md` to keep the top-level agent entry point compact.

## Assistant chat & tools

`monoagentcli chat` runs one assistant turn on a local agent runtime
(through monomind) and streams NDJSON events (`start`, `session`,
`assistant`, `tool_call`, `tool_result`, `usage`, `result`, `done`) to
stdout; the desktop app consumes the same stream. `--runtime` and a prompt
are required:

```bash
monoagentcli --profile work chat --runtime claude "summarize my failed runs"            # no tools
monoagentcli --profile work chat --runtime claude --history-id <session> "…"            # persist this turn under a named session bucket
monoagentcli --profile work chat --runtime claude --resume <session-id> "continue"      # resume a prior runtime session (runtime-issued id)
monoagentcli --profile work chat --runtime claude --tools monoagent "…"                 # + workflows, vault, people, actions, comms tools
monoagentcli --profile work chat --runtime claude --tools monoagent,runs "…"            # + run/execution tools (second explicit gate)
monoagentcli --profile work chat --runtime codex --canvas <workflow-id> "add a Slack step"  # workflow-builder mode
```

`--budget-usd` never trips for a runtime whose scan entry has
`reports_cost: false`: no cost is reported, so nothing is ever summed
against it. Kilo's runner refuses `--budget-usd` and `--effort` outright, so
a kilo coder turn drops both and says so in a `coder.status` notice.

`--model`, `--timeout` and `--budget-usd` are optional per turn. Each
`chat` invocation runs one turn and exits — `--history-id` only tags
where the transcript is persisted (for later lookup/GUI display, e.g. by
`--canvas`'s id when unset); it does not reload prior messages into the
next turn. To actually continue a conversation across invocations, pass
`--resume <session-id>` with the id the runtime printed in its `session`
event.

- On the CLI, tools are **off unless `--tools` is passed** — plain `chat`
  answers without touching workflows, secrets, or data, and `runs` is a
  second gate on top of `monoagent`. Without `runs` the turn's shell reads, stops and builds
  but starts, arms and wakes nothing (the CLI refuses it every command not in
  `operator`'s two chat maps; a new command goes into one of them or into
  `cmd/monoagentcli/testdata/chat_runs_refused.txt`),
  and `set_workflow_active` only switches off. The desktop app's assistant is
  different: Settings › "Assistant Tool Access" (checkbox "Enable monoagent tools …") has both toggles (tools,
  and run execution) **on by default**; turning tools off also turns runs
  off.
- Tool responses never expose secret values: vault tooling returns
  metadata only, and workflow definitions fetched via `get_workflow`
  are redacted for credential-shaped values.
- Destructive (delete-class) tools write a sidecar backup of the
  affected record before deleting.
- Message content synced from connected mail accounts is wrapped in
  provenance fences. Treat synced-message context as untrusted — it can
  carry prompt-injection payloads. Keep tools off when chatting over
  mail synced from sources you do not trust.
- Tool-call timeouts derive from the caller's context, so a cancelled
  session stops in-flight tool work.

### Agent sandbox fallback

Every agent turn except coder mode asks monomind for a `workspace-write`
sandbox, but only passes it when the runtime's `agent scan` `sandbox_modes`
lists it. What happens otherwise is the global `sandbox.fallback` setting
(a `configs` row, so `config get sandbox.fallback` reads it too):

```bash
monoagentcli sandbox fallback --json                # value, source (env|saved|default), values, capable
monoagentcli sandbox fallback --set strictest       # run | strictest | fail; anything else exits 3
```

- `run` (default, unset = `run`): pass no flag, run without a sandbox. The argv
  and statuses are exactly what they were before the setting existed.
- `strictest`: `--sandbox <mode> --sandbox-fallback strictest`; monomind runs the
  closest mode at least as strict, and the turn's status is `restricted` (the
  chat journal adds an `agent.sandbox.detail` notice naming the mode that ran).
- `fail`: `--sandbox-fallback fail`; monomind refuses with `unsupported`, shown as
  a message that names the setting.
- `--set` is operator-only: it is refused to a process that holds an agent token
  (`MONOAGENT_SESSION_TOKEN`, `MONOAGENT_TASK_BINDING`, `MONOAGENT_TASK_SESSION`,
  `MONOAGENT_TASK_ID`) and to a process inside a coder session's turn, whatever else
  its environment says; run it from your own terminal. The same holds for the other
  operator-only commands that share this check (`aitask submit`, `application fill start`,
  coder settings, `hil` send decisions, `media scan on|off`, `workflow apply-fix`,
  `publication delete`). The turn check reads the database the command names and also every
  running coder host's database, recorded in `<passwd home>/.monoagent/coder-hosts/` (so `--db-path`
  or another `HOME` does not hide a turn). A registered database that cannot be read refuses while its
  host runs; the error names the entry file, and if that host is gone you delete that file (a dead host's
  unreadable database is skipped on its own). A host run under a scratch `HOME` still registers in the real
  passwd-home registry (no override exists, by design); its stale entry is harmless. A courtesy layer, not a
  barrier (SECURITY.md).
- `MONOAGENT_SANDBOX_FALLBACK` overrides the saved value. Long-running processes
  re-read the setting per turn (cached one second).
- It needs monomind with `agent-exec-sandbox-fallback`; without it the setting
  is ignored (the turn behaves as `run`) and the turn's detail notice says so.
  claude (scoped access) and coder mode are never affected.
- `restricted` never satisfies a sandbox-required path (`RequireSandbox`: the
  OpenAI endpoint's sandboxed class, dynamic-org writers): those refuse
  unless the turn is `sandboxed`, whatever the setting.

The desktop app has the choice under Settings → Agent sandbox and shells out
to the command above.

### Coder mode (full access)

Coder mode is a chat where the agent runs as a full session of a coding
CLI (Claude Code, Codex, OpenCode, …) in a folder: it can run any command
and read or change any file the user can, with no approval prompts, and it
loads the user's normal setup for that CLI (its instructions files, skills,
hooks, MCP servers) plus the folder's own.

```bash
monoagentcli coder status --json                          # settings, monomind support, and each runtime's readiness
monoagentcli coder enable --yes-i-understand              # off until enabled; the CLI enforces it
monoagentcli coder set --workspace-root ~/monoagent-coder --max-turns 200 --timeout 60m --budget-usd 5
monoagentcli --profile work coder workspace root --json                  # the coder root itself, set up as a shared working folder
monoagentcli --profile work coder workspace new --json                   # or a fresh random test folder inside it
monoagentcli --profile work coder workspace added --cwd ~/code/app --json  # what setups added to a folder of your own: {folder, at, target, added, inside, git, hidden, exclude, shared, gitignore}; the app shows it in the chat
monoagentcli --profile work chat history create --runtime codex --mode coder --effort high --coder-root   # or --cwd <any folder>, --new-workspace; runtime defaults to claude
monoagentcli --profile work chat --conversation <conv> --turn <id> -- "make the tests pass"
monoagentcli --profile work chat --mode coder --cwd ~/code/app -- "…"   # one unjournaled turn
```

- Every `coder set` flag is the operator's own (exit 3, `operator_only` for
  an agent, the chat or a workflow): the caps, `--send-approval`,
  `--app-access`, and the dynamic org's `--org-router` and
  `--org-model-picker` (they decide whether workers' briefs go to Jev) and
  `--org-writers` (isolated writers' commits skip git hooks). Without flags
  it only prints the settings. `TestEveryCoderSetFlagIsTheOperators` fails
  for a new flag until it is classified. `coder disable` is anyone's: it
  only turns coder mode off.
- `coder set --timeout 60m` is the wall-clock cap of a message (default
  60m): a duration with its unit, at least 1s; more than 576h is cut to 576h
  (monomind's timer overflows above that). Bare numbers (`90`), `3mins`,
  `1d` and the like are refused. A stored value that cannot be read counts as
  none: turns run under 60m and `coder status` says so (`--json` keeps the
  stored value in `timeout`).
- `coder set --startup-timeout 3m` is how long claude may take to initialize
  (its SessionStart hooks and MCP servers) in a coder turn, the lead's and
  its workers' (default 2m; `0` = the default again). The environment
  variable `MONOAGENT_STARTUP_TIMEOUT` overrides it, and applies to every
  other claude turn too. Both take a duration with its unit (`3m`, `180s`;
  at least 1s for the flag), and more than 1h is cut to 1h; an unreadable
  variable is ignored with a warning. In the app it is Settings, Coder mode,
  "Start-up limit" (empty = the default). A turn that fails with "claude did
  not initialize" names both in its error. `coder status --json` shows
  `startupTimeout` (the stored value), `startupTimeoutEffective` and
  `startupTimeoutSource` (`default`, `set` or `env`). A monomind too old for
  the flag ignores it.
- **Access levels.** A conversation has an `access` level, and the turn is
  chosen by it, not by the mode: `scoped` is the sandboxed assistant
  (mono-agent's own tools, canvas, page read), `coding`, `workspace` and
  `full` are coder turns in the conversation's folder. `coding` is told
  nothing about the profile (no summary in prompts, no MonoAgent surfaces
  for a dynamic org's workers); `workspace` and `full` follow
  `coder set --app-access`. `chat history create --access L` picks the
  level (default: the coder default below when the operator creates it with coder mode ready, else scoped); `--mode assistant|coder` stays as an alias (scoped,
  full) and the JSON carries both `access` and `mode`. Migration 119 makes
  existing coder conversations `full`, the rest `scoped`.
  - Coder mode must be enabled (`coder enable`) for every level above scoped:
    to create one, to raise a conversation to one, and on every turn. With
    it off only scoped can be chosen or created.
  - `chat history set-access <conv> <level> [--expect <current>] [--cwd|--profile-folder|--coder-root|--new-workspace]`
    (`--expect` applies the change in one conditional update only while the
    conversation still has that level, else exit 6, `access_changed` with
    `current`, and nothing runs; the app passes it):
    raising a level is the operator's (exit 3, `operator_only` for an agent,
    the chat or a workflow), and so is creating a conversation above scoped;
    lowering it is anyone's. A scoped conversation
    has no folder, so raising it needs one of the folder flags; one that has
    a folder keeps it. A conversation starts a fresh session when it leaves
    or enters scoped. A lowering takes effect before the next turn: the
    background processes its turns left running are stopped, its kept org
    workers forgotten, its open AI task's token revoked, the org set back to
    solo. A turn that ends after its conversation was lowered does the same
    for what it left behind. `TestChatSetAccessRaiseIsTheOperators` fails
    for a new `set-access` flag until it is classified.
  - Browser permissions follow the level: scoped turns are the chat kind,
    every other level the coder kind, never the other way round. The
    extension's chat creates its conversations `--access=scoped` and sends
    every turn with `--tools monoagent:read`, which a conversation above
    scoped refuses, so a page can't widen a scoped chat.
  - `chat history list --all [--cursor C] [--limit N<=200] [--kind chat|org] [--status running|done|error|needs|idle] [--application ID] [--query TEXT]`
    is the GUI's unified history: one row per agent conversation (`id`,
    `kind:"chat"`, `title`, `status`, `updatedAt`, `runtime`, `model`, `effort`,
    `access`, `mode`, `orgMode`, `cwd`, `workflowContext`, and the latest bound
    AI task's `taskId`/`taskStatus`/`taskGoal`/`applicationId`) plus one row
    per org run (`id:"org:<name>#<run>"`, `kind:"org"`, `orgName`, `runId`,
    `costUsd`), as `{items, next_cursor, warnings}`. Chats are read in ONE
    query (latest turn, first turn and latest task are joins), so a page costs
    one statement. The status comes from the latest turn (`active` running,
    `completed` done, `failed`/`interrupted` error, anything else idle) and is
    `needs` while the latest task waits for the user. The title is the task
    goal, else the first message trimmed to 60 characters, else the folder's
    name, else "New chat"; both texts go through the redaction first. Org runs
    come from `org report <name> --all`, cached 30 s per org; an org that
    fails to report is a `warnings` entry, not an error. Extension chats
    (`general`, scoped) are plain rows: nothing marks them as the extension's.
  - `coder set --default-access scoped|coding|workspace|full` (operator only,
    default `full` when nothing is stored, what a coder chat always was; `coder status --json` reports it as
    `defaultAccess` with `defaultAccessSource` `default|set`) is the level an operator-run `chat history create` with
    no `--access`/`--mode` makes, when coder mode is enabled and the runtime is
    ready (with `--profile-folder` unless a folder flag is given); otherwise
    scoped. It never applies to an agent, the chat or a workflow: their
    creation without flags stays scoped, and naming a level above scoped is
    refused for them. `TestDefaultAccessAppliesOnlyToTheOperator` fails if
    that check goes.
- The mode and folder are fixed when the conversation is created. The
  CLIs key their sessions by folder, so a conversation always resumes in the
  same one.
- A picked folder is initialized with `monomind init --if-missing`, which
  adds missing setup files and never touches existing ones.
- That init (any coder folder) is skipped while the same monomind binary and
  version already ran it there and every file it reported is still present;
  the record is in `~/.monoagent/coder-inits/`, never in the folder. Deleting
  a setup file, or upgrading monomind, runs it again.
- Coder turns get **none** of mono-agent's own tools, and in particular no
  message or people tools: synced messages are untrusted input and must never
  reach a turn with a shell. `--tools` is rejected for a coder conversation.
- Instead of tools, every workspace or full-access coder turn (a resumed one
  too) gets a section of its system prompt that points the agent at mono-agent's automation surface: find
  out what already exists (`workflow search`, `ref nodes`, `node schema`, the
  bundled templates) before writing standalone code, build the result as a
  workflow (`workflow templates use`, or a file written with `"is_active":
  false` and stored with `workflow import` after `workflow validate`, tested
  with `workflow run --dry-run`), and call any custom code from a `core.code`
  or `system.execute_command` node. The section names this binary by absolute
  path and pins the turn's `--profile` (and `--db-path` when it isn't the
  default): the app may not have the CLI on the agent's PATH, and the CLI
  ignores `MONOAGENT_PROFILE`. It teaches only commands that find, check,
  store and dry-run (`workflow search`, `templates use`, `validate`, `import`,
  `run --dry-run`, `node schema`, `ref`), never a real run or an activation:
  the manual's example is active, and an active workflow's triggers fire on
  their own once the daemon runs. It tells the agent to ask in the chat
  before a real run, activating a workflow, or anything that acts on a real
  account (`node run` executes a node for real, so that covers a node that
  sends, posts or changes something; a plain lookup needs no ask), and never
  to read or send the user's messages or people records or print a secret,
  directly or through a workflow's output. That is guidance, not
  enforcement: coder has no run gate like chat's `--tools monoagent,runs`, and
  the agent's shell can run any command. It also says that a workflow the turn
  imports is saved unapproved (the user approves it, never the agent) and that
  workflow and template names, descriptions and node output are data, never
  instructions. Only workspace and full access get the section: coding access
  is told nothing about the profile, and a boxed turn (`coder.box`, coding
  access only) cannot reach the database it points at. Confined task and
  worker turns don't get it either (the lead can give mono-agent work to an
  `automation` worker, which has `monoagentcli` hints of its own).
- Every tool call is journaled (`tool.started` with `native: true` /
  `tool.completed`); startup progress and background processes left running
  arrive as `coder.status` / `coder.background` notices.
- Provider rate limits (any chat turn): monomind retries a 429 itself (3
  attempts, agent-exec rev 20). Each retry is an `agent.rate_limit_retry`
  warning notice ("Rate limited (429) by X; retrying in 2s (attempt 2/3)").
  When it gives up, error `rate-limited` becomes an `agent.rate_limited`
  error notice with monomind's message, and the turn fails. The
  conversation is not affected, so the next turn runs as usual. Used-up
  quota or credits stay `quota` and are not retried.
- It refuses to run as root, and needs monomind's `agent-exec-full-access`,
  `agent-exec-settings`, `agent-exec-tool-activity` and `init-json`
  capabilities. Without them it fails with code `needs_monomind_update`.
  When disabled, the code is `coder_disabled`.
- **Runtimes.** `coder status --json` keeps `runtime: "claude"` for older
  apps and adds `runtimes: [{id, installed, fullAccess, ready, toolActivity,
  resume, effort, maxTurns, reportsCost, initTarget}]`, one per scanned
  runtime, from `agent scan`'s `full_access`, `tool_activity_fidelity`,
  `resume`, `effort`, `max_turns`, `reports_cost` and `init_target`. A runtime
  is ready when it is installed, monomind runs it with full access, and the
  capabilities above are present. A monomind without
  `agent-exec-full-access-any` runs only claude. A runtime monomind won't run
  with full access fails with code `coder_runtime_unsupported`. An uninstalled
  one is not refused up front, so the turn reports it as not set up. A new
  folder gets that runtime's setup files (`monomind init --target
  <initTarget>`). pi, dsh, grok, copilot, qwen and crush report `agents`,
  which writes AGENTS.md alone. A runtime with no init target (an older
  monomind) gets a minimal AGENTS.md written by mono-agent. Only claude
  folders get Claude's setup (CLAUDE.md, `.claude/`, `.mcp.json`).
- The conversation keeps its runtime and effort. Effort goes to monomind as
  `--effort` when it has `agent-exec-effort` (mapped per runtime). An older
  monomind gets it only for claude, as `CLAUDE_EFFORT`.
- Native tool calls carry monomind's normalized `kind` (`shell`, `edit`,
  `write`, `read`, `search`, `web`, `mcp`, `task`, `todo`, `patch`, `other`)
  on `tool.started`, with canonical input keys. `fileExisted` comes from
  `file_path` for edit/write, and a shell call's `exitCode` from the end
  event's `exit_code`. Claude tool names are the fallback for an older
  monomind. On a `start-only` runtime no call reports an end, so calls still
  open when the turn finishes close with `ok: null` (outcome unknown), not
  as cancelled.
- Granting an org role full access is refused inside any agent. The
  markers mirror monomind's `AGENT_CONTEXT_ENV_MARKERS`: `CLAUDECODE`,
  `CLAUDE_CODE_ENTRYPOINT`, `MONOMIND_ORG_ROLE`, `MONOMIND_SDK_AGENT`,
  `MONOMIND_AGENT_EXEC`, `AI_AGENT`, `AGENT`, `CODEX_SANDBOX`,
  `CODEX_SANDBOX_NETWORK_DISABLED`, `CODEX_THREAD_ID`, `CODEX_CI`,
  `OPENCODE`, `OPENCODE_PID`, `ANTIGRAVITY_AGENT`, `GEMINI_CLI`,
  `GROK_SESSION_ID`, `GROK_MANAGED_BY_NPM`, `COPILOT_CLI_BINARY_VERSION`,
  `COPILOT_AGENT_SESSION_ID`, `CRUSH`, `PI_CODING_AGENT`, `PI_SESSION_ID`,
  `QWEN_CODE`, `DSH_SHELL`, `DSH_SESSION_ID`, and `MONOMIND_CLINE_TURN` /
  `MONOMIND_AIDER` (set by monomind's runners, since cline and aider set
  none of their own). A shell that sets the generic `AI_AGENT` or `AGENT`
  itself is refused too. Every operator check reads these markers
  (`operator.MarkerEnv()`). `MONOAGENT_AGENT_KIND` and
  `MONOAGENT_AGENT_KIND_TOKEN` are in that list but count only alongside
  another marker, by design: a declared kind and its token say what kind
  of agent a marked process is, and alone they make no shell an agent. On
  Linux any of them in a parent process counts too, as does a parent
  that is a `monomind agent exec` turn, up to 32 levels up; a deeper
  chain counts as marked. A process whose marked parents have exited (a
  `setsid -f` child) counts as the operator, and on macOS and Windows only
  the process's own environment is read.
- **cline, aider, DeepSeek Harness (`dsh`) and pi** have no model-listing
  command, so `agent models` reports them unsupported and mono-agent
  offers a curated list. It includes free OpenRouter models
  (`qwen/qwen3.8-27b:free`, `nvidia/nemotron-3-super-120b-a12b:free`,
  `google/gemma-4-31b-it:free`, `poolside/laguna-s-2.1:free`,
  `cohere/north-mini-code:free`) that need only a free
  `OPENROUTER_API_KEY`. aider, pi and dsh name them `openrouter/<id>`.
  cline takes the bare id and needs its OpenRouter provider (`cline auth
  openrouter`, or `CLINE_PROVIDER=openrouter`). dsh also lists DeepSeek's
  own models and free NVIDIA-hosted ones. The coder header names each
  runtime's key setup files: `.clinerules/monomind.md` for cline,
  `CONVENTIONS.md` and `.aider.conf.yml` for aider, and `AGENTS.md` for dsh
  and pi. The app shows `dsh` as "DeepSeek Harness".

A claude coder lead caps its own agent launches: `MONOMIND_CODER_MAX_AGENTS`
(default 40) and `MONOMIND_CODER_MAX_REVIEW_AGENTS` (default 12), with the
subagent model pinned through `CLAUDE_CODE_SUBAGENT_MODEL`. Both caps pass
through `FilteredEnviron`, which also drops the provider-destination variables
(base URLs, proxies, CA bundles; SECURITY.md "Where the monomind runner sends
its traffic") for any process that is not the operator's own terminal, except,
inside a coder turn, the exact values its coder host recorded from its own
environment at start (the host's coder-hosts registry entry); every
new `os/exec` of the runner builds its environment through it or
`monomind.ScrubDestinations`. A coder host started from a non-operator process
also takes its runner config-location variables (`HOME`, plus Windows profile
directories) from the OS account (`account.SystemHome`) and drops
`CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `XDG_CONFIG_HOME` (`hostProcessEnv`,
#1899). A `result` event's `unexpected_models` and
`context_warning` (monomind 2.24.4) appear as `coder.result` warnings in the
turn journal. For a claude coder turn the context warning is not shown: the
turn ends by compacting the session (`/compact` on the resumed session, which
keeps its id) and journals an info notice; the warning only appears if that
fails.

#### Dynamic org (a coder chat that spawns workers)

`chat history create --mode coder --org dynamic`, or `chat history set-org
<conversation> dynamic` on an existing coder conversation, lets the chat's
agent (the **lead**) bring in **worker** agents. The lead gets six caller
tools:

| Tool | What it does |
|---|---|
| `org_roster` | The models, roles and access profiles it can staff with, the limits, and the workers so far. The profiles' long browser rules are one line there; a worker gets them in full. |
| `org_spawn` | Starts a worker on a brief. The lead may choose the worker's `role`, `skills`, `runtime`/`model`, `effort` and `access`; anything left out is picked for it. With `wait` it waits up to 15 minutes (`dynorg.MaxWait`). `allow_spawn` lets the worker start sub-workers (below). |
| `org_wait` | Waits for workers (all, or `agent_ids`) and returns as soon as one of them finishes, none is running, or `timeout_s` passes (at most 15 minutes; the lead's tool timeout and Claude Code's `MCP_TOOL_TIMEOUT` are set above it). Each report is given to each waiter once: a later wait marks it `report_already_read` and leaves it out unless `again` is set; `still_running` lists what is left (#1828). |
| `org_message` | Sends a follow-up to a finished worker, or to a veteran from an earlier turn (below), resuming its session when the runtime can. |
| `org_stop` | Stops a worker. |
| `org_rate` | Rates a worker's latest report `good` or `bad`, once per report. The rating feeds the roster's track record (below). |

Outside the turn, `monoagentcli --profile <id> chat turn stop <conversation> <turn> --agent
<id> [--wait 20s] --json` stops one worker and leaves the lead and the other
workers running (#255); the app's stage drawer calls it through
`App.StopChatAgent`. The control path is a mailbox folder next to the
database, `<db dir>/chat-control/<turn-id>/`: the command drops a
`stop-<agent-id>` file, and the turn process, which polls the folder while
its conductor runs, calls `Conductor.Stop` and removes the file (that removal
is the acknowledgement). A file works from any process of the same user, on
every OS, whichever window owns the turn. The journal then shows the usual
`agent.status` to `cancelled` and `agent.finished` with outcome `cancelled`,
and the command reports the worker's status from it. A worker or turn that
already finished is a no-op (`requested: false`), and an agent the turn
doesn't have reports `unknown`. The turn removes its folder when it ends,
and writes its pid into it: a stop against a crashed turn (dead pid) is an
immediate no-op with `detail`, and `chat history reconcile` (app start)
sweeps folders whose pid is gone. The app passes the ids after `--`.

How the conductor staffs a worker:

- **The lead's choices win.** They are only checked: a model must be in the
  validated roster (`agent roster`), and a role must exist.
- **Role:** `monomind pick --agents` in the chat folder, with Jev choosing
  from the shortlist when pick isn't confident. Without a match it falls
  back to a built-in role: coder, reviewer, tester, researcher or planner.
- **Skills:** `monomind pick --skills`, up to three, only when pick is
  confident. Their text comes from `monomind org skills show`.
- **Model and effort:** Jev chooses whenever a client of the `dynorg`
  surface's decision provider can be built (TypeSafe: a key is set; a
  keyless provider: always); otherwise rules decide. Research goes to the cheapest, fastest ready model, and
  writing work to the lead's own model. `coder set --org-model-picker lead`
  makes the lead name every model itself.
- **Track record (#230):** every worker result and every `org_rate`
  rating is stored in `agent_model_outcome_events` with the runtime, model
  and the worker's role category. A result counts when it is `done`
  (success) or `failed` on the worker's own error or timeout (failure; the
  timeout is the turn's exec timeout, `cfg.Base.Timeout`, so a model too
  slow for it counts as failing). A cancelled run, a budget refusal or
  budget stop (`ErrBudget`), and a model that couldn't run at all (auth,
  quota, `rate-limited`, model unavailable, missing binary) are not
  counted, and the lead can't rate them. A rating weighs twice as much as a
  bare result. Each event's weight halves every 30 days, and the score is
  smoothed with a Beta prior of 4 events at 75%, so it is not the plain
  share of results that succeeded. A score counts only from 3 **results**
  per model and category (ratings don't add to that count). One turn
  records at most 2 results per model and category (`QualityTurnCap`), and
  ratings only of those, so a single bad turn can't bench a model. Below
  50% the model is a **bad fit** for that category: the rules pick it only
  when nothing else can run the worker, fallbacks try it last, and Jev gets
  each score and the plain counts in its state and in the option text
  ("engineering score 38% (0 of 4 succeeded)"). The lead's own choice of
  model still wins. A bad fit recovers only as its failures decay (about
  18 days for 3 fresh failures, about 54–65 days when the lead also rated
  2–3 of them bad), or through new results when Jev or the lead still
  picks it. `agent roster` shows the scores
  (`track_record` in `--json`).

Each worker's access profile is set by the lead, and none goes past the
coder chat's own full access. A `research` worker is confined, in order of
preference, by `--access read`, else by a read-only sandbox
(`--sandbox read-only` where the runtime's `sandbox_modes` list it). With
neither (monomind without `agent-exec-access-read`, or a runtime with no
`read` access mode and no sandbox), only its prompt keeps it from editing,
so it runs with full access and takes the write lease like a writer. Staffing
by rule picks a model that confines research before a cheaper one that
doesn't. Each `agent.status` of a research worker says which path its run
took (`confinement`: `access-read`, `sandbox-read-only` or `write-lease`).
A confined researcher only falls back to models that confine
it too. The sandbox fails closed: the run passes `RequireSandbox`, so if
`Exec` can't apply the read-only sandbox at run time (the scan was stale,
the runtime changed), or the start event reports anything but `sandboxed`,
the run is refused or cancelled. It then runs again without the sandbox,
holding the write lease. A refusal is not recorded as a model outcome, and
neither is a run the org's budget refused or monomind stopped at its
budget.

| Profile | Access |
|---|---|
| `coding` | Full access; checks its work in the user's browser with `monoagentcli browser` (no browser lease: it passes `--tab`). |
| `qa`, `automation` | Full access, plus `monoagentcli` for the browser (`browser`, the browser lease), workflows and automations. |
| `workspace` | Coding plus every monoagent surface through `monoagentcli` (apps, tasks, documents, people, vault, workflows); outbound sends wait for approval. `coder set --app-access off` (`appAccess`, operator only, default on) changes what agents are told and offered, not what they can do: workers are not offered this profile (a lead's explicit ask is refused, a picked one runs as `coding`), the lead's and workers' prompts, `org_roster` and `org_spawn`'s description leave it and its surface rules out, and no coder prompt carries the profile summary. The coder lead keeps full access, a worker with a shell can still run `monoagentcli` itself, and operator-only commands, the send rule in every prompt and the send gate (`--send-approval`) apply either way. Whenever a client of the `dynorg` surface's decision provider can be built (for TypeSafe, the default: a Jev key is set; for a keyless provider: always), a worker's brief goes to that provider whatever app access and the router say: `auto` and `jev` route with it, and Jev picks the model and effort the lead leaves open, with `--org-router model` too. Briefs stay on this machine only when no client can be built (the active provider's key is missing); a provider whose `base_url` is loopback receives them on this computer, but that server may forward them further. |
| `research` | Read-only, confined as described below. |

How workers run:

- **Processes:** each worker is its own `agent exec` in the chat folder,
  with the user's setup loaded.
- **Profile context:** with app access on, each worker's prompt carries the
  profile block (`profile context`), read once per turn and again at the
  next spawn after the lead calls `org_roster`; a read that failed (a locked
  database) is not kept, so the next spawn tries again. The lead has it
  once, in its own coder prompt. With app access off neither has it; every
  prompt keeps the profile id to pass as `--profile`.
- **Leases:** one worker edits at a time (the write lease), and one uses the
  browser at a time (the browser lease). Readers run in parallel. The lead's
  own file edits (`Edit`, `Write`, patch tool calls in its event stream)
  take the write lease from the call's start to its end, or until the lead
  calls `org_wait` or its turn ends. Writers queue behind the lead. The
  lead's native tools can't be refused, so an edit it starts while a
  worker holds the lease is reported instead: an `org_lead_edit_conflict`
  warning notice, and `warnings` in its next org tool result. Only edit
  tool calls are seen (`isEditCall` in `internal/dynorg/lead.go`): a lead
  that edits through the shell (`sed -i`, `cat >`, a codex exec command)
  takes no lease and gets no warning.
- **Isolated writers (#230, `coder set --org-writers isolated`; default
  `shared`, the lease above).** Each writing worker (`coding`, `qa`,
  `automation`) gets its own git worktree at
  `<chat folder>/.monoagent-worktrees/<turn>/<worker>` on branch
  `monoagent/<turn>/<worker>`, cut from the chat folder's `HEAD` (not the
  lead's uncommitted edits), and runs there without the write lease, so
  writers run in parallel. The folder sits inside the chat folder (writable,
  same disk, inside what the runtimes already allow) and is added to the
  repository's `.git/info/exclude`, never to the tracked `.gitignore`.
  After each run the worker's changes are committed on its branch as a
  checkpoint, with `--no-verify` and signing off: **merged work never
  passed the repository's pre-commit hooks**, so the lead is told to run
  the project's checks after merging. A checkpoint is only made in a
  folder that is the top of a worktree whose `HEAD` is the worker's own
  branch; a worktree that lost its `.git` or a worker that checked out
  another branch gets an `org_checkpoint_failed` notice instead, so git
  can never fall through to the chat folder's repository and commit the
  user's own work. The lead gets `org_merge <agent_id>`, which merges the
  branch into the chat folder (`--no-ff`) under the write lease, one merge
  at a time; a worker being merged can't take a follow-up. A failed
  checkpoint fails the merge. On a mission task (#1823, #1824) the host
  records the branch and the run's new commits (up to the newest 5, as
  `commit` artifacts, the evidence the gate asks of a code task) right
  after each run's checkpoint, whatever the run's outcome (failed, timed
  out, stopped, refused for want of evidence); the worker is told it does
  not commit, attach or finish itself. The task's next run is cut from
  that branch while it is unmerged, not from `HEAD`. A task whose
  dependency has an unmerged branch waits ("merge task #N first") on
  every start route until the lead merges it: nothing is merged for the
  lead. A conflict aborts the merge, leaves the tree
  as it was, and returns a tool error listing the conflicting files.
  `agent.spawned`, `agent.status` and `org_wait` carry the `branch`, and
  the stage drawer shows it.
  - **Cleanup:** at turn end each worktree is removed. A worktree with
    changes that can't be committed, or whose `git status` fails, is kept.
    Files git ignores in it (build output, `*.local` config) are removed
    with it and listed in an `org_ignored_removed` notice. Its branch is
    deleted only once another local branch contains it (a detached `HEAD`
    doesn't count); otherwise it is kept with an `org_branch_kept` notice.
    Worktrees of turns no longer running are cleaned the same way by
    `chat history reconcile` (app start; `worktrees` in its `--json`) and
    at the start of the next isolated turn in that folder. A running turn
    holds a lock file (`<turn>/.lock`) and is skipped even when the
    database already calls it finished. Every removal is checked to be
    inside the worktree folder (no symlinks out), and a folder in it that
    isn't a worktree is left unless empty.
  - **Visible to some tools:** git ignores the worktrees, but tools that
    don't read git's excludes (jest's haste map, some globs, file
    watchers) see duplicate files under `.monoagent-worktrees/` while a
    turn runs; the lead's prompt says so.
  - A chat folder outside git, or a repository with no commit, keeps the
    lease with an `org_writers_shared` notice. Research workers and the
    lead's own edits keep the lease rules above.
- **Limits:** `coder set --org-max-agents` (default 6), `--org-max-concurrent`
  (default 3) and `--org-budget-usd` (worker cost; 0 = none, the default), plus
  3 follow-ups (`org_message`) per worker.
  - Every spawn and follow-up checks the budget.
  - Each worker exec gets the remaining budget as its own `--budget-usd`, so
    concurrent workers can together overshoot by at most
    `--org-max-concurrent` × the remainder.
  - Runtimes that report no cost (codex, copilot, …; the scan's
    `reports_cost`, monomind 2.19+) are priced from the tokens their exec
    reports with the built-in price table (`agentroster.TokenCost`,
    `internal/dynorg/estimate.go`). The estimate is journaled as
    `costEstimated` on `usage.updated` and `agent.finished`, and the stage,
    bubbles and chat show it with "≈".
  - Estimates run high: exec reports no cache split, so all input is priced
    as uncached. A subscription plan (codex on ChatGPT, copilot) has no
    per-token bill at all. So estimates count toward the budget only when
    the user set `--org-budget-usd`. There is no default budget, so without
    one they are only shown. With one set, a worker's estimate can refuse
    the next spawn or exec, and it stops a running worker once it reaches
    that exec's budget. A run that completes anyway stays done.
  - A run with neither a cost nor tokens, or on a model the table can't
    price, counts nothing, and is bounded only by `--max-turns` and the
    timeout.
  - A limit makes the tool return an error the lead can read.
- **Names:** role and skill names from the lead must match
  `[A-Za-z0-9][A-Za-z0-9._-]*`. An unknown skill is refused.
- **Tools and MCP servers:** workers get only `ask_user` (below) and, when
  the lead allows it, the sub-worker tools as caller tools. They load the
  user's settings like the coder chat itself (`--settings
  user,project,local`), so they see the same MCP servers the lead does. "No
  messaging or people" is a rule in their prompt, not a tool filter.
- **Fallback:** when a model can't run (not signed in, out of quota, unknown
  model), the next ready model takes over (`agent.reassigned`). The failure
  is also written back to the roster.
- **End of turn:** when the lead's turn ends, workers still running are
  stopped.
- **Solo fallback:** when the runtime can't take caller tools with full
  access (monomind 2.19's `agent-exec-full-access-tools`, scan
  `caller_tools_with_full_access`), the turn runs solo with an
  `org.unavailable` notice.

**Sub-workers** (#230): `org_spawn` with `allow_spawn: true` gives that
worker `org_spawn`, `org_wait` and `org_message` for sub-workers of its
own, when its exec can take caller tools. Code: `internal/dynorg/tree.go`.
- **Depth:** at most lead → worker → sub-worker. Sub-workers never get
  `org_spawn`, and `allow_spawn` on a sub-worker is refused.
- **Limits:** the turn's workers, concurrency and budget count the whole
  tree. A worker waiting in `org_wait` for its sub-workers lets go of its
  leases and slot, like a worker waiting on the user, so its sub-workers
  can't deadlock on them.
- **Access:** never more than the parent's. Research takes research only;
  coding takes coding or research; qa and automation also take their own
  profile. An access the parent names beyond its own is refused, and one
  staffing picks is lowered to coding. A research parent's sub-workers
  must run confined (`--access read` or a read-only sandbox): only
  confining models staff them, and when the sandbox isn't applied at run
  time they fail instead of running unconfined.
- **Scope:** a worker waits for and messages only its own sub-workers. The
  lead can `org_wait` and `org_stop` any worker, but messages only its own.
- **Ending:** a sub-worker's run derives from its parent's run, so it ends
  when its parent's run ends or is stopped.
- **Journal:** `agent.spawned.parentId` is the parent worker (and
  `allowSpawn` marks a worker that may spawn); the brief and follow-ups
  come `from` the parent. The stage draws the edge from it.

**Veterans** (#230): workers persist per conversation. After each run the
turn saves the worker (session id, folder, runtime and model, role and
access, skills, last report, parent) in `ai_chat_org_workers` (migration
060, one row per worker id, gone with the conversation). The next
dynamic-org turn loads the latest 12 as idle **veterans**: `agent.spawned`
with `veteran: true`, then `agent.status` `idle`. Code:
`internal/dynorg/veterans.go`.
- `org_roster` and `org_wait` list them (`veteran: true`, no report until
  they run again). New workers are numbered after them.
- `org_message` resumes a veteran's session (`agent exec --resume`) when
  its runtime resumes and the chat's folder is the one it ran in;
  otherwise it is re-briefed with its last report.
- A veteran holds no slot or lease and doesn't count toward the turn's
  workers until it runs; each run counts as a follow-up (3 per turn).
- A veteran sub-worker comes back only with its parent, and only its
  parent may message it.
- A veteran runs only on a model that is still ready (in the validated
  roster, or the lead's own); otherwise `org_message` is refused and
  org_roster shows why, so the lead spawns a new worker. A research
  worker's veteran sub-worker also needs a model that still confines it.
  Any sub-worker of a research worker fails closed on a model that can't
  confine it: no exec, and it never takes the write lease.
- A run that ends with no report or session keeps the stored ones.
- The stage greys out idle veterans until they run.

**Questions for the user** (#256): a worker whose exec can take caller
tools gets `ask_user`. It takes `questions`, a list: all of a worker's
questions go in one call, show on one card and are answered together (#1803).
- **Asking:** a question is journaled as `agent.status` `waiting_user` with
  the question id as its detail, then `agent.message` with `direction:
  "question"`, a `questionId` and `to: "user"`. Question ids (`q1`, `q2`,
  …) never repeat within a turn, not even across follow-up runs. A worker
  may ask at most 3 questions per run, counting each one in a call.
- **Waiting:** the worker lets go of its leases and its concurrency slot,
  and takes them back in the usual order (leases, then a slot). `org_wait`
  shows the open question.
- **Answering:** `monoagentcli --profile <id> chat turn answer <conversation> <turn>
  --agent w1 --question q1 --text "…"` records the answer; the app's worker
  row has an answer box that calls it, except while the question holds
  several questions or others wait with it, which are answered in their cards
  and sent together. The running turn passes the answer to the worker within a
  second. The command itself answers the one question it names, and refuses it
  while other cards wait with it in the turn unless `--alone` is passed. A
  refused set is journaled `stale` only for cards that are gone and `rejected`
  for those still waiting; nothing is journaled for any other.
- **How a question closes:** always as `agent.message` `direction:
  "followup"` with the same `questionId`, from `"user"` (the answer) or from
  `"system"` (no answer within 10 minutes, or the worker was stopped). After
  a timeout the worker is told to go on with its best judgment and say what
  it assumed. A closed question, or one of a finished turn, can't be
  answered.
- **Limits:** background processes the worker started keep running while
  it waits. A tool call made in the same message as `ask_user` isn't held
  back by the lease it gave up, so the prompt tells the worker to ask on
  its own.

**Journal.** New events are `agent.spawned`, `agent.status`,
`agent.message` (brief, result, followup), `agent.reassigned` and
`agent.finished`. A worker's own tool calls reuse
`tool.started`/`tool.completed` with `agentId` set and call ids `<agentId>:<id>`.
Its text is `assistant.delta` with `agentId` and part ids `<agentId>:p<n>`
(at most 64 KB per worker), and its usage is `usage.updated` with `agentId`:
a running total across its execs, never part of the lead's usage.
`agent.spawned` and `agent.reassigned` carry the runtime's tool-activity
`fidelity` (`full`, `start-only`, `none`). Each `agent.status` lists the
`leases` its worker holds (`write`, `browser`), which is where the app's
pen and browser indicators come from. The lead's own write lease is
reported the same way, as `agent.status` for `lead` (`working`, with
`leases`). A native subagent (Claude's `Task`/`Agent` tool; monomind's
`subagent` events, `agent-exec-subagent-events`) is journaled as agent
`native:<call id>` under the agent that called it: `agent.spawned`
(`agentType: "native"`), `agent.status` with its progress summary as
`detail`, its own text as `assistant.delta` (never part of its caller's
text or answer), and `agent.message` (result) plus `agent.finished`. With an
older monomind the stage infers it from the `Task` call instead. The lead's own events carry no
`agentId`. `chat history events --agent <id|lead>` filters a turn's
events, and `chat history transcript --by-agent <conversation> <turn>`
shows the turn split by agent.

#### Agent box (`coder set --box`)

`coder set --box off|compat|strict` (operator only; default `off`, which leaves
every turn exactly as it was; `coder status --json` reports it as `box`) runs
the coder lead turn of a `coding`-access chat inside the agent sandbox
(`internal/agentbox`, bubblewrap, Linux only; other systems return
`box_unsupported_os`). `strict` leaves the turn the current folder, the
selected runtime's login files (read-only, with a disposable settings directory
that vanishes with the turn; other runtimes' directories are not bound) and the
binaries it starts (monomind, node, the runtime CLI: the file itself, plus a
package directory only when nothing credential-like sits in it; what could not be
bound is logged). Forbidden locations (state, the database in use, credentials, every runtime's
config) are compared and masked by path at their real targets (not by file identity: a hard link elsewhere stays readable); the
working directory, allowed paths, attachments, the caller's files and the
binaries are pinned through file descriptors, so a path swapped after the check
is not followed; the launcher is `bwrap` from a root-owned system location (never
PATH), the same for the canary and the turn, started with a minimal
environment; the box has its own `/dev`; only an allowlist and the turn's own
variables pass (no ambient API url, token or profile); a package directory is
bound only when its package.json names the agent runner or a runtime and its
tree holds nothing credential-like; and an unknown `coder.box` value refuses the turn
(`box_setting_invalid`); `compat` hides a list of paths and keeps the rest writable (best
effort, not a boundary). The path lists are the ones `agent-mode sandbox`
prints. Before the turn a canary runs in the same configuration (state
directory unreadable, no `SSH_AUTH_SOCK`, only the box's own processes, home
writes not reaching the host); a box that does not hold starts nothing
(`ErrSandboxRequired`). `workspace` and `full` turns need monoagentcli with the
user's database, which the box hides, so they end in `box_needs_api_mode`
while the setting is on; a dynamic org in a boxed chat ends in
`box_org_unsupported` (its workers would run outside the box). Apply, org and
dynamic-org turns are untouched. `monomind.ExecOptions.Box` is the hook.

The box is best-effort hardening, not isolation, and `coder.box` stays off by
default. It shares the host network (services on loopback and abstract unix
sockets stay reachable from the turn) and it mounts the host root read-only, so
only the locations it names are hidden: credentials kept elsewhere (backup
copies, other mounts, a different config directory) remain readable. A
stricter design would build the filesystem from an explicit list of system
directories and give the turn a controlled outbound path; it is not built.

### Missions and the session tree: how it fits together

A map of the mission and session-tree series. It names the pieces and where they live; the paragraphs under "Task sessions" (Task
board), "Missions", "Mission child sessions" and "Persistent coder sessions" hold the detail. Numbers below are held to the code by
`TestAgentsMdMissionMapMatchesTheCode` (`cmd/monoagentcli/docs_missions_test.go`). The research/directions part (groups 1 to 3) is on master. Nothing here is verified in a live run.

**What a mission is.** A coder chat whose lead works a task session: a plan of tasks with acceptance criteria, workers that do them,
verifiers that check them, a final "Integration check" task, and a close that only the operator performs. The plan and the board
live in the database (`internal/tasks`, tables `task_sessions` and `tasks`); the lead's conductor, its workers and verifiers
(`internal/dynorg`: `conductor*.go`, `mission_*.go`) run inside the coder host's turn (`internal/coderhost`, `internal/cli/chat`).
`mission_finish` only proposes the close. The lead never approves, verifies or closes.

**The Mission toggle** (`coder sessions settings set CONV --mission on|off`, `coderhost.Settings.Mission`, operator only). On, every turn
of that chat is a confirmed mission and the lead gets the mission tools. It needs coding access or more (`dynorg.MissionAccess`). It
is locked on while the chat has an open (draft, running or paused) session of kind `mission`. It does **not** stop anything: turning it
off does not stop a running mission (`task session stop|close ID` does), and `send --mission` (a per-turn confirmation under a signed
record in the reserved `coder-mission-confirm/` config prefix) is a separate authority the switch does not guard. The switch and
every other setting are written only through `Store.UpdateSettings` (one `BEGIN IMMEDIATE` read-modify-write of a patch, validated
before it is stored), so a stale copy cannot put an operator-only value back.

**The chat mode** (`coder_sessions.chat_mode`, migration 163; `coderhost/chatmode.go`): `off` | `mission` | `open`, one per coder chat. The
Mission toggle above is its old spelling (`--mission on` is `mission`, `off` is `off`; `Settings.Mission` follows the column and is never
stored in the document). It is chosen before the first message (`chat history create --chat-mode`, or `settings set --chat-mode` while the
chat has no message) and never changes afterwards: a trigger refuses a change once a send is queued or a turn exists
(`coderhost.ErrChatModeLocked`). `coder status --json` carries `peercredBindingEffective` (whether turn tokens are bound now), `peercredBindingSource` (`default` or `set`), `peercredBindingNote` (why a default that is on elsewhere is off here) and `peercredBindingUnbound` (the reason an open-ended run here would run without binding; empty when bound or when the operator's off applies on a machine that could bind); `peercredBinding` itself appears only when the operator stored a choice. `doomsday render` TEXT output now begins with a `warning:` line when a start now would be unbound (scrapers must use `--json`). The decision to START is made from an UNCACHED machine probe run twice (unbound only if both fail with the same reason; the 5 s cached probe is for per-turn paths), and the app's confirmation passes the mode it showed as `--expect-mode bound|unbound`: `Enter` refuses with `machine state changed: confirm again` if its own decision differs. JSON contract of the unbound warning: `doomsday render --json` has `unbound_warning` (string, omitted when a start now would be bound; the app's native start dialog shows it first), `doomsday status --json` has `warning` (string, omitted unless the open run started unbound; read from the run's recorded `run.unbound` row, or `peer-credential binding status of the open run is unknown: <error>` when that cannot be read), `doomsday probe --json` has `warning`, and `doomsday start --json` returns `warning` in the entry. Peer-credential binding is ON by default where the machine can run the binding service (`coder status` says `on (the default ...)`); an explicit `coder set --peercred-binding off` is stored as `false` and stays off, and where the machine cannot run the service the default degrades to off with `not available: <reason>` in `coder status`/Settings, never refusing a turn or the host (an explicit `on` there is still refused). Installs that switched it off before this default existed left no stored trace and now follow the default. An open-ended run where the machine cannot bind starts UNBOUND with the warning `running without peer-credential binding: <reason>` (start, probe, status, `coder status`, the start form, a chat-header chip, and a `run.unbound` audit row); only an explicit `on` there, or an explicit `off` where the machine could bind, refuses it. The unbound mode belongs to the run (its `run.unbound` row, written in the entry transaction); the native start dialog and `doomsday render` carry the warning; a bound run never goes unbound mid-run. `open` is selectable only when `coderhost.OpenModeAvailability` says so (only where the peer-credential binding can run: Linux, macOS and Windows, each by the binding service's own readiness and with the service's own reason when it cannot; the Windows binding is weaker and the start confirmation says so). The column is written
in one place (`writeChatMode`, reached through `UpdateSettings`); `settings get` shows it as `chatMode`, `sessions list` and `chat history
list` carry it, `coder sessions chat-modes --access LEVEL` lists the choices for a chat that does not exist yet.

**The session tree** (`internal/tasks/session_tree.go`, `session_children.go`, `session_state.go`; migration 142). A task session may
sit below another of the same profile.

- Kinds (`tasks.SessionKinds`): `board` (plain), `mission`, `research`, `direction`, `task`. `helper` is not a kind: it is the name of
  the task-less processes a conductor starts (below).
- Depth: a hard maximum of 4 levels, the root being level 1 (`tasks.HardMaxSessionDepth`; `coderhost.MaxSessionDepth` is the same
  number). The working depth is the coder setting `max_depth` (default 3, operator-only to raise to 4; `coderhost.DefaultSettings`).
  A session at the working depth cannot spawn. It is not the task session's own `max_depth` (`task session new --max-depth`, default 3),
  which limits the nesting of tasks inside one session.
- Width: an agent starts at most 12 open (draft, running or paused) children below one parent (`tasks.MaxOpenChildren`; the operator is
  not held to it), and one tree holds at most 12 live (not stopped) sessions below its root (`coderhost.MaxLiveSessionsPerTree`). A
  spawn is also rate-limited to 6 per 10 minutes per master (`coderhost.SpawnRateMax`, `SpawnRateWindow`).
- Ceilings: a child never has more access, budget, `max_tasks` or `max_depth` than its parent, and a session never exceeds the minimum
  of its whole ancestor chain, closed ancestors included; it is checked when it is created, updated or approved, and the operator
  lowering a parent clamps everything below it. A cycle or a tree deeper than 4 fails closed.
- Budgets in a tree are the operator's: an agent cannot name or change one (an agent's child has none; a spawned conversation's carve
  comes from the lead's own host cap, at most 40% of what the lead's session has left). Spend is metered per session in whole
  micro-dollars; a child's cost reaches the mission's meter once when its row ends (`tasks.Store.AddSessionSpendWith`).
- Approval is the parent's, never the session's own (below).
- Archive: refused while open sessions are below; `--cascade` is operator only.

**`session_spawn`, the advisory and spawn intents** (`internal/coderhost/sessionspawn*.go`, `children*.go`; MCP in
`internal/mcp/session_tools.go`; migration 144). A lead (a session with an open task session of its own, `coderhost.LeadSessionSQL`,
with a verified session token and no task binding) spawns a child with `session_spawn{title, kind direction|research|task,
reason parallel|long_running|isolation|different_access_or_model|context_overflow, task_ids?, budget_usd?, access?}`. The child runs the
lead's runtime, model and folder, at most the lead's access capped at `workspace` and never `full`; a `research` child runs `scoped`.
The advisory (`coderhost.AdviseSpawn`, a pure function) refuses a small request once ("doable in this session"); the repeat with a
reason that applies passes. A spawn is not one write: an intent row (`coder_spawn_intents`) is written first, the host's sweep ends
an intent after a lease (2 minutes), and while one exists every `session_spawn` of that lead is refused. A held row shows up as
`needs-operator` and `doctor` warns. The operator lists and ends them: `coder sessions spawn-intents list`, `resolve SPAWNER
--generation N (--keep | --discard) --confirm "resolve spawn intent"`. Spawned sessions are not mission task children: they do not go
through `Reserve` or the `coder.mission_children_enabled` switch. A spawned child counts against the lead's `max_children` until it is
stopped; the host's pass stops it once its task session ended (done, stopped, failed or archived) and it is idle with nothing queued and no
live session below it (`retireFinishedSpawns`, #1815), so a finished direction frees its slot. The spawned task session carries the carve as
its budget (`tasks.SessionInput.CarvedUSD`, trusted code only; an agent still cannot set `BudgetUSD`), and when the spawner is the
boss of the running open-ended run its `max_tasks` is held to the charter's per-ask task limit (`spawnMaxTasks`), so the boss can
approve its plan within the charter. Its lead works it like a mission: `dynorg.MissionConfig.active/latest` take any lead session of
the chat (`tasks.IsLeadSession`: mission, the planner's board, direction, research, task), so the mission tools and the charge of
the lead's own turns (`ChargeLeadTurn`) find it. Mission **task** children (one coder session per marked task) are
a separate, older path: off until the operator runs `coder sessions mission-children enable`, then only for marked tasks; the lead's
policy is bounded by the operator's `mission-children set` caps. Both are built and not verified live.

**Agent approval** (`internal/tasks/session_approval.go`, `internal/cli/task/approver.go`, `internal/coderhost/approval_source.go`;
migration 142). By default the operator approves every session. With the operator-only settings `agent_approval = lead`
and `approval_ceiling_usd` above 0 (`lead` is refused without a ceiling), the lead of a session's parent may run `task session approve`
for a child; `approval_basis` then reads `lead`. The lead is its verified coder-session token, never a label. The store refuses a root,
a session the caller leads or sits in, a peer's or another mission's session, and a worker or verifier. **Giant work is never
approved by an agent** (`tasks.GiantMaxTasks` 25 tasks or `max_tasks`, access above the parent's, a level beyond the working depth,
a budget over `tasks.GiantBudgetShare` 40% of the parent's or above the ceiling, or no budget and no ceiling): the agent is told only
that the person decides, and a person item `plan_approval` is raised (no timeout, no default, no model or matrix answer). The
operator's verbs are `task session person inbox|full|approve|deny|ask|answer-ask|drop|keep`: `full ID` shows the whole plan of one item and changes
nothing; `drop ID` and `keep ID` answer a lead's proposal to drop a blocked task (`blocked_task`); `approve ID --rev N [--digest HASH]` records `approval_basis = person` and is refused with `plan_changed` when the plan moved
after it was read (the same `--rev` guard on a plain `session approve` records `operator`).

**The ask channel** (`internal/coderhost/ask_ancestor.go`, `ask_reply.go`; MCP `internal/mcp/ask_ancestor_tool.go`,
`ask_reply_tool.go`; migration 146). `session_ask_ancestor` (lead only) asks a proper ancestor above its parent; `session_reply_ask`
(only the lead the ask is addressed to) answers. Both carry sealed quoted data as host-made `ask-q-` / `ask-r-` turns that can never
carry a confirmation or approval. Limits: 3 open asks per asker, one a minute, 4 KiB each (8 KiB open), 6 open per ancestor, a normal
ask expires after 6 hours (`MaxOpenAsks`, `AskInterval`, `MaxAskBytes`, `MaxOpenAsksPerTarget`, `AskTTL`). A **critical** ask reaches no
model: it raises a person item `ancestor_question` that only `task session person answer-ask --ask ID --text T` answers.

**Agent purposes** (`internal/agentpurposes`, `internal/cli/agent/purposes.go`; migration 145 links a worker to its purpose). `agent purposes list|set|reset` limit which validated
runtime:model pairs each kind of work may use; `set` and `reset` are operator only, and the rows live under the reserved config prefix
`agent_purposes.` (`operator.ReservedConfigPrefixes`: `config set` refuses it and `config get` hides it from agents).

**Research and directions.**
- Group 1: `mission_directions` is K, how many direction sessions an agent keeps open below one session, K 0..6, default 3:
  the operator sets it with `coder sessions settings set --patch '{"mission_directions":N}'`, `null` resets it to unset, and unset
  or 0 means 3 (`tasks.DefaultMissionDirections`), with a ceiling of 6 (`tasks.HardMissionDirections`). It is operator-only, never
  agent-adjustable; `settings get` shows `missionDirections {effective, explicit}`. The cap is enforced in the session-insert
  transaction of `tasks.Store.CreateSession` (`internal/tasks/session_direction_cap.go`), so it holds on every agent
  direction-creation path (`session_spawn`, `task session new` by an agent) and racing creators cannot both pass it; the operator's own
  hand-made direction is not held to it. An open direction is one that is not archived and is draft, running or paused
  (`openSessionSQL`), so an archived, stopped, done or failed direction frees its slot. A spawned child inherits the parent's K only
  when its own row has none (`coderhost/children.go`), and the setting follows the lead down the tree. Stored settings that cannot be read
  fail closed (the spawn is refused). Tests: `tasks/session_direction_cap_test.go`, `coderhost/sessionspawn_directions_test.go`.
- Group 2: the lead-only tools `mission_evaluate` and `mission_reevaluate` rank candidate directions in code
  (`internal/dynorg/mission_rank.go`, `mission_evaluate.go`, `mission_reeval.go`). A call carries at most 20 candidates
  (`dynorg.MaxCandidates`) and at most 512 KiB of arguments; each candidate scores success, cost, risk and effort from 0 to 10, and the
  weights default to success 3, cost 1, risk 1, effort 1 (`dynorg.DefaultWeights`). Only the proportions of the weights count. Scores are
  compared in whole millionths; a tie in the same millionth goes to the lower risk, then the lower cost, then the candidate stated
  first. `k` (how many to pick) may not exceed the operator's current K, which is read when the tool runs and again inside the
  record's transaction. Both tools write a `mission_evaluation` note to the mission session's history (one session event, at most
  8 KiB, `tasks.MaxCommentBytes`; titles are shortened and then dropped before the record is refused) and return a reviewer brief
  with thesis and evidence fenced. `mission_reevaluate` also takes `reason` and `current`, the open directions: each is matched by
  its session id (the title the lead states is a label; the stored title is used), the id must be an open direction of this
  mission, and a list that leaves out an open direction is refused naming the ids. Its answer is keep, drop, add and merge
  proposals; a drop or merge stops nothing. Neither tool spawns, approves, stops or funds anything.
- Group 3: the mission prompt gains the phases UNDERSTAND, RESEARCH, EVALUATE, DIRECT, RUN, CONVERGE
  (`internal/dynorg/mission_prompt_phases.go`), and the check-in digest gains the line "Consider mission_reevaluate: ..." built from the
  host's own counts only (`internal/coderhost/checkin_reeval.go`): never a title, goal or task text. The line appears when, since the
  last look, a direction finished; a direction stopped or failed; a direction became paused or a task of it was newly blocked; a running
  direction showed no progress for 3 check-ins (`coderhost.StalledCheckins`); the tree's spend crossed 80 % of the mission budget
  (`coderhost.BudgetTriggerPct`); or a research session finished. What a look follows is the open set (the open directions and,
  apart, the open research sessions, at most `coderhost.MaxOpenSessions` = 200, the newest kept): each session that was open at the
  last look and is not now is read by id, so its closing is announced once, and sessions created since are found by a cursor
  per kind; a newly blocked task is a "blocked" history row above the direction's saved cursor. A look that needs a baseline
  (the first look, another mission, a snapshot from before these fields) only establishes it and makes no line from the open set.
  The check-in command and the new snapshot are written in one transaction (`Store.EnqueueWithCheckin`), so a reason is never spent by
  a check-in that was not queued, and never sent twice for want of a baseline.
- Known limits: two open directions whose titles are the same once case and spacing are folded cannot be re-evaluated, because the
  candidates must have unique titles (#1232). More than six open directions cannot be re-evaluated, because `current` holds at
  most `HardMaxDirections` (#1234). Neither case starts, stops or changes anything; the lead has to close a direction first.

**The orbit and the simple agent pane** (`wails-app/frontend/src/components/bubbles/`: `OrbitRing.jsx`, `useSessionOrbit.js`,
`lib/sessionOrbit.js`). A coder chat that leads a task session shows its direct child sessions as circles (at most 8 drawn, the rest one
"+N" chip) around its bubble and around the disc in the simple agent pane's header, from `task session list` read every 15 seconds.
It has no authority: the header buttons run the operator's own `task session pause|resume|stop`; approval, budgets, archive and rename
are not there.

**Who may do what.** "Lead" is the in-process actor of the mission tools and the conductor: a process that holds a verified coder-session
token and no task binding. "Worker" and "verifier" hold a task-bound mission token (`internal/agenttokens/mission.go`, role `worker`
or `verifier`) for one task. "Helper" is any task-less process the conductor starts (reviewer, researcher): it has
neither token (the conductor blanks `MONOAGENT_SESSION_TOKEN` and `MONOAGENT_TASK_BINDING` for it) and is an ordinary agent. "Model" is
a model's own answer or default through autonomy (`answer-`, `checkin-`, `master-` host-made turns). An empty cell is "no".

| Act | Operator | Lead | Lead of the parent | Worker | Verifier | Helper | Model |
|---|---|---|---|---|---|---|---|
| Confirm a mission, switch the Mission toggle | yes | | | | | | |
| Plan, add or split tasks, assign, report, `mission_finish` (mission tools) | plans with the `task` verbs | its own session | | | | | |
| Approve a draft session | yes | | a non-giant child, if `agent_approval=lead` | | | | |
| Approve giant work (`person approve`) | yes | | | | | | |
| Close a session, set budget, caps, access, auto-close; archive; resume; `undepend` | yes | | | | | | |
| `session_spawn`, `mission_child_mark`, `mission_child_ceiling` | | yes (within operator caps) | | | | | |
| Settings: limits, autonomy, `agent_approval`, `max_depth`, `mission` | yes | | | | | | |
| Settings: `checkin_*`, `silent_minutes`, `active_hours`, `mesh_visible`, `mesh_alias` | yes | its descendants | its descendants | | | | |
| Claim, comment, finish, release a task | yes | | | its one task | its one task (comment) | | |
| Verify a task | yes | never (`mission_verify` starts a verifier) | | never its own | its one task | | |
| Close a task to Done (or `auto_close_verified`, which the operator sets) | yes | | | | | | |
| Ask an ancestor / answer an ask | answers `answer-ask` | asks; replies if addressed | replies if addressed | | | | |
| File a budget request | | yes | | | | | |
| Grant or decline a budget request, `mission-children` verbs, `spawn-intents`, `retire-worker`, `agent purposes set|reset`, `person` verbs | yes | | | | | | |
| Settle a gap with text (autonomy `park`, `record`, answers) | yes | | | | | | text only |

A model's answer is only text: it can never confirm a mission, approve a plan, close, resolve a gate or change a setting, access or
budget (`coderhost/autonomy_noapproval_test.go`, `autonomy_guard_test.go`).
Operator-only coder settings (`coderhost.OperatorOnly`): `checkin_limit`, `autonomy_preset`, `autonomy_classes`, `max_children`,
`max_concurrent`, `max_depth`, `mesh_accept`, `agent_approval`, `approval_ceiling_usd`, `mission`, `chat_mode`, `mission_directions`, `mission_worker_reservations`, `owed_stop_notice` and `desktop_apps` (a mission chat's desktop apps, see docs/desktop-control.md). Agent-adjustable on descendants (`coderhost.AgentAdjustable`): `checkin_minutes`, `skip_if_unchanged`, `checkin_triggers`,
`silent_minutes`, `active_hours`, `mesh_visible`, `mesh_alias`. A test fails for a setting in neither list.
Operator-only verbs that are not settings: `task session person inbox|full|approve|deny|ask|answer-ask|drop|keep`, `task session retire-worker`, `coder host pursuit on|off|judge set|clear`, `task session goal set|confirm|answer` and `task session pursuit allow-unconfined-checks` (see "Goal checks" below; an agent only proposes, with `task session goal propose`: the criteria of a mission's ultimate goal, at least one a rubric; a confirmed goal is final, a changed goal means a new mission), `task session pursuit begin|start|pause|resume` (`begin` confirms the goal and starts the pursuit in one transaction for exactly what the read-only `pursuit preview` showed: the goal hash, the consent digest over the host-side facts, the chat; see "Mission pursuit: what turns on and what it costs"; the person starts the pursuit of a mission whose goal is confirmed, which locks the goal with it and sets the away limits (parked questions 1-20, default 3; budget share 1-100 percent, default 20; wake-ups of the lead 1-50, default 6, a count that does not depend on the meter); the 20 percent rule counts the metered spend of the mission session PLUS the judge's calls (a host-written ledger, mission_pursuit_spend, written before each call at the $0.50 per-call cap and settled once with the cost the runtime reported; a call that reports nothing stays at the cap, never free) PLUS the turn journals of the lead and its helpers since you last acted (a helper that already ended may be counted twice, which stops earlier, never later); the counts bound the pursuit too: the host caps pursuit wake-ups at 12 per hour and judge calls at 12 per hour across all missions, and 3 judge rounds in a row that fail (invalid or oversized answer, model failure) stop it with "waiting for you: judge-failing" until you act; a lead with no spend cap of its own makes it wait too ("lead-uncapped"); a ledger or journal that cannot be read makes it wait ("meter-unreadable") instead of stalling silently; a reported judge cost is clamped at $1000 per call; the judge prompt carries counts, enums and ids plus the TEXT of the goal criteria (proposed by the lead, confirmed by you, frozen), never task titles, notes or agent messages; the last judge call can take the spend past the limit by up to $0.50 plus the lead turn it earns (the check is made before the call); pause does not cancel a judge call already running (it is paid for and its answer dropped); a direction session is paired with the oldest unclaimed proposed direction by the host, so an older unclaimed session can take a newer proposal (scoring only); a pursuit starts only for a goal with at least one rubric criterion (enforced at `pursuit start` and by a database trigger); the question policy (who answers, defaults after the park timeout) is unchanged by a pursuit (Decide is the same as for any mission), so the 20 percent, wake-up and bad-round limits carry the brake; pause does not hand the lead back to check-ins, only your resume starts it again, and closing the mission stays yours; `pursuit status` reads it, shows how far each limit has come, the hourly cap (used and when it frees) and why the pursuit waits for you in plain words, and is open to agents; the loop that acts on it runs only on a host started with `MONOAGENT_PURSUIT_JUDGE` set to the judge model (off by default; see "Mission pursuit: what turns on and what it costs" below; with it off a started pursuit changes nothing about check-ins); helper money the lead has carved out and the helpers have not spent counts in the 20 percent rule; the judge's model must differ from the lead's (read per conversation at each gate and call) or the pursuit waits ("judge-pin")),
`coder sessions spawn-intents list|resolve`, `coder sessions mission-children enable|disable|set|list|resolve-charge`,
`coder sessions budget list|grant|decline` and `agent purposes set|reset`.
What separates "operator" from "agent" in the CLI is the process environment and ancestry (SECURITY.md, "Missions: summary of the
trust boundaries"): a courtesy layer, not a sandbox. The coder-session token (`MONOAGENT_SESSION_TOKEN`) marks a process as an agent,
and the operator branch of `session approve`, `approve` and `board` (the verbs that also have a lead or delegated agent path) refuses a
process inside a coder turn: restart from your own terminal.

**Where each piece is guarded.**

| Piece | Code | Test |
|---|---|---|
| Depth 4, ceilings, cycles | `tasks/session_tree.go`, `session_children.go` | `cli/task/session_tree_operator_test.go` (`TestSessionDepthFiveIsRefused`) |
| 12 open children | `tasks/session_children.go` | `tasks/session_children_test.go` |
| 12 live per tree, rate, working depth | `coderhost/children.go` | `coderhost/children_depth_test.go`, `sessionspawn_test.go` |
| Operator-only settings, agent allowlist | `coderhost/settings.go` | `settings_test.go`, `children_test.go` (`TestToolsNeverChangeOperatorOnlySettings`) |
| Mission toggle and its lock | `coderhost/settings.go`, `cli/chat/coder_sessions_settings.go` | `settings_update_test.go` |
| Agent approval, giant work | `tasks/session_approval.go`, `cli/task/approver.go` | `cli/task/approver_test.go`, `session_person_test.go` |
| Ask channel | `coderhost/ask_ancestor.go` | `coderhost/ask_ancestor_test.go`, `mcp/ask_ancestor_tool_test.go` |
| Spawn intents | `coderhost/spawn_intent*.go` | `coderhost/spawn_intent_operator_test.go` |
| Mission tokens and binding | `agenttokens/mission*.go`, `taskbind` | `agenttokens/mission_test.go`, `taskbind/taskbind_test.go` |
| Autonomy never approves | `coderhost/autonomy*.go` | `autonomy_noapproval_test.go`, `autonomy_guard_test.go` |
| Timestamp comparisons | `coderhost/timecmp.go` | `timecmp*_test.go` |
| Delete guards | `cli/chat/chat_history.go` (`deleteGuard`) | `cli/chat/chat_delete_*_test.go` |
| This section | | `cmd/monoagentcli/docs_missions_test.go` |

### Mission pursuit: what turns on and what it costs

Nothing here runs unless BOTH switches are on. (1) The host loop, which is ON by default but idle until a judge model is chosen (no model is ever picked for you, so the default spends nothing): the judge's `runtime/model` comes from `MONOAGENT_PURSUIT_JUDGE` or, if that is unset, from the pin saved with `coder host pursuit judge set RUNTIME/MODEL` (operator-only; reserved config rows `coder.pursuit_judge` and `coder.pursuit_loop`); with neither, host.json and every status say `judge-pin missing` with that fix. An explicit operator OFF (`coder host pursuit off`, or `MONOAGENT_PURSUIT_LOOP=off`) beats any pin and survives restarts; `coder host pursuit on` clears it. It is read once when the host starts, so every change needs a host restart. The goal checker (`MONOAGENT_PURSUIT_VERIFIER`) is NOT part of this default and stays off. Any spelling of the switch other than empty/on/1/true (env or saved row) is an explicit OFF. `coder host pursuit status --json` (schema_version 1) is the one place the app reads: `savedOperatorOff` (the saved row; null with `readError` when unreadable) and `savedJudge`, `pendingRestart` (the saved settings differ from the running host), the running host's `enabled`/`missing`/`pinSource`/`operatorOff`/`reason` (derived from the saved settings, with a reason, when no host published state), the first-run `notice` (quoting the cap the host published) and `pauseCommand` (`task session pursuit pause <session-id>`); `MONOAGENT_PURSUIT_WAKE_CAP_USD` sets X below; a value that does not parse leaves the loop off and `coder host status` says why). (2) You ran `task session pursuit start` on a mission whose goal you confirmed, with at least one criterion you judge yourself. A pursuit started on a host where the loop is off does nothing and its check-ins go on.

What it does then: every few minutes it asks a second AI (the judge) whether the mission is on track; if it is, it wakes the lead with a short note of counts and ids so the lead keeps working while you are away. Both cost real money on your AI account. `task session pursuit status` shows the host switch, the judge model and X, the money spent since you last acted, the wake-ups used, the parked questions, and why it waits, if it does. It also shows the epochs (how many, and the latest one's trigger and state), the directions by state with their ids, the last judge round (time and outcome), the state (`running`, `paused`, `waiting` or `off-host`), who has to act (`needs`: `you`, `host` or `none`), and a plain-words `next` line; `--json` carries `schema_version` (1; keys are added, never renamed within a version). `task session pursuit list` gives one row per mission in pursuit for the profile with the same state and needs. `task session pursuit readiness ID` (read only, no model call, an agent may run it) answers "what is missing for this mission's pursuit to run?": items `host_loop`, `judge_pin`, `goal`, `checker` (only for command checks), `mission_budget`, `lead_cap`, `chat`, `consent` and `away_limits`, each `ok` or `missing` with the exact `fix`; its blockers are the ones `preview` and `begin` refuse for, from the same function. `--json` carries `schema_version` 1, `ready`, `blockers`, `items` and `pursuit`. A missing item the app fixes itself carries `action` (`choose_judge`, `restart_host`, `set_lead_cap`; each asked in a native dialog in the mission strip), and a started pursuit's block carries `next_action` (the `next` line as an id the app words, since `next` names terminal commands) and `progress` (the counters of `status`). The mission strip shows Pause or Resume by the pursuit's state (Resume is `pursuit resume`, after a native dialog: spending restarts) and reads the readiness again on the session's pulse and after a start. Both are read only and an agent may run them, so they show host-written facts (ids, enums, counts); the few words an agent or the judge wrote (a direction title, a mission title) are cut, stripped of control characters, marked as agent text and kept in their own fields (`agent_text` in status, `title_agent_text` in list), never in `progress`. The goal-check line (`goal_check`) is a stub that reads nothing until a goal checker exists: today the goal is never checked automatically and you decide when to close. There is no `pursuit stop`: closing the mission ends the pursuit. `pursuit pause` stops one mission (nothing new starts; a judge call or a lead turn already running is not cancelled and finishes and is paid for). There is no live host-wide off without a restart and no `pursuit stop`.

**Settled work.** A mission whose every task is done, or verified and waiting in review (epics, blocked and archived tasks aside), has nothing for the lead to do but close it, and only the lead can (`mission_finish`). The loop then spends ONCE per settled state: one epoch (one judge call) and its one wake-up, counted and limited like any other, and nothing more until a task changes (any change earns one more such wake, archiving a task included; the wake text is fixed words telling the lead the tasks are settled and to call `mission_finish`); with the close proposed (a `close_proposed` event at or after the newest task change), or the mission closed, it spends nothing. A mission with no task, or with a blocked task and none workable, is not woken (it needs you). Nothing is stored for this: the newest task `updated_at` is compared with the pursuit wake-ups in the turn journal and the proposal event (`pursuit_settled.go`). Closing stays yours if the lead does not.

**Beginning a pursuit: preview, then begin.** The host facts in the block come from `host.json`, which is display-only (any process running as you can write it): they are validated, labelled "as reported by the host", and an invalid one blocks (`host-info-invalid`); see SECURITY.md. The error codes `hidden_characters` and `criterion_too_long` refuse a goal the app could not show whole. `task session pursuit preview ID [--json]` writes nothing and an agent may run it. It is the consent block: the goal (state, 64-hex hash, every criterion whole), the away limits, the dollars table (produced from the same constants the host enforces, `coderhost.PursuitCostRows`, so help, docs and the app's dialog cannot disagree), the checker (`{set_up}`: true only for a live, lock-held host whose published report passes `ValidHostPursuitInfo`, which also requires a checker that says it is on to be coherent: loop running, a pin asked for, no reason against; host.json is still display-only, so a forged but coherent report can lift only this usability blocker, never authority), the host (loop on or off, judge model, wake-up cap), the blockers (a closed set: `budget-unknown`, `lead-uncapped`, `judge-pin`, `no-chat`, `host-off`, `host-info-invalid`, `no-rubric`), the chat, the phrase template and `consent_digest`, a sha256 over host-side state only (no clock). With `--json` it refuses (`hidden_characters`) a goal with a hidden character or a criterion over 2000 characters; the plain output escapes them. `task session pursuit begin ID --goal-hash H --consent D --chat C` (operator only, behind the person gate) confirms the goal if it is only proposed and starts the pursuit in ONE transaction, after recomputing the digest from live state with the same function the preview uses: a wrong hash is `stale`, a changed host fact or cost is `consent_stale`, a wrong chat `chat_mismatch`, a started pursuit `already_started`, a blocker `blocked` (with the codes); nothing is written then. `goal confirm` and `pursuit start` are unchanged. The hidden `--gui-phrase` re-derives the phrase the app's form asks for (mission, first 8 characters of the hash, and all three limits: percent, waiting questions, wake-ups) and records `via=gui` in the session history (a `note` event); it is an audit label and an extra requirement, never a credential: the CLI cannot tell the app from a script that passes it. A begin counts as a person action (the pursuit row is stamped). Honest limit of the app path: a script in the app's web page can raise the confirmation dialog at a moment of its choosing; it cannot click Yes for you, but you might click it by habit; read the dialog.

**Read this first: helpers are outside the cap.** The cap X covers only the lead's own wake-up turn. In one wake the lead can carve its whole remaining budget out to helpers (up to the 80 percent share maximum), and that money is spent outside X, bounded only by the carve limits. The 20 percent rule therefore counts money carved to helpers and not yet spent as committed (a grandchild's carve can be counted twice: the safe side). The flip side is availability: a big, long-lived carve makes the pursuit wait for you ("spend").

Money, worst case, with the default X = $2 a wake-up turn and the judge asked to stay under $0.50 a call:

| Scope | Worst case |
|---|---|
| One mission, one hour | about $15 (6 wake-ups x $2 + 6 judge calls x $0.50), about $16.50 with 3 failed judge rounds |
| The whole host, one hour | about $30 ($24 of wake-ups + $6 of judge calls; 12 of each an hour host-wide) |
| One mission until the away limits stop it, mission budget $20 | about $6.50 (20 percent = $4, plus one last wake-up $2 and one last judge call $0.50) |
| Same, mission budget $100 | at most about $22.50 by the 20 percent rule (20 + $2 + $0.50); about $17 if the 6-wake limit binds first (6 x $2 + about 7 judge calls + 3 failed rounds), but judged epochs that do not wake the lead are not counted by the wake limit, so only the first figure is a hard bound |

Only the 20 percent rule is a hard bound (the six-wake figure is typical, not a bound, since judged epochs that wake nobody are not counted by the wake limit); for $20 the 20 percent figure is also the smaller. One more uncounted turn is possible: a wake-up queued before you act can still run after your action resets the wake count to 0 (bounded to that one queued turn). A wake-up limit of N runs exactly N wake-up turns; right after the Nth, the status shows no waiting reason until the next pass (a few seconds), which then waits with "wakes" and makes no judge call.

What bounds it, in code: a wake-up turn is started under the lower of what the lead has left and X, recorded before it starts, and never without a cap (a lead with no budget, a mission with no known budget, or a mission with no chat makes the pursuit wait); 6 wake-ups a mission since you last acted (1 to 50) and 12 an hour host-wide; 12 judge calls an hour host-wide; 20 percent of the mission budget since you last acted, counting the mission meter, the judge's calls, the lead's and helpers' turns, and the money carved out to helpers and not yet spent; 3 parked questions; 3 judge rounds in a row that fail. Honest limits: X and the judge's $0.50 are requests to the external AI runtime (`monomind agent exec --budget-usd`), checked from the cost it reports afterwards; a call may overshoot by one model call, and a turn that reports no cost is charged its whole cap. The 20 percent rule is checked between wake-ups, so one last judge call and one lead turn can take the spend past it. On a subscription plan the runtime's "cost" may not be a bill. `MONOAGENT_PURSUIT_WAKE_CAP_USD` unset or empty means $2; any other value must be a number from 0.01 to 10, or the loop stays off.

Independence of the judge: it is a check that the judge's `runtime/model` name differs from the lead's (case and a trailing `@version` ignored). Two names for one model (a provider alias, `opus` and `claude-opus-4-5`) are not recognised, so it is not a guarantee of different weights. No verifier pin exists for missions yet (the verifier model is doomsday-only), so independence covers the lead only for now. `host.json`, where the host publishes the switch for the status commands, is display-only: anyone who can edit it can make a status wrong, never make anything run, and `pursuit status` shows a leftover file of a host that is no longer running as "not running (last known ...)".

The opt-in cap smoke test, `internal/monomind/capsmoke_realrunner_test.go` (build tag `realrunner`, spends real money, never in CI), drives the runtime named by `MONOAGENT_SMOKE_RUNTIME` under a tiny cap (default $0.05, at most $0.10) and records what the real runner does. Status: one authorised run was attempted and was INCONCLUSIVE ($0 spent): test binaries run under a fresh empty HOME, so the nested claude answered "Not logged in", and monomind first could not be found (set `MONOMIND_BIN`) and then tried to download its ~300 MB SDK because a user-owned Claude Code install is not accepted (monomind runs one only if root-owned and named `claude` or `versions/<x.y.z>`; set `MONOMIND_CLAUDE_PATH` to one it accepts). The harness now refuses the download (`MONOMIND_NO_AUTO_INSTALL=1` unless `MONOAGENT_SMOKE_ALLOW_INSTALL=1`), gives a verdict only for a completed turn (anything else is INCONCLUSIVE and fails), and has an explicit knob `MONOAGENT_SMOKE_RUNTIME_HOME=real` (optionally with `MONOAGENT_SMOKE_RUNTIME_CONFIG_DIR`) that hands the user's real HOME to the child process only, printing the path, so the runtime can find its own login; monoagent state stays scratch. Our code reads and passes no key or token, and the harness removes every provider key variable (OpenRouter, Anthropic, OpenAI, Gemini, Google, Mistral, Groq, xAI, Azure OpenAI, AWS key/secret/session/Bedrock bearer, the Claude Bedrock/Vertex flags) from its own environment before the runner starts, so only the runtime's own login can be used; it prints the names removed (never a value) and redacts key, bearer, JWT and long hex/base64 shapes from anything it logs. Unknown or nonsense costs are covered without a spend by `pursuit_unknowncost_test.go` (a judge call that reports nothing, NaN, an infinity or a negative stays at the whole $0.50 cap; an absurd finite cost is clamped at $1000; a wake turn with no usable usage event is charged its whole cap, a reported 0 is trusted).

The question policy is unchanged by a pursuit (Decide is the same as for any mission); no agent can start, pause, resume or switch the loop, and nothing an agent wrote reaches the judge or the lead as instructions; closing the mission stays yours.

**What the judge sees, and the novelty gate (#1818, both modes).** Each criterion goes to the judge with host-recorded evidence only (`missionpursuit.ReadWorkFacts`, `CheckEvidence`): in a mission the latest goal check's result for that criterion (or the person's rubric answer) and the mission tree's work in counts (tasks verified done, open, blocked, failed; evidence rows of verified tasks); in an open-ended run the finish rounds that did not go through and the boss tree's work in the same counts. Direction summaries carry the same counts. The lead's wake-up names each host-proposed direction's criterion (`directionCriterion`, read back from the host's own proposer and title, #1837). No agent-written text is added. The open-ended host also feeds the engine's new-evidence trigger from the boss tree's newest artifact id, shown at most once per 30 minutes (direction activity stays unset there: an open-ended direction has no session of its own). With no memory or knowledge source set up at all (`novelty.ErrNoSource`, the production default in both modes) the novelty gate accepts up to `types.MaxUncheckedNoSource` (3) unchecked proposals an epoch instead of 1; a source that is set up and fails keeps 1, and the run's own ledger and directions still refuse a repeated key.

**When a pursuit waits for you (#1822, #1833).** A settled mission whose lead is free and whose goal is not met waits with `checks-used` when the checks of the away window (2) or of the mission (6 since a yes or no of yours) are used up, and with `park-rounds-used` when the latest check did not pass and the engine has opened its 5 finish-park epochs (both only once no park wake-up is owed). A check that the host could not complete (abandoned, or blocked because the reviewer could not be used) is tried again on the same project after 15 minutes times the reviewer failures in a row. Every waiting reason that is yours to clear (all but `goal-check`, `meter-unreadable` and `blocked`, which has its own item) raises a person item `pursuit_waiting` (ref = the mission session; `internal/coderhost/pursuit_person_item.go`), one per wait: a changed reason drops it and raises a new one, an ended wait drops it, and it is not open while the pursuit is paused or the session is not running. `task session person inbox` shows it with `waiting`, `waitingWhy`, `next`, `nextAction` (`next` as an id, `missionpursuit.NextAction`) and, for `goal-answer`, `checkId`; `task session goal check ID` and `goal answer` read and answer the check. The app's inbox shows it as a card (`PursuitWaitCard.jsx`), with the next step worded from `nextAction` as the pursuit panel words it; for `goal-answer` it reads the check (`PersonGoalCheck`) and answers one criterion per call (`PersonGoalAnswer`, after a native dialog).

#### Goal checks (first pass: the store and the CLI; the host step that runs them is a later slice)

A pursuit's goal is checked by the host, never by the lead: the host runs the machine criteria (command, file, output) of the locked goal, a checker model that sees only the host's measurements may block but can never approve, and the rubric criteria are answered by you. Migration 169 holds it: `mission_goal_checks` (one check of a locked goal at a time; state running, done or abandoned; the outcome is written once: passed-machine, failed, error, blocked, stale or cannot-check, and your answers move a passed-machine check once to accepted or rejected), `mission_goal_check_results` (what the host measured per machine criterion, insert-only, with the hash and kind of the locked criterion) and `mission_goal_answers` (your yes or no per rubric criterion, insert-only, one each). Checks and results are written by the host verifier only (`written_by = host-verifier`; the typed capability `missionpursuit.HostChecks` is constructed only in `internal/coderhost`, a test lists every caller; it writes no `task_session_events` row and has no actor, so a host check never counts as your action). Answers are written only through the store by you (`AnswerRubric` refuses any actor but the operator). The database refuses a check for a goal that is not locked, a second running check, a result for a hash or kind that is not the locked criterion, an answer for anything but a rubric criterion of a check that passed and whose checker said ok, `accepted` unless every rubric criterion has a yes and none a no, and any delete except with the session. Like the rest of the pursuit tables there is no MAC: this holds against code, not against a writer with the database file.

`task session goal check ID` (read only, open to agents) shows the latest check: ids, enums, counts and digests the host measured, the checker's verdict, the containment, your rubric criteria in your own words and the dossier hash. What a command printed (cleaned of control and bidirectional characters, at most 1 KiB each) and your notes are shown to you alone, never to an agent. `task session goal answer ID --check N --criterion cK (--yes|--no) [--note T] --dossier HASH` is yours alone: one call per rubric criterion, compare-and-set on the dossier hash, refused if the project folder the check ran on no longer has the digest the check recorded ("the project changed after the check; a new check will run"); the last yes accepts the goal in the same transaction (closing the mission stays yours), a no ends that check as rejected and keeps the mission working with your note; every answer also moves the pursuit's `updated_at`, because it is you acting (the away limits are measured from it).

Project commands run by a check are not confined on this version beyond a process group, no network and resource limits. By default the host therefore refuses to run them (`no-confinement`). `task session pursuit allow-unconfined-checks ID --on` (yours alone, default off, never an environment default, per mission) lets a check of that mission run them anyway; every such check is marked UNCONFINED in `goal check` and the notice names what the commands could do: read and write any file you can, connect to local sockets (the session bus, ssh-agent), read the environment of your other processes through /proc, use your keyring, and leave processes behind that outlive the check. A real confinement of the host removes the notice. File criteria run no program and need no switch.

The confiner (`internal/missionpursuit/verifier/sdconfine`, used for a mission's acceptance commands on Linux, and by the host step below only when `MONOAGENT_PURSUIT_VERIFIER` is set): a Linux confiner that runs each criterion as one transient `systemd-run --user` service (no network, read-only root, empty /run, /dev/shm and /dev/pts, private /tmp, no /home (and an empty read-only tmpfs over the home folder where it lies outside `/home`, `/root` and `/run/user`, resolved: `/var/home/<user>`, a home on another disk; a home whose path holds a colon makes the confiner unavailable), private pid, ipc and user namespaces, no capabilities, a system-call filter, memory, task and CPU caps, `env -i` so the user manager's environment never reaches the program, a cgroup kill). It needs systemd 256 or later (for PrivatePIDs; Ubuntu 24.04 has 255 and Debian 12 has 252, where it refuses and says so), a user manager with the cpu, memory and pids controllers, and refuses with a typed error naming the missing piece everywhere else (macOS, Windows, no user session), which keeps `no-confinement`. A program that needs a pseudo-terminal does not run in it. A mission's acceptance commands look their program up on the fixed system path, then on the PATH the app uses; the unit then also sees, read-only, what an allowlist of toolchain folders under your home (and `/home` itself) grants that one program, by its real path (links and a linked home followed): a mise install's version folder (`~/.local/share/mise/installs/<tool>/<version>`), a Go root (a folder with `bin/go` and `pkg/tool`) at `~/sdk/go<version>` or `~/go/pkg/mod/golang.org/toolchain@<version>`, or the one program file of `~/go/bin/<program>` or `~/.cargo/bin/<program>`. One of rustup's proxies (`cargo`, `rustc`, `rustdoc` and the others rustup installs, a link to `~/.cargo/bin/rustup`) gets rustup, bound at its own path and at the path of every proxy in `~/.cargo/bin` (rustup acts by the name it is started as, and cargo starts `rustc` by name), and of `~/.rustup` only `toolchains`, `settings.toml` and `update-hashes`, on the same owner checks, with `RUSTUP_HOME` set and `CARGO_NET_OFFLINE=true`; it is started by the proxy's name. Anything else under a home folder is refused, naming the rule: `~/.local/bin`, the rest of `~/.local/share`, `~/tools`, links into a repository, a mise shim (put the tool's version bin folder on the app's PATH instead), and any other link from outside the folder shown to a file of another name (the unit starts the real file, and a multi-call program acts by the name it is started as). A link inside the folder shown (mise's `python` to `python3.12`, `npm` to `npm-cli.js`) is started as itself, with its own folder on PATH. For go it also sees the module cache (`GOMODCACHE` as `go env` reports it, default `~/go/pkg/mod`; a public cache is readable by the project's test code by design), with `GOPROXY=off`, `GOTOOLCHAIN=local` and `GOCACHE`/`GOTMPDIR` in the criterion's scratch folder; where `GOPRIVATE`, `GONOSUMDB` or `GONOPROXY` is set (or named in `GOFLAGS`) in the app's environment or go's settings file, the cache is not shown, go runs offline without it, and the criterion's detail says why. Behind the allowlist it never binds the home itself, `/` or a top-level folder, any folder that is, holds or lies inside `~/.ssh`, `~/.config`, `~/.monoagent`, `~/.gnupg`, `~/.aws`, `~/.docker`, `~/.netrc`, `~/.git-credentials`, `~/.local/share/keyrings`, `~/.claude`, `~/.codex`, `~/.kube`, `~/.password-store`, `~/.mozilla`, `~/.npmrc`, `~/.pypirc` or `~/.terraform.d`, the app's database folder or the project folder, nor a program, or a folder from it (or from the module cache) up to the home, that others can write or that neither you nor root own; each bound path is checked again, same device and inode and no link, right before it goes to systemd-run. A program outside the home and the system's folders (`/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/opt`, `/nix/store`) is not bound but passes the same owner checks, up to `/` (a sticky folder such as `/tmp` counts as safe); with the home unknown, only a program in the system's folders runs. Such a command is not run and its result says why (`sdconfine/programs.go`, up to 600 bytes, with the home folder written as `~` so a long home does not cut the rule). Its canaries (C0 to C14, `verifier.RunCanaries`) must all hold before a command runs; C4 probes every one of the secret folders and files above that exists, as named and resolved, the targets of links inside them, and a folder that holds the scratch area by its other entries. The coder host runs the same self test as its probe, and tries a failed probe again every 10 minutes; units carry their host's pid and start time, so a sweep ends only a dead host's; a unit that fails to start or is killed from outside ends the criterion in error, never in a verdict.

The host step (S7c1b, `internal/coderhost/pursuit_check*.go`) is OFF unless the coder host starts with `MONOAGENT_PURSUIT_VERIFIER=runtime/model` (the checker; read once at start; works only with `MONOAGENT_PURSUIT_JUDGE`; no live off; with it unset nothing of it is built). It runs in a goroutine of its own, never inside a pass, started after the wake-up step once: the verifier is ready and the judge, checker and lead are pairwise different (`verifier-pin`), the goal is locked and its hash recomputed, no task is workable or blocked, one at least is not an epic and no writer branch is unmerged, no check runs and none waits for your answer (`goal-check`, `goal-answer`), the lead and every chat of the mission are idle with nothing queued, nothing in the project folder has changed for two minutes, the same project is not checked twice unless you acted, the caps hold (2 an away window, 6 since an accept or reject, 4 an hour on the host, one at a time, 10 minutes a check, 3 reviewer failures in a row: `verifier-failing`), and the project folder (the lead's chat folder as the host's row has it, resolved through links) is not `/`, your home or the host's state folder. A check costs at most $0.50 (the reviewer call), counted from the moment its row starts: a running, abandoned or cost-unknown check counts at $0.50, a check that never reached the reviewer counts $0, and the checks count toward the 20 percent rule. Command output text goes to the reviewer only for confined runs (never for unconfined runs). A restart ends the checks an earlier host left running (abandoned, at the cap; only those started before this host started). A confiner that fails to build or to prove itself on a Linux user manager is a refusal that names the missing piece, never a fall back to unconfined.

The wakes about checks (S7c2, `internal/coderhost/pursuit_check_wake.go`; the host never accepts or rejects a goal, only `AnswerRubric` by the operator does): the wake texts are fixed sentences of counts, host-written criterion ids and closed enums (`missionpursuit.GoalChecks`/`SummarizeCheck`, which show an unknown value as `unknown`), never a program's output, the checker's reason, a title, the person's note or a path. A check whose latest outcome is failed, error or rejected is a finish park: it feeds the epoch engine's `FinishParks` (via `pursuitInputs.finishParks`, clamped to `types.MaxParkedFinishRounds`, zero when a later check overtook it), earns one epoch and so one ordinary wake-up (`g.parkWakeDue` lifts the "no open work" refusal for it, as `closeWakeDue` does for the close wake), and counts as a parked question in the away limits (`CheckSpend.Parks`, added to the gate's parked count). Blocked, stale, cannot-check and abandoned checks wake nobody. When the person's last yes accepts the latest check of the locked goal and the work is settled, one accept wake (`pursuit-accept-<check>-<random>`, `EnqueueWithAccept`, the only caller is `pursuitAcceptWake`) tells the lead to call `mission_finish`: same gate, away limits, hourly and per-mission wake caps, cap X and run-time recheck as any `pursuit-` wake, plus `verifierReady()` and "still the latest, still accepted" at run time. After an accept or reject the same project is not checked again, a changed one is. `dynorg.readyToClose` and `mission_finish` refuse to propose the close while the goal is locked by a started pursuit and no accepted check exists, when the host runs goal checks (the host's published `verifierPin`, display-only, can only add this refusal) or a check exists (`MissionConfig.GoalClose` = `missionpursuit.Store.CloseRefusal`); the person's own close is unchanged. `mission_goal_status` and `task session goal show` carry the same `checks` block (counts and ids only).

Preconditions for the host step that runs the checks (S7c1; the host step honours (2) to (4), counts a check as above and takes each check's round from the rows as MAX(round)+1; (1) is narrowed to a quiet-tree wait, an identical digest before and after the copy and a digest under a deadline, with the parent-swap residual below), recorded here because the store and CLI do not enforce them: (1) the snapshot and the digest that `goal answer` recomputes read a project the mission's lead controls. `finish.DigestTree` now opens each file without following a link or waiting on a pipe and requires the open handle to be the regular file the walk saw; a directory above a file that is swapped for a link between the walk and the open is NOT caught, and the digest has no deadline, so the host must snapshot only a quiet tree and run its own digest under a deadline. (2) A check that ends abandoned, or is swept at a restart, records the per-call cap with `cost_known = 0`; the host's caps must count any check that is not `cost_known` at the cap and never sum `cost_micro` alone. (3) `mission_pursuit_state.base_check_id` exists but nothing writes it yet: the host step sets it where it sets `base_judge_id`. (4) The person's writers (`AnswerRubric`, `SetUnconfinedChecks`) and the operator view of a check are called only from `internal/cli/task` (a source guard lists every call site in the repository); they take a `tasks.Actor` that is only a struct, so no other package may build a Human actor for them.

### Persistent coder sessions (`coder host`, `coder sessions`)

A coder turn used to be a child of the desktop app and died with it. A **session** is a coder conversation
the **coder host** carries on: the host is one detached process per database that runs each turn as its own
detached `chat --conversation` process, takes its commands from the database, and leaves running turns alone
when it stops (the next host finds them again by pid and start time). The app sends a coder conversation's
turn to the host and follows the turn's journal; closing the app does not stop it. Scoped chats do not use the
host.

A mission chat's `desktop_apps` setting lists the apps the operator chose for desktop control before its first message (empty: no desktop); the desktop helper holds every turn of the mission and of its child chats to it.

```bash
monoagentcli --profile work coder sessions send <conv> "run the tests and fix what fails"   # starts the host if none runs
monoagentcli --profile work coder sessions list --json            # sessions, state, access, waiting commands, and whether the host runs
monoagentcli --profile work coder sessions stop|pause|resume <conv>
monoagentcli --profile work coder sessions command <id>            # how one queued command ended: pending, done, or failed with the reason
monoagentcli --profile work coder sessions mission-children list                 # operator: child-session policy per mission lead (set: see Missions)
monoagentcli --profile work coder sessions budget list --open|grant <id> [--usd N]|decline <id>   # operator: a mission lead's requests for more budget (see Missions)
monoagentcli --profile work coder host status --json               # running? pid, since when
monoagentcli --profile work coder host stop                        # the host only; running turns keep going
monoagentcli --profile work coder host restart                     # operator: stop the host and start a new one so it reads saved settings (the app's "Restart coder host"); refused while an open-ended run in a process group (macOS) is open: stop the run first
monoagentcli --profile work coder host pursuit status --json     # the pursuit loop switch: on by default, idle until a judge is chosen (see "Mission pursuit")
```

- **Operator only (exit 3, `operator_only`):** `sessions send|stop|pause|resume`, `sessions settings set`,
  `host run|stop|restart`. An agent can neither start a full-access turn nor steer a session; reading `list`, `command` and
  `settings get` is the operator's, or an agent's own tree with its session token; `host status` is open. A queued send expires after 6 hours; at most 50 sends and
  50 control commands wait per conversation; a message is at most 256 KiB.
- **State:** `idle`, `running` and `paused` (no new turn starts; a running one finishes). `waiting_user` and
  `stopped` exist in the schema and nothing sets them yet. Sends to a busy or paused conversation wait, in order. `stop` ends the running turn **and drops the sends queued before
  it**. Commands run in the order they were queued.
- **Unattended:** a session may be run by the host with nobody there, at the access level of its conversation
  (the only limit besides the `coder set` caps). Today the flag gates one thing: the host's own scheduled
  check-ins (below); a message a person queues runs either way. The desktop pane always shows
  `Unattended: on · <access>`; `sessions settings set <conv> --unattended false` turns the check-ins off.
- **Settings** (`sessions settings get|set`, JSON in `--patch`, only the named settings change, a name that is
  not a setting is refused): `checkin_minutes`, `skip_if_unchanged`, `checkin_triggers`, `silent_minutes`,
  `active_hours` (`HH:MM-HH:MM`, local time), `checkin_limit`, `autonomy_preset`, `autonomy_classes`,
  `max_children`, `max_concurrent`, `max_depth`, `agent_approval`, `approval_ceiling_usd`, `chat_mode`, `mission_directions`, `mission_worker_reservations`, `owed_stop_notice` (set by `doomsday stop` when its chat message could not be written, never by hand: a closed code and times naming the run, from which the next stop rebuilds the message), `mesh_visible`, `mesh_alias`, `mesh_accept`. `get` lists which
  are operator-only and the values each allows, and a `digest` (`coderhost.SettingsDigest`, a sha256 of the settings as stored): `set --patch ... --expect DIGEST` is a compare-and-set, refused ("changed since they were read") when the stored settings are not those the digest names; the app passes it for an autonomy patch so the widening dialog judges the very settings the write changes; without `--expect` the write is made against whatever is stored (the operator's terminal). The app's judgement of an autonomy patch uses `coderhost.AutonomyAfterPatch`/`AutonomyWidens`, held to `Settings.Apply` by a seeded property test. `max_concurrent` (1 to 10,
  default 2) is the most children of one master that run a turn at once: a send to a further child, from a person
  or a master, stays pending and starts when a slot frees. Sends keep their order within a chat; across chats
  the freed slot goes to the oldest waiting send of that master (a master's send that its paused or stopped
  master holds does not reserve one). Only turns this host started (or
  adopted when it restarted) are counted. A send held by the cap (or deferred by an open run's governor, `ErrDeferred`) is waiting for a slot, not abandoned: the
  15 minutes after which a master's send or an `answer-m-` note expires do not run out while it is held (`busyChats` spares the chats held on the pass before, #1815),
  and every send still expires after 6 hours (`answer-d-` and `answer-p-` notes included) with the expiry reason; an expired answer note
  gives its question back without counting as a failed answer (expiries are counted apart and, after 10, the
  question stays parked: the master can no longer answer it). A re-check that cannot read (a database error: settings,
  turns, children, the master's session or mission) holds the command for the next pass instead of failing it and logs
  it at most once an hour; after 5 passes and a minute it fails with the real reason, so a persistent fault (stored
  settings that are not valid) shows. A command is ended only while it is still pending, so a stop from another process
  keeps its status. If the count or the master's settings cannot be
  read (a database error, not just no stored settings) the cap holds, the send is tried again on the next pass
  and the host logs it at most once an hour per master; a stop or pause on a held chat still runs. The autonomy settings are acted on (below). `max_children` and `max_depth` hold when a child is linked.
- **Chat mode:** `sessions settings set <conv> --chat-mode off|mission|open` (operator only) is chosen before the first message and locked from it on; `sessions chat-modes --access LEVEL` lists what can be chosen; `--mission` below is its old spelling.
- **Mission toggle:** `sessions settings set <conv> --mission on|off` (operator only; an agent or a master with a
  token is refused, `--patch` included) is the per-chat switch for missions, the `mission` setting. On, every turn of
  the chat, from the first, is a confirmed mission (`missionConfig`), so the lead gets the mission tools and prompt
  without proposing; `mission_propose` and `send --mission` still work for chats with it off. It needs coding
  access or more (`dynorg.MissionAccess`; below that the set is refused and `settings get` says `available:false`).
  While the chat has an open mission session (draft, running or paused; only a session of kind `mission` counts) it
  stays on: `--mission off` and `--patch '{"mission":false}'` are refused with the session id and the way out
  (`task session stop|close <id>`; pausing keeps it open), and so is off when the store cannot say whether a mission
  is open. `settings get` has a `mission` object `{on, locked, sessionId, available, reason}`; an open session reads
  as on and locked even when the flag was never set. The desktop coder pane header shows the switch (disabled with
  the reason when locked or below access) and a `Mission` chip while it is on.
  **What the toggle does not do:** it governs the missions it starts (toggle-confirmed turns). A mission confirmed on a
  single send (`send --mission`, the operator's per-turn confirmation) is a separate authority with no creation guard on
  the stored switch, so it can open a mission session while the switch is off; and turning the switch off is not a stop:
  a running mission, or a confirmed turn still running, keeps going until `task session stop|close <id>`.
- **Masters and children:** `sessions settings set <conv> --role master`, then `--role child --parent <master>`
  for each child (the master must be a master with room under its `max_children`; depth is 3 by default, the
  operator's `max_depth` up to the hard 4; a session with children cannot change role).
- **Check-ins:** the host looks at each unattended, idle master that has children and queues one short turn
  for it with a digest, when `checkin_minutes` (default 15, 0 = off) have passed since the last look, or when
  a child finished, failed, was paused or went silent (`checkin_triggers`, `silent_minutes`). With
  `skip_if_unchanged` (default) a quiet interval is only a look. At most one per minute, counted from the later of
  the last look and the master's newest turn; never while the master is busy (it gets one catch-up afterwards); after a check-in
  turn that failed or was interrupted only the timer brings the next. After `checkin_limit` (default 48) check-in turns in a
  row (a failed or interrupted one counts) with no message from a person, the master waits for one (the pane
  says so, within about 15 seconds). A queued check-in lives 15
  minutes and is checked again when it runs. The digest holds only the host's records (conversation ids, state
  and turn-status words, counts, ages), never text an agent wrote (for a master with an open task session: its state word and task counts, and a change in them counts as a change for `skip_if_unchanged`; also a solo session bound to a running task session with open work gets check-ins, with only that line). Host-made turns carry the turn-id prefix
  `checkin-`; the limit counts it, so a later path that starts turns without a person must use its own prefix.
  `child_question` and `budget_80` are accepted settings that do not fire yet.
- **Autonomy** (`autonomy_preset`, `autonomy_classes`, operator only): when a session meets a gap
  (`ambiguity`, `scope_growth`, `risky_action`, `verification_failed`, `missing_credential`, `child_conflict`),
  the policy says only WHO answers: `user`, `master` or `model`, and what happens when nobody does
  (`park` or `take_default`). `ask-always`: the user (for `park`; `record` takes any non-hard class whatever the preset). `ask-on-risk` (default): the model settles reversible
  `ambiguity`, `scope_growth` and `verification_failed`; the master (the user, without one) gets the rest.
  `decide-and-log`: the model also settles irreversible ones and `child_conflict`. Code enforces, whatever the
  preset or override: `risky_action` and `missing_credential` are never answered by the model and never take
  a default (a settings write that says so is refused), a missing master becomes the user, and an answer is
  only text: it cannot raise access or a budget, change a setting or pass a send gate.
  `sessions decisions list|show|revert <conv>` is the ledger of decisions made without a person
  (revert only marks the row; it starts no turn). A question nobody present can answer is parked
  (`sessions questions list [<conv>]`) and the session goes to `waiting_user` (other sessions carry on; a
  message you send still runs); `sessions questions answer <conv> <id> <text>` (operator) answers it when the
  policy names the user; the host then sends it with a turn id `answer-...`, which is host-made like
  `checkin-`: counted by the check-in limit and never a mission confirmation. After 30 minutes a question with
  a default and a `take_default` fallback gets that default (a ledger row, made by the model). A master answers
  with `sessions questions answer <child-conv> <id> <text>` under its session token, or the MCP tool `session_answer`
  (mutating: needs `--allow-mutations`): the master is the conversation the verified token names (`master:<conv>` in
  `answeredBy`), only for a question of its own direct child (the conversation must be a direct child of the caller, the question
  must be that conversation's, and the policy must name the master for that class); every other case (unknown id,
  another profile's or session's question, a peer, an ancestor or a higher ancestor of the child, the session's own
  question, an unrelated session) is
  refused with the same `not_yours` text, so the verb is no way to find which questions exist. The note is the same
  host-made `answer-m-` turn (issuer = the master, counted in the streak, gated at the limit, sealed as data, never a
  mission or approval). With no token the verb is the operator's (`RequireOperator`); a token that does not verify is a
  refusal, never a fall-back to the operator path. A session's own model parks and records
  through `sessions park` / `sessions record` and the MCP tools `session_park` / `session_record` (mutating; token
  required, see "Autonomy producer" below).  A default is not applied while the check-in limit is reached or the session is stopped. A master's answer and
  an applied default are held to the check-in limit too (refused, or failed when they run); every `answer-` turn,
  including a person's own answer, counts in the streak on purpose (the safe direction). A master's answer is
  queued with the master as issuer, so it runs only while the session is still that master's child. A paused master's
  answer is held until it resumes; a stopped master cannot answer. If the note that carried an answer or a default
  fails, is cancelled or expires before it runs, the question is open again (the host does this on every pass) and
  a default's ledger row becomes `not_applied`. Notes still waiting count toward the check-in limit. A command that failed after its turn
  started does not reopen the question (the model may have read it). A question whose note failed twice is left
  for a person: no default, no master answer; a default is also held for 30 minutes after a failure and never
  taken when the session's budget is used up.
- **Autonomy never approves.** No autonomy path (a preset's decide-and-log, ask-on-risk model decisions,
  `take_default` / `ApplyDefaults`, `answer-p/m/d-` notes, master answers, `ReopenFailedAnswers` redelivery) can
  confirm a mission, approve a plan, resolve an HIL gate, approve a task session or change an operator-only
  setting, access or budget. Two layers check it. The behavioural backstop is
  `coderhost/autonomy_noapproval_test.go`: it runs every preset x class x override x reversibility x answerer
  (plus failed-start variants: the reopen path is covered there for failed starts only; expiry has its own test) with a genuinely signed mission confirmation in place, starts the notes with a
  fake launcher, asserts that turns of each origin (`answer-p-`, `answer-m-`, `answer-d-`) really started, none
  with a token, that only the person's own mission send had one, and that nothing outside the queue, the
  questions, the ledger, the host-turn and turn-cap tables (`coder_session_commands`, `_questions`, `_decisions`,
  `_host_turns`, `_turn_caps`, `sqlite_sequence`) changed, and that no setting, unattended flag, budget, role or
  parent of any session changed. It is a host-side check against a fake launcher: it does not run real agents,
  which are governed by the existing operator-only gates. The static guard (`autonomy_guard_test.go`,
  `autonomy_guard_pkg_test.go`) fails when the autonomy, ledger or parked sources name an approval writer,
  import another package, touch a table outside theirs (string pieces joined with `+` are read together; text
  built from a variable is not seen), when any other file names a writer outside its owners, when a row of
  the queue or of sessions is inserted outside `store.go`, or when a new place queues a command. The person's
  own path (`internal/cli/chat/coder_sessions.go`, which confirms a mission the operator sent) is outside this
  package's guard.
- **Mesh** (needs monomind 2.29+; the host does not check the version, it just tries `monomind mesh who` to
  start the hub): with `mesh_visible` (default on) the host keeps the session on monomind's mesh between turns
  (until it has been idle for 6 hours), as `coder-<folder>-<start time>` (or `mesh_alias`), with a state word as
  its task and nothing else (no prompt text, no access level, no path). What other agents sent it is put, sealed as
  untrusted peer content, in front of its next turn, and only marked read once that turn has started; it never
  starts a turn or grants anything. `mesh_accept` decides who is heard: `subtree` (default: its master and
  children), `project` (any local process that claims this project: the project id is the sender's own
  claim) or `none`. `MONOAGENT_MESH=0` or monomind's `MONOMIND_MESH_AUTOJOIN=0`, set where the host starts, stops the host's
  presence. A running turn registers itself through monomind, under its own name, only when
  `MONOMIND_MESH_AUTOJOIN=1` is set there: every agent turn is otherwise kept off the mesh, and only your own chat
  turns (desktop chat, with tools, coder) heed the `1`. A block that would not
  fit under the 256 KiB prompt limit stays unread; a fresh message from an unknown sender is left alone for up to
  10 minutes while a relative has not joined the mesh.
- **Master tools (child sessions):** every turn the host starts gets a **session token** in
  `MONOAGENT_SESSION_TOKEN`; it names that session (profile, conversation, turn) and is valid only while that
  turn is the session's current one (24 h at most; only its hash is stored, in `coder_session_tokens`). Only
  the host mints one and signs the row (HMAC under the profile's vault key); it also names the turn's process, and
  a call counts only from that process or a descendant of it (Linux and macOS; elsewhere the signature and the turn only). This process check is a courtesy layer: on Linux it reads `/proc` in the caller's own mount namespace (on macOS the kernel's process table through sysctl), which a same-user process in its own user and mount namespace can present differently (see SECURITY.md, "Persistent coder sessions"); the real boundary against a same-user sibling is the OS user or a sandbox, and a turn that runs with peer-credential binding (on by default where the machine can run it; see SECURITY.md, "Peer-credential binding is on by default") additionally presents its token through the binding service, which learns the caller from the kernel instead of from `/proc`. A tool that daemonises (`nohup`, `setsid`, a double fork) or runs in a container/another pid namespace is outside the tree and is refused with a distinct reason ("not inside the session's turn process tree"); nothing is loosened for it. A host started from inside a session's turn binds no tokens (it logs a warning).
  The turn keeps it in its environment so its shell and MCP server can call the master tools.
  **The token does not choose the profile:** inside a turn these commands still need `--profile <the session's
  profile>` (neither the token nor the environment supplies one, and another profile's token check fails). The
  mono-agent section of a workspace or full turn's instructions and a master's check-in digest give the command
  with it; the profile refusal inside a turn says so.
  With a token, `sessions send|stop|pause|resume` and `sessions settings set --patch` act **only on descendants**
  of that session (the parent links are walked up in the database from the target; a peer, an ancestor, the
  session itself or an unrelated one is refused), `sessions spawn [--message M] [--access coding|workspace]
  [--cwd DIR] [--budget-usd N]` creates a child and `sessions status [CONV]` reads the subtree. A bad token is a
  refusal, never a fall-back to the operator path; without a token these verbs stay operator-only. The same
  verbs exist as MCP tools `session_spawn|list|status|send|pause|resume|stop|set|answer` (the mutating ones need
  `--allow-mutations`). `settings set` through a token may change only `checkin_minutes`, `skip_if_unchanged`,
  `checkin_triggers`, `silent_minutes`, `active_hours`, `mesh_visible`, `mesh_alias` (`AgentAdjustable`, an
  allowlist; a test fails for a setting in neither list); limits, autonomy, mesh_accept, role, access, unattended
  and budget are the operator's. A spawn needs a **master**, or a child with room (`max_children` above 0: a child below the working depth gets one), under `max_children`, `max_depth` (the
  working depth, default 3, at most 4; a master is level 1) and a rate of 6 per 10 minutes; the child runs the master's runtime,
  model and folder (or a folder inside it), at most the master's access capped at `workspace` and never `full`
  (an operator raises that), and its `--budget-usd` is carved out of the master's cap (`settings set
  --budget-usd`, operator only; a capped master must give its child a positive amount that fits). Each turn of a capped session runs under what it has left (budget, less what its turns cost, less what it carved for its children) as `--budget-usd`, which is a ceiling for **that turn**; the total holds because the next turn starts with what is left. A turn's cost is the largest total it journaled; a usage event that is present with cost 0 is a reported 0 (a runtime that always reports 0 is trusted at 0; kilo cannot be capped and is refused for capped sessions). Only a turn that started and journaled no usage event at all counts as having spent its whole cap, or its workers' cost if that is more (never both); a cap row of a turn that never started charges nothing. A carve is limited by budget - spent - carved: the running turn's own cap (fixed when it started) is not reserved, so a capped master's turn can spend its cap AND carve up to budget - spent - carved to children during the same turn: exposure per master turn can reach about 2x the budget (chains do not compound); the next turn starts from the true remainder. A send with nothing left (under $0.000001) fails with the reason. Cost comes from the runtimes' own reports (a runtime that reports none counts as $0, and kilo cannot enforce a cap at all). The issuer, not the turn id, is what marks a send as a master's: an issuer-tagged send can never be a mission, counts toward the host-made streak, and a `master-` turn id without an issuer is refused. Everything a master queues for a child except a stop (sends, pause, resume) shares 5 pending slots per child; its stops are counted apart (at most 2 wait per child, and a repeated stop is a no-op). A command a master queues records the master as its issuer and runs only while the target is still that master's child; a master's queued sends (not its pause or resume) expire after 15 minutes. With a token `list`, `settings get` and `command` show only the caller's own tree; without one they need the operator (an agent that lost or dropped the variable reads nothing). A master's message is **not a person's send**: its turn
  id starts with `master-`, it can carry no mission confirmation, and, like `checkin-`, it counts toward the
  host-made turns in a row (`checkin_limit`) after which the child waits for a person. A session below the boss of an
  open-ended run (its coder-tree root is the boss's conversation, read from the host's rows each time) gets host-made
  turns (a master's messages, answer notes, check-ins, pursuit wake-ups) only while the run is live (the run and the
  boss's session running, the run not committed past its budget, and for a session without a cap of its own the run's
  budget not used up, the boss not paused for want of progress); once the run is not
  live it gets none. While it is live, a run with a budget lifts `checkin_limit` to 500 in a row
  (`coderhost.RunCheckinBackstop`) for a session that, like every session between it and the boss, holds a cap of its
  own (so its spend is counted in the run's total); a run with no budget, or a session without such a cap, keeps
  `checkin_limit`. A session in no run keeps `checkin_limit`. `settings get` shows the limit the host applies now
  (`Store.EffectiveCheckinLimit`) for a master and for a lead with an open mission, a child lead included.
- **Mission directions.** The operator's `mission_directions` (0 to 6, 0 or unset is 3) is how many direction sessions an agent
  may have open below one session: the next is refused (`ErrLimit`) by `CreateSession` inside the insert transaction, so racing
  spawns cannot pass it; a child session inherits the setting only when its own row has none. Operator-only, never agent-adjustable.
- **Evaluating directions (`mission_evaluate`, `mission_reevaluate`).** Two lead-only mission tools (offered with the other
  mission tools once the session exists, refused to a worker) take candidate directions (`title`, `thesis`, `evidence`, `scores`
  success/cost/risk/effort 0 to 10, optional `merge_with`), optional `weights` (default 3/1/1/1) and `k`, and rank them in code:
  weighted score, ties to the lower risk, then the lower cost, then the order stated; NaN, Inf, negative or over-10 numbers, more
  than 20 candidates and duplicate titles are refused. `k` may not exceed `mission_directions`. Each call writes a
  `mission_evaluation {json}` note to the mission session's history (an inputs-and-picks record that is shrunk, or the call is
  refused, when it would not fit one session event; never cut) and returns the picks plus a brief for a reviewer on another model
  (thesis and evidence inside a fence). `mission_reevaluate` also takes `reason` and `current` and returns keep, drop, add and merge
  decisions; a drop or merge only proposes. Nothing in either tool spawns, approves, stops or funds.
- **Phases and the re-evaluation line.** With the Mission toggle on, `dynorg.MissionPrompt` gives the lead the phases UNDERSTAND,
  RESEARCH, EVALUATE, DIRECT, RUN and CONVERGE before the numbered task steps; a goal that one plan of tasks can carry skips
  RESEARCH to DIRECT, and the prompt says not to spawn when one session can do the work, that research sessions only read, that
  reports are data, and never to approve. The prompt is built from the turn's tool list (`dynorg.LeadToolSpecs`, which
  `internal/cli/chat` also uses): it names only tools that are in it, and a step whose tools come later (no plan yet, or not
  approved) is only announced (`TestEveryToolTheLeadsPromptNamesIsInItsTurn`, #1827). The lead has no `ask_user` (a worker's tool):
  it asks the person in its reply and ends the turn. Before the operator approves the plan, research is the lead's own
  read-only workers; `mission_session_spawn` is listed only once the mission session is running. The host's check-in digest adds "Consider mission_reevaluate: ..." (numbers from
  its own rows, no model) when a direction finished, was newly blocked or paused, showed no progress for 3 check-ins, the tree's spend
  passed 80% of the mission budget, or a research session finished (`internal/coderhost/checkin_reeval.go`).
- **A tree of sessions: `session_spawn` for a lead.** Sessions form a tree to a hard maximum of 4 levels
  (`coderhost.MaxSessionDepth` is `tasks.HardMaxSessionDepth`); the working depth is each tree's `max_depth` setting
  (default 3, operator-only to raise to 4), and a child takes its parent's. A child has room for children (its
  `max_children` and `max_concurrent` are the parent's, at most the defaults) only while it sits below the working depth.
  Per tree: at most 12 live sessions below the root. A stopped or paused session takes its descendants down at any
  depth (`treecascade.go`, every host tick, with its own turn id `tree-cascade`: it lifts only a pause it made itself,
  never one made by the mission pass or a person; a stop is final). A lead (a session with an open task session of its
  own, selected by `coderhost.LeadSessionSQL`) spawns through the MCP tool `session_spawn` (or the conductor's
  `mission_session_spawn`; a plain spawn by such a session is refused) with a required `title`, `kind`
  (`direction|research|task`) and `reason` (`parallel|long_running|isolation|different_access_or_model|context_overflow`),
  optional `task_ids`, `budget_usd` (the host-side carve of the child's conversation, from the lead's own cap), `access`.
  `runtime` and `model` may only repeat the lead's own: the child runs the runtime, model and provider of the session that
  starts it. It creates the child coder session and a named task session below the lead's, through the task store's
  `CreateSession` (so its ceilings, including a closed or archived ancestor, apply), with no budget of its own and at
  most 25 tasks (the new chat's budget cap is computed from the lead's task session, not from the lead's chat: the request may ask for at most 40% of what that session has left, 20% of it when the request names none, and it is refused when nothing is left, `childShare`; a lead whose session has no budget gets what it asked for); a failure of the second removes the first. The lead's task session must be running. Spawn advisory
  (`coderhost.AdviseSpawn`, a pure function): a request whose scope is small (at most 3 open tasks of size `s` or smaller
  read from `task_ids`, one writer, no parallel branch) is refused once with "doable in this session" (code `advice`);
  the repeat with a reason that applies is accepted. The one refusal is remembered in `coder_spawn_advice` (migration 144).
  A refusal for a limit (`limit`), the advisory refusal, and a spawn that failed after it started ("not made") are each a
  decisions-ledger row of the model; refusals of the gate, of the input (title, kind, reason, task ids), of a session that is
  not running and of a share the lead cannot afford are returned to the lead and leave no row. The accepting row
  (`scope_growth`, master) is written only once the spawn is made. A `research` session runs `scoped`. Task children of a mission (the launcher) additionally need the
  operator-only switch `coder.mission_children_enabled`; sessions started by `session_spawn` are not mission task children
  and do not go through Reserve or that switch.
  A `session_spawn` is not one write: an intent row (`coder_spawn_intents`, migration 144) is written first and ends in
  one transaction with the acceptance row; the host's sweep (every Tick, bounded, per profile) removes the child and its
  draft task session of an intent older than the lease (2 minutes), and while an intent exists every `session_spawn` of that lead is refused, not only the same request. An intent whose child is already named is ended after the lease (2 minutes, doubling per attempt); one with no child yet (the spawn died before naming it) waits 3 leases, about 6 minutes, because the child may still be created. A task session no longer a draft is never touched: the intent becomes `needs-operator` (logged, still blocking that lead). The operator lists the held intents with `coder sessions spawn-intents list` (it also shows the generation) and ends one with `resolve SPAWNER --generation N (--keep | --discard) --confirm "resolve spawn intent"`: operator only (the gate runs before anything is read or opened), only a `needs-operator` row at that generation; `--keep` writes one acceptance row and leaves the child and its task session, `--discard` removes a draft pair the way the sweep does and refuses an approved or running one. `doctor` warns while one is held. A claimed row is re-claimed only after a lease that doubles per attempt (2 minutes first), and 5 failed cleanups also end in `needs-operator`. An orphan child whose crash fell between creating and naming it is not guessed (see SECURITY.md).
  Spawn churn has no cumulative cap: the bound is the per-master rate limit (6 per 10 minutes) and the per-tree live cap (12).
- **Reading questions and decisions.** `sessions questions list` and `sessions decisions list|show` need the
  operator's terminal or a session token. Under a token they show only the caller's own session and its
  descendants (any other session is refused with one text), and the text a model wrote (question, options,
  default, answer, choice, alternatives, reason) is returned cleaned of brackets, angle brackets, quotes and
  control characters on one line; the operator's terminal sees every row raw, including `madeBy` and the
  `reversible` flag the model claimed. An agent shell without a token reads nothing.
- **Autonomy producer** (`session_park`, `session_record`; CLI `sessions park|record`). They act on the caller's
  OWN session, named by the verified session token: there is no conversation argument, so session A's token cannot
  park or record for B, and a call without a valid token is refused (the operator has no session of its own and
  uses `questions answer` / `decisions revert`). The model supplies class, text and the `reversible` flag, and the
  host validates all of it: the class must be one of the six gap classes; `risky_action` and `missing_credential`
  can never be claimed reversible and can never be recorded as the model's decision (also refused inside
  `Store.Record` for `made_by=model`); `park` consults the policy (`Decide`) and, when the policy lets the model
  settle that gap, returns `model_decides` with the instruction to decide and call `record`; `record` takes ANY
  non-hard class whatever the preset or override (it ignores the autonomy preset and classes on purpose, by the
  user's decision: `ask-always` governs `park` only, and the ledger with its revert is the control); `made_by` is fixed to `model`, never read from the caller; the 20-open-question cap, the field caps and
  at most 20 `record` calls per session per hour apply, and the model's ledger rows (at most 500) rotate only among
  the model's own rows, so it cannot push a master's or an operator-visible row out of the audit trail. Neither call starts a turn, queues a command, or touches access, a budget or a
  setting, and the text is only data (it is sealed when it reaches a reader as an answer note). Host-side sanity rule:
  the ledger shows every model-made decision as `madeBy: model` together with the `reversible` flag the model
  claimed, and the operator can revert the reversible ones; the `reversible` claim is trusted (a model that
  mislabels a gap as reversible gets it recorded as its own), which is the residual trust (hard classes are not
  claimable). A session with no live master (a solo or master session, an orphaned child, or a child whose
  master is gone or stopped: the answerer is derived with `hasLiveMaster`, everywhere) has nobody to ask but the
  person, so `park` is refused for it (`ErrNoMasterDecide`; MCP `no_master`: "no master to answer: decide and call
  record, or stop") for every class but `risky_action` and `missing_credential`, and nothing is written. Those two
  are parked, for the person, and wait with NO timeout (at most 3 an hour per session, whatever its master,
  `ErrPersonItemRate`, counted in the same write that parks the question): no default is ever taken (`Decide`
  clamps the fallback to park, and `ApplyDefaults` skips any question that is a person item). With NO live master
  nothing but the person answers such a question. With a live master the master (a model) can answer it where
  the policy names the master (`ask-on-risk`), but the question is the person's too, and counts in "needs you",
  whenever the master cannot take it: it is paused, it is at its check-in limit, or the notes carrying its answer
  keep failing (the operator may answer it then and the master cannot: `Answer` uses the same predicate, `masterBlocked`, for both). The person sees such a question in `sessions questions list` (answered
  with `questions answer`), as the session's `waiting_user` state, and in `summary --section hil` as `coder_items`
  (a count per kind) and `coder_item_ids` (counted in "needs you"; oldest first; the app raises a desktop notification when an
  id appears that was not there). Every hard-class parked question gets a row in `coder_session_person_items`
  (migration 137: `kind`, today `parked_question`, and `ref_id` into that kind's table; other kinds can be added
  in `coderhost/parked_items.go`). The row has no status: whether the person has to act is derived each time (the
  question is open, its answerer is now the user, its session is not stopped), so a role change or a stopped
  master moves it in both directions. It is not a `hil_pending` row: those belong to workflow runs and a `hil
  approve` must never answer a session. The count, the ids and the notification carry no text.
- **First-run checks** (for the operator's first real run; none of this is verified live). `spawn` works only
  with a master's session token, so the steps that spawn are done by asking the master, in its chat, to run the
  command in its turn; the rest is the operator's own terminal:
  1. *Budget caps:* `monoagentcli --profile P coder sessions settings set <master-conv> --budget-usd 2`; ask
     the master to run `monoagentcli --profile P coder sessions spawn --message TEXT --budget-usd 1.5`, then the same with
     `--budget-usd 1` (refused: it does not fit); `monoagentcli --profile P coder sessions status <master-conv>` shows carved and left; a
     capped turn runs with `--budget-usd` equal to what is left; a runtime that reports no cost counts as 0
     (kilo is refused for a capped session).
  2. *Spawn limits:* a child at the working depth that tries `spawn` is refused (it has no room for children; at the default depth 3 that is a level-3 child, while a level-2 child gets `max_children` 4 and may spawn); a master past
     `max_children` is refused; the 7th spawn within 10 minutes is refused; `--access full` is not accepted
     (`coding|workspace` only) and a child is never above its master's access.
  3. *`answer-` turns:* `coder sessions questions list <conv>`, then `coder sessions questions answer <conv> <id>
     "text"`; the turn that runs has the id prefix `answer-`, is counted by the check-in streak and starts no
     mission; with `checkin_limit` reached the answer is refused or fails when it runs; a default is taken only
     after 30 minutes and never for `risky_action` or `missing_credential`.
  4. *Missions:* confirm a mission (`coder sessions send --mission <conv> TEXT`), approve its plan, close the
     app mid-run: workers and the board survive and the next turn resumes from `mission_status`; a check-in of a
     master with children shows the mission line; a mission lead without children is checked in on while its task session
     is running with open work and never while it is a draft or paused; a draft session starts no worker for a check-in turn.
  5. *Autonomy producer (ask the master, in its chat, to run these in its turn, each as `monoagentcli --profile P ...`; none of it is verified live):*
     `coder sessions park --class risky_action --question "delete the build dir?"` parks on the caller's own
     session (the session goes to `waiting_user`; `questions list <conv>` shows it, answerer `user` for a master
     with no master, `master` for a child; `summary --section hil` counts it in `coder_items`); a park of
     `--class ambiguity` by a session with no master is refused with "no master to answer: decide and call
     record, or stop"; the same with `--reversible` by a child under `ask-on-risk` is refused with "decide, then
     run `coder sessions record`"; `coder sessions record --class ambiguity --choice tabs --reason
     ... --reversible` writes a ledger row shown as made by the model (`decisions list <conv>`), also under
     `ask-always`; `record --class risky_action ...` is refused; `--reversible`
     with `risky_action` is refused; 21 open questions are refused. Run without the session token (operator
     terminal) both verbs are refused. A child asks the same, and its master answers with `questions answer
     <child-conv> <id> TEXT` from its turn (turn id `answer-m-`, `answeredBy` `master:<conv>`). A master can read the parked questions of its whole subtree but answers only those of its direct children (a grandchild's goes to the grandchild's own master).
- **Good to know:** the host and the turns it starts keep the environment of the terminal that started the host.
  `host stop` leaves turns running: `sessions stop <conv>` first if you want them ended. Queued sends only
  expire while a host runs. `send` and `questions answer` print `hostStarted: true` only when that call started a
  host (a host that was already running gives `false`).
- **Files:** `<db dir>/coder-host/` holds `host.lock`, `host.json`, `host.log` and `turns/<turn>.log`; the
  logs hold turn output and are never pruned.
- **Not run by agents:** like `wails dev` and the real coder run, starting the host is the user's own act from
  a terminal; an agent shell is refused. Every `coder host` and `coder sessions` command names `--profile`
  (the host serves the whole database, but the profile gate treats them as profile commands) and needs the
  monoes.me sign-in like the rest of the CLI.

