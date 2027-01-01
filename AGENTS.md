# AGENTS.md — mono-agent for AI agents

Entry point for AI agents (Claude Code, Codex, Cursor, …) discovering or
driving this tool. Everything here is verified against the CLI source in
`cmd/monoagentcli/`. When in doubt, trust the CLI (`monoagentcli ref`) over
this file — it ships with the binary and cannot drift.

## What this is

**mono-agent** is a workflow automation engine that runs on your machine — an n8n
alternative packed into a single Go binary (`monoagentcli`). Build workflows
from nodes (triggers, HTTP, databases, AI, comms, services), run them on
schedule/webhook/manual, and manage everything from the CLI or an optional
desktop GUI (`wails-app/`).

- A workflow's JSON file and database rows are published together (`workflow.HybridWorkflowStore.Publish`: intent row, file, then rows plus version; recovery rolls back an unfinished change). A hand edit of an existing workflow's file is imported as a new version and removes the workflow's earlier approvals. A file with no stored copy that appears after the store was first used is neither imported, served nor listed: `doctor` shows it (profile, node types, sha) and `doctor fix workflows.publications.adopt:<id>:<profile>:<sha>` adopts it inactive; create workflows with `workflow import`/`save`/templates, not by writing files. `doctor` also lists unfinished or unresolved changes.
- All state lives in `~/.monoagent/` (SQLite + JSON workflow files). Every
  command works from any directory — there is no per-project setup. One
  exception: `monoagentcli init` also copies skill files into
  `~/.claude/skills/` when `~/.claude` exists, and into `~/.codex/skills/`,
  `~/.gemini/skills/` and `~/.config/opencode/skills/` (opencode only
  without `~/.claude`) when those folders exist (a local file copy; no
  network).
- A monoes.me sign-in is required since 2026-10-11 UTC (see
  [monoes.me account](#monoesme-account)). Your data stays on your machine, and there are no analytics or usage
  counters. What can leave the machine (see [SECURITY.md](SECURITY.md) for the
  full statement): the monoes.me sign-in and its refresh (the account, the time
  and the IP address; with `--email`, the address you type), update checks, the
  API calls your workflows make, commands you explicitly invoke that talk to an
  external service (e.g. `login`, `library`), and
  opt-in crash reporting. Crash reports are written to local files under
  `~/.monoagent/crashes/` by default and are only filed to GitHub when
  `MONOAGENT_CRASH_REPORT=1` is set **and** the `monomind` CLI is on PATH.
- Services are automated via their **official APIs** (OAuth/API-key
  connections). Some nodes use **browser automation on the user's own
  logged-in session** (e.g. Gemini image generation — no API key needed).
- **Social platform nodes** (Instagram, LinkedIn, X, TikTok, Hacker News,
  Product Hunt) are in the default build and in every release. A
  `go build -tags nosocial` build leaves them out; there those node types
  are absent, not merely disabled.
- **Web automations come from monoes.me.** The app no longer ships the
  browser automation packages (gemini, hackernews, instagram, linkedin,
  producthunt, tiktok, x). Their node types exist once the package is
  installed: `monoagentcli library login`, then
  `monoagentcli --profile work library install automation <id>` (see
  [monoes.me library](#monoesme-library)). Packages an older release
  installed keep working. The compiled bots they call stay in the binary.

## Start here

```bash
monoagentcli ref            # the offline manual — read this first
monoagentcli --help         # command list; the root help includes an agents note
```

`ref` subcommands (all offline, always current with the binary):

| Topic | What it covers |
|---|---|
| `ref commands` | Every CLI command with flags and examples |
| `ref nodes` | Every node type, grouped by category |
| `ref node <type>` | Deep docs for one node type (config, inputs, outputs) |
| `ref workflow` | Workflow JSON format and connection model |
| `ref expressions` | `{{ }}` template syntax and built-in functions |
| `ref examples` | Common workflow patterns |
| `ref templates` | The bundled ready-to-run workflow templates |
| `ref connections` | Profiles, OAuth, credential resolution — **read before touching `--profile` or credentials** |
| `ref crawling` | Automating sites with no built-in node type |
| `ref account` | The monoes.me account — commands, states and reasons, what stays open, headless and Docker |
| `ref api` | HTTP API surface (`monoagentcli httpapi`) — endpoints, auth, redaction, status-code mapping, and the OpenAI-compatible `/v1` API |
| `ref tasks` | The profile's task board — columns, who may do what, the agent loop, JSON documents and error codes |
| `ref browser` | Driving the user's browser from an agent — commands and their JSON, the origin policy, form submits that wait for approval |

Prefer `ref` over guessing from `--help` alone.

## Health check

```bash
monoagentcli --profile work doctor                 # check everything monoagent needs; exit 1 = a required check failed
monoagentcli --profile work doctor --json          # stable report (schema "v":1): results[] with id/group/status/summary/fix
monoagentcli --profile work doctor --fix [--yes]   # apply fixes (auto ones directly, confirm ones after asking / with --yes)
monoagentcli --profile work doctor fix <fix-id> --json   # one fix, progress as NDJSON {"kind":"line"|"done"|"error"}
monoagentcli --profile work setup [--yes] [--runtime claude] [--autostart] [--mcp] [--deps]  # guided: fix everything, offer extras, report
```

When a bridge version differs from the CLI, `doctor` offers
`browser.bridge.service.restart` for a systemd user service whose MainPID
matches the bridge. The fix restarts that service and verifies the new
bridge version; if the service still uses an older binary, update that
binary too. Daemon-owned bridges retain `browser.bridge.restart`.

Groups: `core` (data folder, database, profile, vault, PATH, disk, the monoes.me
sign-in as `core.monoes_account` — ok; warn in the grace window; fail when locked; fix `account login`, or `update` for `key_unknown`; and the `coder.open_mode` row "Open-ended mode" with one child per prerequisite of the open-ended chat mode: OS (macOS is refused until #1610), the kernel's peer-credential query, the containment unit's cgroup v2 / delegation / `systemd-run` steps, the peer-credential binding setting (off by default; fix `coder set --peercred-binding on`), the vault key, the coder host, the sign-in, and an already active run (until `doomsday stop`); each failing child names its exact fix; read-only, needs `--profile`, never required so it does not change the exit code), `monomind`
(Node.js, monomind install/version/features, profile `monomind init`) and
`runtimes` (one row per AI agent runtime), `browser` (browser, extension,
bridge, pairing), `automations` (installed packages that are unavailable,
and broken or decaying selectors — each with its `automation rerecord` fix;
read-only, never installs packages; with none installed it points at
`library install`), `services` (daemon, start at login; the daemon row warns when
the running daemon's version differs from the binary's, manual fix
`services.daemon.restart`: `daemon restart`) and `integrations`
(Claude Code skills, MCP registration, TypeSafe Jev key as `jev.key`,
skipped when another decision provider is the default and no TypeSafe key
is set; `jev.api` checks the default decision provider, on demand with
`--deep`), `accounts` (third-party platform login expiry, not the monoes.me sign-in;
with `--deep` also live tests of saved connections — a failing OAuth
connection with a refresh token gets a silent refresh fix when the service refused its credentials (401/403) or the token
has expired, and a refresh that asks first for other failures). With a monomind that has `doctor-json`, the `monomind` group also lists
monomind's own checks for the profile folder (fixes: `doctor fix
monomind.doctor.fix:<component>`); `--projects` / `--project <path|name>` run
them in each monomind project inside the profile folder
(`monomind.doctor.fix:<component>@<project>`). With `doctor-read-only` and
`doctor-offline` plain `doctor` runs monomind's own checks read-only with
`--offline`; `--deep` runs them whole (a monomind without both leaves them to
`--deep`). The group also checks that the profile's `.mcp.json` pins the
installed monomind (`monomind.mcp_pin`, fix `monomind.repin` = `monomind init
--force` in the profile folder) and whether the Claude Agent SDK is in
`~/.monomind/deps` (`monomind.deps`, optional fix = `monomind deps install`,
also `setup --deps`). `--group <g>` / `--check <id>` narrow the run; `--deep` adds network checks
(e.g. update availability). Checks never change anything — only fixes do.
Run `doctor` first when something environment-related fails.

`core.agent_isolation` (internal/health/agent_isolation.go) is read-only and offline and never fails by default: it reports
whether bwrap (Linux, and whether unprivileged user namespaces work) or sandbox-exec (macOS) is present. On Windows there is no
sandbox; the agent runs as a separate low-privilege account (docs/agent-mode-windows.md, embedded via docs/embed.go and printed by `monoagentcli agent-mode windows`). `doctor --agent-account NAME`
(or `MONOAGENT_AGENT_ACCOUNT`) lists the state folder with `icacls` and reports ok (no entry for the account), warn
(read, or unreadable list) or fail (write/full). The command runner is injectable (`agentIsolationProbe`); group
membership beyond Everyone/Users/Authenticated Users and localized group names are not visible and the detail says so.

Install an AI agent runtime: `monoagentcli agent install <runtime>` (npm
packages via system or managed Node; vendor `https` install scripts ask first
or take `--yes`; anything else prints manual steps). In `doctor`, per-runtime
installs are optional fixes (`doctor fix runtimes.install:<id>`) and are never
applied by `doctor --fix`.

No suitable Node.js (>= 22.12) for monomind? `monoagentcli nodejs install`
downloads a private one into `~/.monoagent/node` (from nodejs.org; the
archive's SHA-256 must match `SHASUMS256.txt.asc`, whose signature is
checked against the Node release keys pinned in `internal/nodemgr/keys`;
used only by processes monoagent starts); `nodejs status|update|remove`
manage it. Changes are serialised by a lock file in that folder, and
remove/update keep a version a running process uses (Linux; Windows refuses
the delete). When the system Node is missing or too old, the managed Node
is first on PATH for every child, workflow exec nodes included; the user's
own PATH stays in `$MONOAGENT_USER_PATH` (`nodemgr.UserEnv`/`LookPathUser`).

## Legacy top-level commands

Older top-level commands include `message`, `comment`, `search`, `list`,
`template`, `crawl`, `people`, `login`, `logout`, `connect`, `config`,
`export`, `status`, `init`, `run`, `action`, and `schedule`. They are
oriented toward the social platforms and the CRM features. `login` and `logout`
there capture social-platform sessions; they have nothing to do with the monoes.me
account (`account login`). The
social-oriented ones (`message`, `comment`, `search`, `list`, `template`)
appear in `--help` in the default build; a `-tags nosocial` build hides them
(they still work when invoked directly).
General automation lives under `workflow` and `node`; prefer those.

## Machine-readable output

The global `--json` flag works on most commands. Place it before the
subcommand: `monoagentcli --profile work --json workflow search`.

```bash
# What can this already do? Returns ready-to-run commands per hit.
monoagentcli --profile work --json workflow search <query>

# JSON schema for a node type (exit 2 on unknown type): config fields and,
# for most nodes, `outputs` (the keys its items carry; "*" = input passed
# through, "<name>" = a key named by a config field or an open key set).
monoagentcli node schema <type>

# Validate a workflow without running it (exit 3 on invalid). --json adds
# issues[]: {node_id, field, code, severity, message, hint}; codes
# invalid_workflow, unknown_node_type, missing_required, invalid_option,
# dangling_node_ref, bad_expression (errors) and unknown_field,
# unknown_upstream_field, needs_setup (warnings: e.g. no account chosen yet).
monoagentcli --profile work workflow validate <id>
monoagentcli --profile work workflow validate --file <workflow.json>
# Keys an app node sends that its operation doesn't declare (an agent's run of
# it waits for approval). No --profile, no database; exit 0 clean, 1 found, 3 a file
# it can't check (unreadable, not a regular file, over 16 MB, not JSON) or no catalog.
monoagentcli --json workflow check-keys <file.json…|->
# Signed out, from a source checkout: the same check, writing nothing under HOME.
go run ./scripts/checkkeys [--json] <file.json…|->

# Draft a workflow from a description: an agent turn writes it, validate's
# errors go back to it until it passes, and it is saved inactive.
monoagentcli --profile work workflow generate "<description>" [--runtime <rt>|auto] [--no-save] [--json]

# Run controls:
monoagentcli --profile work workflow run <id> --dry-run    # validate + print execution plan, no run
monoagentcli --profile work workflow run <id> --no-wait    # print execution id, exit 0
monoagentcli --profile work workflow run <id> --timeout 30m
monoagentcli --profile work --json workflow run <id>       # execution record + per-node output items
```

Typical agent loop: `workflow search --json` → inspect template with
`workflow templates show <id>` (`templates list` and `show` need no `--profile`; `templates run` and `use` do) → `workflow run --dry-run` → real run with
`--json` → read per-node outputs. To build one: `node schema` → write the
JSON → `workflow validate --json` → `node run` single nodes → `workflow save`
→ dry-run → run (the `monoagent-build` skill walks through it).

### At a glance: `summary`

`monoagentcli --profile work --json summary [--section workflows,executions,…]` is one
read-only call that returns counts for:

- workflows
- runs (running/queued, last 24 h, recent 15)
- next scheduled run per `trigger.schedule` node, plus `daemon_running`. `source` says where the time comes from: `daemon` means the running daemon's own scheduler, as published in its heartbeat; `computed` means it was worked out from the cron spec
- things waiting for a person: workflow HIL, leads to review, drafts, suggested person links
- people
- captures, documents and messages (7 days)
- applications by status
- automation packages and selector health
- recordings
- Jev usage (24 h, from the local usage table)
- logins: active, expiring within 72 h, expired
- vault counts (counts only, never secret names or values)
- the profile's task board: inbox, ready, in progress, review, stale claims and the next task (`--section tasks`; not in `--all-profiles`, since a board is one profile's)
- daemon, extension bridge and org-serve state

It is local-only: it never calls Jev, monomind or the network (apart from a
loopback probe of the extension bridge), so it is safe to poll. The desktop
dashboard polls it. A failing section reports `"error"` inside itself, and the
command still exits 0. For orgs, use `monoagentcli --profile work org summary [--fast]`. For
the full run list, use `monoagentcli --profile work --json workflow executions --all --limit N`.

> **Importing a workflow is equivalent to executing code.** Workflows can
> run shell commands (`system.execute_command`), inline JavaScript
> (`core.code`), and template expressions against local files. Only import
> workflows from sources you trust.

### Updating

- `monoagentcli update` replaces this binary with the latest release.
- After a successful `update` or `update --app`, a daemon registered for auto-start
  that runs a different version is restarted through the service manager, in the
  update's own process (the new binary's gated `daemon restart` could refuse); an
  update that finds the binary already current does the same. Nothing is restarted
  while a workflow execution is in flight: an update never interrupts a run.
  `update --app --json` carries an optional `daemon` object (`action`: `restarted`,
  `busy`, `settings`, `unknown`, `not_registered`, `not_managed` or `failed`;
  `running_version`, `in_flight`, `via`, `message`), and the message is also one
  progress line. When it does not restart, it says why and leaves that to
  `daemon restart`, and the `services.daemon` row of `doctor` warns about the
  version mismatch until then. The first update to a release that restarts daemons
  is made by the previous binary, which cannot restart anything: the same row flags
  the old daemon until the next `update`, a restart or a reboot.
- `update --check [--current <v>]` only reports whether a newer release exists.
- `update --app <exe> [--current <v>]` updates the desktop app at that path. On Linux it also updates the `monoagentcli` bundled next to the app.
- Every download must match the release's signed `manifest.json` (Ed25519 signature by a key pinned in `internal/release/keys.go`, then the asset's size and SHA-256), or nothing is installed. While no key is pinned and `release.AllowLegacyGitHubUpdates` is true, the GitHub release's `SHA256SUMS.txt` is used instead; a manifest that fails a check never falls back. Older releases are refused unless `update --force`. Maintainers: `release keygen` stores the private key in the OS keychain and prints the line to pin; `release verify <manifest> <sig> [--pubkey]` checks a signature.
- With `--json`, progress is NDJSON on stderr and the result goes to stdout.

### Desktop control (macOS)

`monoagentcli desktop status|apps|request|see|act|replay|stop|resume|doctor|setup` (and `desktop vm ...` for a disposable Linux VM, `docs/desktop-vm.md`) and
the `desktop_*` MCP tools drive native apps through a separate helper app. Only
for what the browser and other tools technically cannot do, never around a
refusal. `monoagentcli ref desktop` is the reference;
`docs/desktop-control.md` has install and limits.

`doomsday run|start --desktop` gives an open-ended run full desktop control: one
dialog with a typed phrase (the helper's, so only a person completes it), held
in helper memory, bound to that run (`desktop lend|reclaim`, `desktop_lend`,
`desktop_reclaim` for the boss). See `docs/desktop-control.md`.

### What the desktop app calls

The desktop app does everything through these commands; they are equally usable from scripts. All support `--json`: snake_case keys, `[]` for empty lists, exit 2 for not found and exit 3 for invalid input.

- **People:**
  - `people list [--platform P] [--search Q] [--limit N] [--offset M]` and `people count [--platform] [--search]`
  - `people import [--file] F [--platform P] [--format json|csv] [--match-on email|phone|external_id] [--dry-run]`: JSON array or CSV of people and contacts (no platform means `GENERIC`, keyed on external_id/email/phone/website); emails, phones and custom fields merge on update; prints created/merged/skipped and why each row was skipped (`--json` for JSON). An agent's import that would lift a suppression or change a withdrawn consent is refused; the user's keeps them, imports the rest of the row and lists it under `kept_rows`. No import, sync, node, tool or API write changes them: only `people unsuppress` and `people consent --set` do. `people export [--format csv|json] [--file F] [--filter k=v] [--include-suppressed]` writes the same fields (CSV: `custom.<key>` columns, `;`-joined lists) and leaves out suppressed and consent-withdrawn contacts by default. Schema: `people import --help` and `ref commands`.
  - `people get <id>` (with `headline`, `location`, `about` (the profile's bio; `introduction` is the outreach draft), `experience`/`education` arrays, and a `profile_details` object of platform extras — links, pronouns, likes, join date, verification type, pinned post… — once a profile read filled them) and `people interactions <id>`
  - `people posts list <person>`, `people posts get <post>` and `people posts comments <post>`
  - `people tag list [--person]`, `people tag map -- <ids…>` and `people tag add|color|remove`
  - `people status set|get|history`
  - `people suppress <id>...`, `people unsuppress <id>...` and `people consent <id>... --set unknown|granted|withdrawn [--at RFC3339]` (consent_at is now when --at is omitted). A person who is suppressed or whose consent is withdrawn is never contacted: the send guard (`internal/hilsend`, `internal/donotcontact`) refuses every send that reaches them (every to/cc/bcc address, a reply or draft by its synced message, a phone, a handle), browser send nodes skip their targets (`skipped_recipients` in the output), and `people messages compose|reply|send-draft` and `people review approve --send|--send-plan` refuse them; unknown consent does not block. `unsuppress` and `consent --set granted|unknown` are operator-only; suppressing and withdrawing are open to agents.
  - `people messages list|all [--unread]|add|compose|drafts|send-draft|reject-draft|read|unread`. Every message JSON has `status` and, for an outbound message waiting behind an approval, `hil_ref` (the `hil` id); `list`/`all` take `--status`. An approval item (a `core.human_in_loop` in front of a send/post node, or an agent send) gets its Communications row (`direction` outbound, `external_id` `hil:<id>`) when it is queued, and the same row moves `pending_approval` → `approved` → `sending` → `sent`, or ends `rejected`/`failed`/`expired` (`internal/commsync`; the one writer is `commsync.SetStatus`, which refuses illegal moves). The recipient is saved in People first (`people.kind` `person`|`company`); a post with no recipient links to your own account on that platform (`profile_details.own_account`).
- **Social lists:** `list ls`.
- **Media vault** (images, audio and video; `image` is the command's old name and still works): `media list|search|get|data|add|label|delete|stats|export`, scoped to the profile named by `--profile`. Every item's JSON has a `kind` (`image`, `audio` or `video`, from the file extension; empty for a PDF or text file saved from the extension). Ids stay `img-NNN` for every kind, and workflows refer to them as `@img-NNN`. `media data` returns a data URL (meant for images). `media sync` scans the profile folder and reconciles discovered images; audio and video found there are tracked only after `media scan on` (per profile, **off by default**, operator-only to change; it also gates automatic registration of audio/video a workflow node outputs; `media scan off` drops the discovered entries, never the files; `media add` and extension saves are not affected). `media delete` keeps files that live in the profile folder and hides them from later syncs; `media unignore <path>` or `media add <path>` brings one back. Workflow nodes: `image.vault_save` and `image.vault_get` (names kept) take any media file, and a node that outputs an image path in `file_path`/`image_path` is registered automatically (audio and video only with `media scan on`). MCP: `vault_item_list` returns each item's `kind`. The browser extension can save MP3, WAV, Ogg, M4A, MP4 and WebM (up to 20 MiB) like images and PDFs.
- **Workflows:**
  - `workflow save` creates or replaces a workflow from the editor's document on stdin.
  - `workflow execution <id>` shows run detail with redacted items; a WAITING run
    lists its resume or reply URLs (`waiting_for` in --json). `--node`,
    `--failed`, `--no-items` narrow it; an item over 4KB shows its keys and head
    (agents' MCP and HTTP views: keys only),
    and `--node <node> --item <n> [--offset --limit --field]` reads it whole
    (MCP `workflow_output`), masked the same way.
  - `workflow cancel <execution-id>` stops the recorded process (never the daemon), marks the run cancelled and rejects its pending HIL items. It leaves a finished run alone.
  - `workflow retry <execution-id> [--json] [--timeout]` runs a finished execution again with its trigger data (a new execution, current workflow version) and waits like `workflow run`. A queued, running or waiting execution, or one an org started, is refused (exit 3).
  - `workflow evaluate <id> [--dataset <table>] [--timeout] [--json]` runs an n8n-style evaluation: one execution per row of the dataset its `trigger.evaluation` node names (a data table or a Google Sheet), where `core.evaluation` nodes record each case's inputs, outputs (written back into the row) and metrics; the run keeps each metric's mean. A run that cannot start (no evaluation trigger, no setMetrics node, no rows) is stored with its error code and exits 1. `workflow evaluations <id> [--run <run-id>]` lists past runs or shows one with its cases. A manual run never fires `trigger.evaluation`.
  - `workflow delete <id> --yes` refuses a workflow that an org uses; `--force` also revokes its grants.
  - `workflow get`, `workflow export` and `workflow delete` are profile-scoped.
- **Sessions and connections:**
  - `login test <id>` and `login delete <id>` (delete also removes the vault entry).
  - `connect list|test|remove|refresh` are profile-scoped.
  - `connect save <platform> --method M --stdin-json`: field values arrive on stdin.
  - `connect get-oauth-client <platform> [--reveal]` and `connect set-oauth-client <platform> --client-id X [--client-secret-stdin]`. Secrets travel on stdin and are only printed with `--reveal`. `--reveal` is the user's own: an agent, the chat or a workflow is refused (exit 3).
  - `connect for-node <node-type>` and `connect oauth <platform>` (progress is NDJSON on stderr).
  - `connect resources <credential-id> --platform P --type T [--query Q]` lists a connection's spreadsheets, folders, labels or channels for the node editor's picker.
- **Profiles:**
  - `profile list|get|create [--root-dir] [--icon]`
  - `profile folder <id>`, `profile move [--check] <id> <dir>` (moves images and documents) and `profile projects`
  - `profile documents list|get|capture|index|rm`, and `profile documents sync`, which scans the profile folder and reconciles documents
  - `profile search-knowledge "<query>" [--limit N] [--tag T] [--source documents|captures]` ranks passages, each with its document id; `profile search-memory "<query>"` searches the knowledge graph (people, messages, media, run outcomes)
  - `profile documents capture <id> --part readable|summary|transcript|meta|screenshot [--offset N] [--limit N]` reads one section of a capture (characters; `next_offset` says where the rest starts), without the inlined screenshot
  - Browser captures saved into a profile are indexed automatically by the extension bridge (the daemon's or `extension serve`) within seconds, into that profile's own monomind store (scope `profile:<id>`), and the row records Indexed or the error. `profile documents index --all [--all-profiles]` is the backfill: every capture that is not indexed, has changed, or failed before; `--documents` adds the other documents (uploads, saved and discovered files). The `save_document` tool indexes what it saves. "Ask your brain" in the extension and chat knowledge search read the same store, so a capture is searchable only from its own profile.
- **Chat:**
  - `chat history list|show|create|turns|turn|events|delete|finish|refused|reconcile`, scoped to the profile named by `--profile` (`reconcile` sweeps every profile).
  - `chat history create --runtime R [--model M] [--workflow W] [--mode coder --cwd DIR|--coder-root|--new-workspace]` makes a conversation (coder mode: see "Coder mode" below), `chat history turns <conv> [--cursor] [--limit]` pages its turns, and `chat history events <conv> <turn> [--after-seq N] [--limit N]` returns the events with the turn's status; `--follow [--wait 1s]` instead writes each event as one JSON line (and `{}` heartbeats) until the turn ends, checking the sign-in before every read.
  - `chat --conversation <conv> --turn <id> [--instance <app-id>] [--tools monoagent[,runs]] -- <message>` runs one turn and journals it itself. It takes the runtime, model and session from the conversation. Stdout is an admission line, then each committed event as NDJSON. A repeated turn id never runs twice. `--prompt-stdin` (instead of `-- <message>`) reads the prompt from stdin. `--tools monoagent:read` is a mode of its own, never combined with `runs`, `--canvas` or other members: only `list_workflows`, `get_workflow`, `list_node_types`, `propose_task` (writes nothing: the side panel shows the proposed task as a card, and only the person's click sends it, as `task.add` kind `chat`) `propose_recording` (starts nothing: the card starts the side panel's recorder only on the person's click, and the automation is saved only by the Record section's Save) and `propose_vault_save` (saves nothing: it names an item on the page or the selection, and the side panel fetches it and sends `vault.save` only on the person's click, if it is on the page they are on), no Bash, and the turn counts as carrying untrusted web-page text. It is the only mode the browser extension's side-panel chat (`chat.send`, `chat.stop`, `chat.events` over the extension bridge) starts, with the message on stdin; see SECURITY.md, "The extension's side-panel chat".
  - `chat history delete` refuses a conversation with an active turn (exit 3). Otherwise it first stops the processes the conversation's turns left running (the same rule as lowering the access, see SECURITY.md: the process is pinned (a pidfd on Linux; none, or Windows: not stopped), carries the marker of the turn's own process tree that the host read from the runtime when the turn started, and still is the recorded one; a record whose pid now belongs to another process, shown by the start time recorded with it, is stale and is dropped, nothing signalled; anything else is a survivor) and lists them under `stopped`; one it cannot stop keeps the conversation: nothing is deleted, `survivors` lists it, exit 5 (`survivors_remain`). Deleting a conversation that leads a mission session that is still open (draft, running or paused), or whose turns left processes running (the delete stops them), is the operator's (exit 3, `operator_only` for an agent, checked before the first signal, so nothing is stopped); the operator's delete stops that session and those processes with it. `--abandon-processes --confirm "leave them running"` deletes the conversation without stopping those processes (exit 5 otherwise, when one cannot be stopped): nothing is signalled and what is left running is listed under `abandoned`; it is the operator's alone (exit 3, `operator_only` for an agent, the chat or a workflow), and without the words nothing is deleted and `would_abandon` lists what would be left. It also removes the host's log and prompt file of each of the conversation's turns and the copies of attached files the host made in the conversation's folder (`.monoagent/attachments`). The delete only lists them (from the database, plus the identity of each turn's log read just before its transaction) as a signed row in `configs` (`file-cleanup/<profile>/<conversation>/<nonce>`, a reserved config family) in its own transaction; the files go after the commit (`chat history reconcile`, which the app runs at startup, finishes the job if the process died in between), each moved to a unique name inside a pinned folder and checked there before it is unlinked. A file goes only while it still is the recorded one (device and inode; copies made before that was recorded, logs and copies on Windows, stay). `chat history finish <conv> <turn> --status S` records the end of a turn whose process was killed; it does nothing if the turn already finished. `chat history refused <conv> --reason R [--code C]` (the operator's: exit 3, `operator_only` for an agent; the reason is cleaned and cut to 500 characters, the code must be one of agent_not_setup, auth, quota, rate-limited, missing-binary, budget, timeout; the newest 20 kept per conversation; it does not count as a turn for a boss's first turn) records a turn that never began (the host refused it) as a failed system turn that carries the reason, so a reopened conversation and `chat history turns` show what failed. `chat history reconcile --except-owner <app-id>` marks turns left active as interrupted, at app startup.
  - `chat history transcript <history-id>` reads the legacy transcript that plain `chat --history-id` still writes.
- **monoes.me library:** `library status [--offline]|login|logout|list|show|install|publish|update|installed` (see [monoes.me library](#monoesme-library)). All reads need the monoes.me sign-in: without one they exit 4 with `"login_required": true`. `library login|logout|status` are aliases of `account login|logout|status`. `library login` streams `{"kind":"url","url"}` on stderr with `--json` and waits for the browser; the app kills it to cancel.
- **Updates:** `update --check [--current <version>]` reports a newer release without downloading; `update --app <exe>` updates the desktop app, verified against SHA256SUMS.
- **Editor and orgs:** `node palette` gives the editor's node catalog. `org reconcile-doc <name>` returns the reconciled org document from stdin without saving it.
- **Org bubbles (chat with a running org's boss):**
  - `org chat send <org> -- <text>` messages the boss as `human:operator` (live, or queued for the org's next start).
  - `org chat history <org> [--run R] [--limit N]` is the boss thread, built from the bus log and the org's questions, approvals and gates. It holds your messages, the boss's replies (its `chat` events), questions, approvals and gates (each `pending` or with its `resolution`), role-to-role messages as `team` rows, and the org starting and stopping. It also returns the roles (for the stage) and the org's status. A part that can't be read is listed in `warnings`.
  - `org pending` lists what every org of the folder still waits on a person for (`items` with `org`, `kind`, `ref`, `role`, `text`; approvals add `request_id`, `input`, and for a shell call `command`, `command_truncated`, `cwd`; unreadable lists are in `errors`). The app's Human in Loop page renders it. `org pending --all` (operator only, like `hil pending --all`; refused with `--profile` or `--project`) lists the same of every profile, each org read in its profile's own folder, items and errors carrying `profile_id` and `profile_name` (a profile that cannot be read is an error with an empty `org`); it reads 4 orgs at once, 15 s per org and 45 s in all. The page's read-only All profiles view shows it beside `hil pending --all`.
  - `org chat answer <org> <questionId> -- <answer>` and `org chat approve|deny <org> <gate-id|request-id|role:action> [-- note]` are idempotent. An item already resolved returns `"already": true` with how it ended, and nothing is sent. While the org is not running they refuse with exit 3 and send nothing, so the item stays pending. An approval is approved only by its request id (the `ref` and `request_id` of `org chat history`): by `role:action`, which `deny` still takes, or when monomind recorded no request id, `approve` refuses (exit 3) and sends nothing, since it would release calls nobody was shown. `org chat history` approvals carry `request_id`, `input` (every argument, as monomind recorded it) and for a shell call `command`, `command_truncated` and `cwd`.
  - `org chat dismiss <org> <questionId> [--reason <text>]` closes a question without answering it (monomind 2.22+; a blocking question stops holding the org back). Same idempotency as `answer`, but it also works on a stopped org: monomind records the dismissal and queues a note for the asking role, so a question left over from the last run can be cleared without starting the org. `org chat history` marks questions `blocking` and, for a `crashed` run (monomind 2.21+: a dead `running` record), returns the cause in `status_error`.
  - `org stop|pause|resume <org>` are the bubble's controls.
- **`/v1` and `monomind agent serve`:** with a monomind that has the `agent-serve` capability, `/v1` keeps up to two booted, unused `agent serve` processes and runs each claude turn on one of them, which then exits (one process, one turn); every other turn, and the first after a quiet spell, is an `agent exec`. `MONOAGENT_API_AGENT_SERVE=off` keeps every turn on exec. `docs/plans/2026-12-16-api-agent-serve.md`.
- **OpenAI-compatible API:** `api status`, `api models [--for loopback|network] [--confinement C] [--context-confinement C] [--auto-confinement C]` and `api key list|create --name N [--context]|update <id> --context|--no-context|update <id> --name=N|revoke <id> --yes`, for Settings › "OpenAI-compatible API" (`wails-app/app_api.go`), and `api config show|set|unset` (with `--dry-run` and `--yes`) and `daemon restart` for its Server settings (`wails-app/app_api_config.go`). The app shows every listener `api status` lists that serves `/v1`, and asks `api models` for the policy that `api status` reports for the first one that answers `/v1` (the first listed when none does). `api key create --json` is the one call that returns a key (`"key"`): the app shows it once and drops it when the dialog closes. The settings calls pass the keys of the ten settings, a text for each attached to its flag, and the paths of the two TLS files, never their contents. A failed call keeps its exit class in the text the app receives (`not_found: …` for exit 2, `invalid_input: …` for exit 3).

## Vault agent access

The operator selects a level per profile in the Vault page or CLI:

```bash
monoagentcli --profile work --json secret agent-access
monoagentcli --profile work secret agent-access strict
monoagentcli --profile work secret agent-access use --yes
monoagentcli --profile work secret agent-access reveal --yes
```

- **Strict** is the default: no additional agent permission to use or read passwords.
  Explicitly operator-approved workflows retain their existing access.
- **Use without revealing** permits literal `@secret:` references through supported
  tools and workflows, including standalone node runs. Direct plaintext retrieval
  stays refused. Output masking is best-effort, so this trusts the agent with use.
- **Reveal** additionally permits `secret reveal <name> --reveal` and
  `node run vault.secret_get` / MCP `node_run` to return plaintext. Internal API
  bearer and agent-token entries remain excluded from plaintext agent retrieval.
  A process inside a coder session's turn (markers cleared or not), one holding an
  agent token, and one that cannot be placed get this agent path, not the operator's:
  `secret reveal` and `node run vault.secret_get` print plaintext to them only under
  Reveal, audited (`internal/cli/opgate`).

Agents may inspect the level but cannot change it or clear its audit. Existing
`on` / `off` commands remain aliases for scoped Use / Strict; existing grants
migrate to Use. `--secret`, `--expires`, and Use's `--host` constraints still apply;
Reveal requires any-host access because plaintext cannot be bound to a destination.
Grants made before host binding read as `--any-host`; `secret agent-access` shows `host_binding`.
`httpapi-token` and `agent-token-*` can never be named in a grant or read by an agent (`secrets.AgentCannotRead`).
Every agent read under a grant is audited by name, never value (`secret agent-access
audit`). Policy changes take effect on subsequent reads, including active runs;
previously retrieved values cannot be recalled. Encryption on disk is unchanged.

**A granted secret is authentication, never content.** Host binding says where a
granted secret may go, not what it is used as. Under agent access:

- A node that publishes to a third party (messages, vendor APIs, databases, AI
  providers, model-backed nodes, responses; a node declares
  `PublishesToThirdParty() false` to say it does not, and an undeclared one
  publishes) is refused once the run has read any secret, `--any-host`
  included. A child run's reads taint its parent when the parent has consumed
  every child, at any depth up to the sub-workflow limit of 32, a failed child
  included. A plaintext read (`vault.secret_get` at Reveal) taints like a
  reference, but the revealed value itself is not tracked, so a body holding it
  is stopped by the publishing rule only.
- A secret may reach `http.request`, `http.graphql` or `mcp.call` only as
  authentication, never in a body, a query string (except an api key's value) or
  tool arguments. Requests to this machine are exempt, and a proxy on this
  machine counts as this machine; a proxy that is not makes the exemption void.
  A 307/308 redirect is checked again with its body, and every redirect hop's
  address is checked; a 301/302/303 that turns a POST into a GET sends no body
  and is not refused for it.
- The taint is per run, so a local store would carry a value to another run: the
  nodes that write one (a data table, files, binary data, chat memory, application,
  document and publication records, the vault: `WritesLocalStore()`) refuse a value the run
  has read.
- To graduate such a workflow, approve it.

Known limits:

- `browser.jev`, `{{secret:}}` in automations, MCP headers and env, and per-item
  database overlays resolve inside the node, so the node that reads is not
  refused by its own read (later nodes are).
- The value scan (a request body, a store write) finds the forms masking tracks:
  the value, base64 (four variants, aligned at the start), URL and JSON escapes,
  `-`/`_` swaps, hex, upper and lower case. An unaligned base64, a `data.jwt`
  token whose claims embed it, or a value split across columns or chunks passes.
  A store write also scans the outputs of earlier nodes when a field holds an
  expression, so a read followed by any such write is refused (a short secret
  inside a longer number, a timestamp say, is a false positive: the message names
  the node, the field and the secret).
- A secret in a URL's path, fragment or user info is bound to the grant's hosts
  but not refused as content; only the body and the query string are.
- The child taint reads the audit: if you clear the audit between a child's
  read and its parent's consume, the taint is lost. That lookup (`execution_id IN
  (...)`) has no index and runs once per consume.
- The write scan is linear and not streaming: a 50 MB row costs about 70 ms and
  150 MB of memory under agent access. Outside it nothing is copied.
- Secret text rendered into an image's pixels is invisible to the scan
  (`image.edit`'s text operation is scanned by its configuration only); once a
  person approves it, `core.code` runs freely; `core.wait` with a resume form or
  webhook shows its page text to whoever holds the resume URL; `core.form` and
  the response nodes are publishing, so a tainted run does not reach them.
- `core.remove_duplicates` keeps the value it de-duplicates on as a number in
  its static data (a numeric secret stored as a number); copies of a run's data
  in the executions table are masked for tracked forms only.
- A refusal arrives in the middle of a run, after earlier side effects. A short
  secret (6 characters is the minimum tracked) inside a longer number, or an
  upstream service that echoes the credential in an error body or a next-page
  link, causes real false positives; the way out is the person approving the
  workflow. The trigger's data is scanned with the node's input.
- A store another process fills, and image pixels, is not scanned; the
  store-writing nodes are found by reading the packages' source
  (`internal/noderegistry`), which is a heuristic.

Held sends (`hil`): a send held for approval stores `[[held-secret:NAME:tag]]`
where the run read a granted secret, never the value; `hil show` prints
`<NAME secret, held>`, JSON keeps the token. Approval re-checks the grant and
audits the read; if it refuses (grant off or narrower, a literal `@secret:` in
the text) the card stays pending: reject it and have the agent prepare it
again, or edit the reference out. Never type `@secret:` into a held send. Old rows are scrubbed only when older
than the cutoff (`hilscrub.cutoff` + `hilscrub.cutoff.rowid`); a card an older
bundled CLI writes after it keeps its value, and a raw-SQL actor can delete the
cutoff rows (a stated limit, see SECURITY.md).

## Publication history

Publication is a profile's local history of successful posts, comments,
replies, articles, videos, and shared channel publications. Built-in publishing
nodes register automatically from workflows and direct node runs, including
agent-granted workflow execution. Private mail/DMs stay in Communications.

```bash
monoagentcli ref publication
monoagentcli --profile work --json publication list --platform reddit --kind comment
monoagentcli --profile work --json publication get <id>
monoagentcli --profile work --json publication stats
monoagentcli --profile work --json publication register --stdin-json < publication.json
```

**Agents publishing through external tools must register each success.** Include
`platform`, `kind`, the exact `title`/`body`, `media` references if applicable,
returned `url`/`remote_id`, and available `agent_id`, `org_id`, `role_id`. Use an
`idempotency_key` when retrying registration. Never include credentials. A custom
workflow publisher should use a downstream `publication.register` node. This
records the result; it does not publish. Failed/draft/unsent content is excluded.

MCP exposes `publication_list`, `publication_get`, `publication_stats` read-only,
and `publication_register` behind `--allow-mutations`. Records are profile-scoped;
history starts with feature installation, with no automatic historical fetch.

## monoes.me account

A monoes.me sign-in is required since 2026-10-11 (UTC): the CLI, the
daemon, the desktop app, the HTTP and `/v1` APIs, the MCP server and the extension
bridge refuse to work without a signed-in account. The date is `enforce_from` in
`account status`. `monoagentcli ref account` is this section, offline and always
current, once signed in.

```bash
monoagentcli account login                       # browser sign-in (OAuth 2.1 + PKCE, loopback redirect on 127.0.0.1)
monoagentcli account login --email you@x.com     # headless: emails a code, then asks for it (--send / --code-stdin / --code split the steps; --no-browser prints the URL; --timeout)
monoagentcli account status [--offline] [--json] # refreshes first if due, unless --offline; exit 0 for ok and grace, 4 for locked
monoagentcli account logout                      # revokes the refresh token (best effort), deletes the local sign-in
```

`library login|logout|status` are aliases. One session per OS user, shared by every
profile, in `~/.monoagent/account/`. No credential comes from an environment variable
and there are no unattended machine tokens. An agent that gets exit 4 with
`login_required` asks the user to run `monoagentcli account login`; it never looks
for, pastes or sets a token. `account status --json` prints
`{"v":1,"state","reason","user","plan","issued_at","valid_until","grace_until","enforce_from","enforced"}`;
`valid_until` is the access token's expiry (about an hour), `grace_until` its issue
time plus 24 hours.

**Sign in once per machine; never copy or restore `~/.monoagent/account/` between
machines or from an old backup, and never bake a sign-in into a Docker image.**
monoes.me rotates the refresh token at every refresh and treats one that was already
used as stolen: it ends that sign-in. The refresh token names the folder it was sealed
for (its device and inode, or its path where the disk gives none; a rename or a move on
the same disk keeps it), so a copy of `~/.monoagent/account` is never renewed or
revoked, wherever it is, even restored where the original was: it reports
`keyring_unavailable` and has to sign in on its own. Only a disk image restored block
for block keeps the folder's identity: once presented, such a stale copy signs out the
original and every copy, and each of them then has to sign in again; machines that
signed in on their own keep working. This guards against accidents only: a process
running as the user can seal any folder's name, or unseal the token itself. Signing out of the monoes.me website does not sign
out an install.

**Never copy `~/.monoagent/monoagent.db` into a test HOME either.** Its vault can hold
a library login from an older release, and any copy made by the same OS user can open
it. The CLI sends that login to monoes.me (the first gated command's exchange for the
sign-in, a library read or refresh, `library logout`'s revocation) only from the user's
own install: `HOME` is the OS account's home directory and the database is
`~/.monoagent/monoagent.db` in it. Anywhere else it sends nothing and keeps the login;
the adoption prints `The earlier library login in this database is not adopted as this
machine's sign-in to <host>: <why>. Sign in instead: monoagentcli account login`, and
`library logout` prints `The earlier library login of this profile is neither revoked at
<host> nor removed: <why>.` An OS account the system has no home directory for (on
Linux, one missing from `/etc/passwd`: LDAP, a container's arbitrary uid) is refused the
same way. Every host but a loopback address counts as monoes.me. Setting
`MONOES_BASE_URL` does not protect either: a default build ignores it for the sign-in
and always talks to https://monoes.me (spec D24); only a `-tags devaccount` build
changes the sign-in host. Each exchange prints one line on stderr saying what became of
the login (signed in, no longer valid, answer lost, renewed, kept), never a token.
These checks cover only the two credentials that harm the account when used twice: a
copy of the database still gives every vault credential to any process running as the
user, since the key is in the OS key store. Keep untrusted agents away from it with
another OS user or a container without the key store; a HOME of their own is not enough.

| `state` | Meaning | `reason` |
|---|---|---|
| `ok` | verified and not expired | empty |
| `grace` | verified and expired, within 24 hours of its issue time: work continues | why it was not refreshed: `unreachable`, `server_error`, `keyring_unavailable`, `unconfirmed` (a refresh whose answer never arrived: this machine stopped using its saved sign-in) |
| `locked` | work is refused | `not_logged_in`, `expired` (24 hours without a refresh), `refused` (monoes.me answered `invalid_grant`: the account is blocked, the sign-in was revoked, or an already-used refresh token was presented, as from a copied session). On any lock the daemon cancels the work in flight, `clock_rollback`, `clock_skew`, `key_unknown` (run `update`), `unconfirmed` (the grace of an unconfirmed machine is over: sign in again on it), `invalid` |

Only an `invalid_grant` answer to a refresh is a refusal; every other failure counts
as unreachable, so the 24-hour grace applies. A refresh whose outcome is unknown (the
request went out and the answer never came, was cut short or was a server error, as when
the process is killed mid-refresh) is retried at once for 240 seconds; after that this
machine deletes its refresh token instead of presenting it again, and says `unconfirmed`.
The account and the other machines are not affected, and one `account login` on this
machine ends it. A blocked account is locked at the next refresh, within about an hour.

**Enforcement.** The gate is live: `enforce_from` is `2026-10-11T00:00:00Z` and
`enforced` is `true` from then on, in every release build. The production signing key
is pinned in the binary, so a production machine session is verified locally. A gated
command without a valid sign-in is refused (exit 4, `login_required`).

**What is open** (never needs a sign-in) is the way in and nothing else: the `account`
commands, `library login`, `library logout` and `library status`, `help` (and `--help` on
any command; `monoagentcli` alone prints the help, which says to sign in first),
`version`, and `update`, so that a broken install can be fixed, and `doomsday stop`, so that
an open-ended run can always be stopped (it needs no sign-in and no network, but is still
operator-only; no other `doomsday` verb is open). Every other command is
gated: `ref`, `doctor` (with `doctor fix`), `setup`, `release`, `completion` and
`__complete` (shell Tab completion) included, and local-only ones (`people`, `secret`,
`image`, `profile`, `config`) too.

**Serving commands** start even when locked and refuse their work instead, so a service manager or a container never respawns them in a
loop: `daemon`, `httpapi`, `mcp` (including `--grant`) and `extension serve` (also `bridge serve`).
While locked they run nothing: no schedule, webhook, queue, stream or file trigger is armed, the
org services, the run memory, the capture indexing and the housekeeping loops wait, and a
`--grant` MCP server lists no tools.
`daemon install`, `daemon restart`, `daemon uninstall` and `org serve` are gated.

**A refusal** does nothing else (no first-run writes, no database open) and exits 4.
The first line on stderr is `Log in to monoes.me first: monoagentcli account login`;
with `--json` anywhere in the arguments stdout also gets
`{"error":"…","code":"auth_or_connection","login_required":true,"account":{"state","reason"}}`.
In grace the command runs and prints one stderr line, `monoes.me is unreachable; this
login works offline until <time>`. Branch on exit 4 and `login_required`, not on the
text. A running process checks again, and a serving command started while locked
answers the same way: the HTTP API and `/v1` answer 401 `login_required` (`GET
/health` stays open and reports the account state), the webhook server 503, the
extension bridge `account_locked`, MCP a tool error. A refused workflow run is
recorded FAILED with an error starting `login_required:`; paused and queued runs
wait. A locked daemon stays up, logs the command to run, starts nothing new, stops
its org services and resumes by itself when a sign-in appears.

### Headless and Docker

Sign in once with `account login --email`; the sign-in lives in
`~/.monoagent/account/` of the OS user that runs the daemon (another user's daemon
does not see it; in Docker the image's `HOME=/data` puts it on the volume). The
refresh token is sealed under the vault's key store: the OS keychain or, where
there is none (a container, a server), the file keyring, enabled with
`MONOAGENT_ALLOW_FILE_KEYRING=1`. Its passphrase comes from
`MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE`, `~/.monoagent/keyring-passphrase`, stdin or
the terminal, in that order (see [Secrets](#secrets)). A daemon has no terminal, so it
needs the passphrase in a file; without one it cannot read the refresh token back,
`account status` shows `grace` with the reason `keyring_unavailable`, and the daemon
stops doing work 24 hours after its last refresh. Make the file **before** the first
sign-in, because `secret keyring set-passphrase` is a gated command:

```bash
# Docker: docker-compose.yml sets both variables; the passphrase file is /data/.monoagent/keyring-passphrase
docker compose up -d --build
docker compose exec -T monoagent sh -c 'umask 077; mkdir -p /data/.monoagent; cat > /data/.monoagent/keyring-passphrase' < /path/to/private-passphrase-file
docker compose exec monoagent monoagentcli account login --email you@example.com
docker compose exec monoagent monoagentcli account status --offline --json
# A server: make the passphrase file as in SECURITY.md ("File-based keyring fallback"), then
MONOAGENT_ALLOW_FILE_KEYRING=1 MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE=~/.config/monoagent-keyring-pass monoagentcli account login --email you@example.com
```

The daemon is a serving command: started with no sign-in it stays up, logs the command
to run and refuses work, so `docker compose up` before
signing in is safe; sign in afterwards and it resumes within seconds. A healthy
container is not a signed-in one (the image's health check runs `version`, which is
always open): `docker exec monoagent monoagentcli account status --offline`; `doctor`
has a row for it (`core.monoes_account`, fix `account login`).

Keep the sign-in in the volume only: never bake one into an image or restore a copy of
another machine's (the warning above). In a file keyring, `secret keyring status` lists
the account's key as `monoes..account` once an explicit `account login` has created it.

## monoes.me library

monoes.me keeps workflows, orgs and web automations: **official** ones
published by monoes (the web automations the app used to ship, the workflow
templates, starter orgs), **public** ones from the community, and each
user's **private** ones. The `library` commands log in, browse, install and
publish; the desktop app calls the same commands. **Everything but
`status`, `login`, `logout` and `installed` needs a login**, official items
included: monoes.me answers 401 to anonymous reads.

```bash
monoagentcli library login                        # browser sign-in (OAuth 2.1 + PKCE, loopback redirect on 127.0.0.1)
monoagentcli library login --email you@x.com      # headless: emails a code, then asks for it (--send / --code split the steps)
monoagentcli library status [--offline]           # logged in? as whom
monoagentcli --profile work library list --kind automation       # official + public; --scope official|mine, --search, --tag, --page, --per-page
monoagentcli --profile work library show automation/instagram    # one item (id or <kind>/<slug>)
monoagentcli --profile work library install automation instagram # download, verify sha256, install
monoagentcli --profile work library install org research-team --rename research-2
monoagentcli --profile work library publish workflow <id> [--public] [--name --description --tags --version]
monoagentcli --profile work library update [<id>] [--dry-run]    # newer versions of what came from the library
monoagentcli --profile work library installed                    # what this profile installed from it
monoagentcli --profile work library logout
```

- Login required: `list`, `show`, `install`, `update` and `publish`
  without a sign-in exit 4 with `Log in to monoes.me first: monoagentcli
  library login` before any network call (`--json`: `{"error", "code":
  "auth_or_connection", "login_required": true}`). A 401 on a call
  refreshes the token once and retries; a 401 after that gives the same
  message. `installed` only reads local records. The app's library dialog
  shows a login gate until `library status` says logged in, and returns to
  it on `login_required`.
- Host: `https://monoes.me`. The login is the machine-wide
  [monoes.me account](#monoesme-account) session, shared by every profile and
  refreshed automatically; `logout` revokes and forgets it (and this
  profile's older `monoes-library` vault entry, if one remains).
  `MONOES_BASE_URL` still redirects the library's requests, but the session is
  sent only to monoes.me; signing in to another host needs a `-tags devaccount`
  build.
- `install` checks the download against the `X-Content-SHA256` header and
  the item's sha256 (a mismatch installs nothing, exit 3), then hands it
  over:
  - **automation** → the package installer, pinned to that hash, with
    source `monoes`. Official items (visibility `official`, owner
    `monoes`) get the trust tier the built-ins had (scripts allowed, no
    live-run confirmation, bare-name vault fallback); everything else is
    `imported`. Replacing a more trusted or your own package needs
    `--replace` (or `--yes`).
  - **workflow** → `workflow import` into the profile named by `--profile` (bundled
    automations install with `--yes`); reinstalling replaces the earlier
    import in place. `missing_automations` lists packages it needs.
  - **org** → the profile's org folder, stopped. A name in use
    needs `--rename <name>` or `--yes` (replace).
- Provenance (`{source:"monoes", item_id, version, sha256}`) is recorded in
  the automation index and in `~/.monoagent/library/installed.json`
  (workflows and orgs, per profile). Built-ins an older release installed
  are matched to the official item with the same id, so `library update`
  covers them.
- `publish` packs the automation (`.mpkg`), exports the workflow (bundling
  the automations it uses except built-in/official ones; `--no-bundle` for
  none) or the org JSON, and uploads it private unless `--public`.
  Publishing something you published before uploads a new version of your
  item (`--new` for a separate item); an automation's version is its
  manifest's and must grow.
- Exit codes: 2 not found (or a private item you can't see), 3 rejected
  (bad input, sha256 mismatch, name collision, 409/413), 4 login or
  connection (not logged in, 401 after a refresh, 403/429, unreachable,
  login timeout).
- Official artifacts are built from the repo with `make library-official`
  (packages under `automations/`, workflow templates, `orgtemplates/`).

## MCP server

Run `monoagentcli mcp` to expose workflows, people, messages, tasks, vault items, and browser tools over stdio MCP.
Full reference (tool list, schemas, redaction, and operator-only rules): [docs/agents/mcp-server.md](docs/agents/mcp-server.md).

## HTTP API

Run `monoagentcli httpapi` (or `monoagentcli ref api`) for the local HTTP API, Bearer-token auth, redaction, and the OpenAI-compatible `/v1` endpoints.
Full reference (routes, status codes, scopes, and streaming): [docs/agents/http-api.md](docs/agents/http-api.md).

## Task board

Each profile has a personal kanban board (`monoagentcli --profile <p> task ...` / `monoagentcli ref tasks`) with columns, claim locks, sessions, and agent handoff rules.
Full reference (columns, permissions, agent loop, JSON shapes, and error codes): [docs/agents/task-board.md](docs/agents/task-board.md).

## Assistant chat & tools

Assistant and persistent coder sessions (`monoagentcli --profile <p> coder ...`), missions, session trees, and tool boundaries.
Default pursuit cost bounds: about $15/hr per mission, about $30/hr host-wide, about $6.50 until away-stop on a $20 budget, about $22.50 on a $100 budget. Full reference: [docs/agents/assistant-chat.md](docs/agents/assistant-chat.md).

## How AI works in mono-agent

Every AI feature runs through the **monomind runner** (`monomind agent
exec`) on an agent CLI already installed and logged in on this machine.
That covers `monoagentcli chat` and the desktop assistant, the `agent.ask`
workflow node, the AI mode of `ai.extract_page`, capture summaries, and
orgs (`org.*` nodes, `org` commands, the `model` decider). mono-agent stores
**no API keys for text AI** and has no in-app AI provider: the runtime's own
login (and its bill) is what the turn uses.

- **Runtimes.** monomind decides which agent CLIs it can drive, so the list
  grows with monomind rather than with this binary. `monoagentcli agent scan`
  shows every runtime it knows and whether each is installed (monomind 2.16:
  `claude`, `codex`, `kimicode`, `opencode`, `vercel`, `antigravity`,
  `grok`, `qwen`, `crush`, `copilot`, `pi`, `hermes`, plus `qwen-rpc` and
  `pi-rpc` transports). `monoagentcli agent install <runtime>` installs one
  (see "Health check"), `monoagentcli agent test <runtime>` runs a smoke turn
  that also proves the login works.
- **Kilo Code.** Compatibility preparation is documented in
  [docs/kilo-runtime.md](docs/kilo-runtime.md). Execution requires monomind's
  `kilo` runner ([monomind#601](https://github.com/monoes/monomind/issues/601)).
  Its executable override is `KILO_CLI_BIN`; model and access capabilities
  still come from monomind's scan.
- **Pinned binaries (#301).** monomind, its node and every agent CLI it
  starts by name run from global installs a project can't redirect. A
  version-manager shim (mise, asdf, Volta, nodenv) is resolved once from
  your home directory; proto shims are refused (set `MONOMIND_BIN`). The
  agent CLIs are passed by absolute path (`CODEX_CLI_BIN`, `OPENCODE_BIN`,
  …). In monomind's children, PATH loses its relative entries, anything
  inside the project, and the shims dirs. The managers' global tool dirs
  (`mise bin-paths`, `asdf current`/`asdf where`, `nodenv prefix`) go after
  the system dirs instead. So agent sessions and org roles get your
  **global** tool versions, not the project's `.tool-versions`/`mise.toml`
  ones: use `mise exec -- <cmd>` (or `asdf exec`) for a per-project
  version. When a manager can't list its global tools (Volta, or a failing
  `mise bin-paths`), its shims dir is appended last instead, with a
  one-line notice in the log. Residual risk: a tool found nowhere else is
  then still picked by the project's version files. The agent CLIs are not:
  one that can't be pinned is pointed at a file that never exists
  (`~/.monoagent/unpinned/<name>`), so monomind reports it missing.
- **Validated roster.** `monoagentcli agent validate` sends the one-word test
  turn to every listed model of every installed runtime (`--all`, the
  default, or only `--runtime`/`--model`) and stores what answered: `ok`, `ok_unexpected`,
  `auth`, `quota`, `model_unavailable`, `timeout`, `missing_binary` or `error`,
  with latency and cost. Each test is a real model call, so `--dry-run` prints
  the call count and estimated cost first, and `--stale-only` skips models
  that are already ready. `--json` streams NDJSON progress (`validate.plan`,
  `validate.started`, `validate.result`, `validate.done`). With monomind 2.18.5 or newer
  (capability `agent-test-json`), each test is monomind's own `agent test
  --json`, so statuses match monomind's classification and a runtime that
  reports no cost gets a pricing-table estimate (`cost_estimated`, shown with
  "≈"). `agent test` has no sandbox option, so a
  runtime whose exec turns run sandboxed keeps the sandboxed test turn, like
  an older monomind; mono-agent classifies it. `monomind.SandboxArgs` decides
  that with the runtime's `agent scan` `sandbox_modes`: codex and grok (env
  path, or `--sandbox` on 2.19.0 since they list the mode) go through exec;
  claude, copilot and the other runtimes that list only `full` get no sandbox
  from exec either and use `agent test`. When `agent test` fails fast without
  JSON (the command itself isn't supported) the exec test runs instead; any
  other failure is the result, never a second model call. The plan
  line's `checker` says which one ran. The plan's `est_cost_usd` uses each
  model's stored cost; a model with none yet is priced from a built-in
  table (`internal/agentroster/prices.go`, from monomind's pricing table,
  input at the cache-write rate) and counted in `table_estimated`; a
  runtime's own price covers only its `default` model, and a model the
  table can't price (or a dearer `-pro`/`-max` variant of one it can)
  counts in `unknown_cost`. Auto re-validation's next plan has the same
  `table_estimated`. `sign_in` lists planned runtimes
  whose last test failed to sign in, since a runtime can list more models
  once signed in. An `auth` result carries monomind's `login_hint`, shown by
  `agent validate`, `agent roster` and the GUI.
  `monoagentcli agent roster [--ready-only] --json` reads the stored results
  without calling any model. A model is **ready** when it answered within
  `--max-age` (7 days) on the current runtime version, **stale** when older
  or when the runtime has been updated or its last test was rate-limited
  (`rate_limited`, a transient 429; `stale_reason` says which), and
  **failed** otherwise. A worker's rate limit never demotes a validated
  model; only auth, quota and model-unavailable failures do. `agent roster add <runtime> <model>`
  adds a model id that the runtime doesn't list. Each model's **track
  record** column (`track_record` in JSON) is its score per role
  category from real dynamic-org workers (see "Dynamic org"). The roster is machine-wide,
  not per profile, and the AI agents page shows it with live validation.
- **Agent purposes: which validated models each kind of work may use.**
  `monoagentcli --profile P agent purposes list|set|reset` (`--json`). A purpose
  (`coding`, `debugging`, `research`, `deep-research`, `planning`, `strategy`,
  `review`, `testing`, `security-audit`, `writing`, `data`, `automation`,
  `browsing`, `design`, `triage`, `judging`, `orchestrating`, `translation`) maps
  to the role categories of the dynamic org. `set` replaces one purpose's whole
  setting: `--pair RUNTIME:MODEL` (repeatable, each a roster pair with status ok;
  an unvalidated pair is refused), `--rule any|order|cheapest`, `--effort`,
  `--different-from-author on|off`, `--fallback any|none`, `--budget-share PCT`
  (recorded only). A purpose with nothing chosen (`isDefault`) uses every
  validated model, as before. When one is chosen, a dynamic org's `org_spawn`
  draws the worker's model from it in code. The worker's purpose comes from its
  role's category (every built-in category maps to a default purpose and the
  few it allows); a `purpose` the lead names can only narrow: it must be one the
  category allows (else refused, with the list) and the model must then be in
  both sets. A role whose category maps to nothing (a custom or library role)
  is limited by every purpose that has a set chosen, the intersection of them;
  with nothing in common the spawn fails (closed, on purpose: two disjoint
  restricted purposes make every library-role spawn fail; the error names the
  purposes and says to use a built-in role or reconcile the sets). Only the built-in roles map to a
  purpose: a role from the library, monomind or a file in the chat folder (a
  worker can write one) is held to every chosen set whatever category it
  claims, and a purpose named for it is ignored; the app roles whose work spans
  two purposes (browser operator, security reviewer, task manager) are held to
  both. A veteran (a worker kept from an earlier turn) is rechecked against the
  current sets on every follow-up, and refused when its model is no longer
  allowed (a veteran kept by an older build counts as unmapped); a worker
  staffed earlier in the same turn is rechecked the same way. A stale model
  is never staffed under a chosen set, even with `--fallback any`, and a
  verifier is never a model the review set leaves out. The sets are read again at each spawn
  and at the verifier's model choice, so a change made during a turn applies to
  the next spawn, and a set that can't be read refuses the spawn. A model the
  lead names outside the set, a stale pair, or an unknown purpose id is refused; an empty
  or unavailable set fails the spawn with the reason unless `--fallback any`;
  with `--different-from-author on` a checking worker runs on another model than
  the one that produced the work; with no other validated model the spawn is
  refused (an independence rule is never dropped silently) unless the purpose's
  `--fallback any` allows the author's own model, and then the worker's `why`
  says so. `--rule cheapest` treats a model with no known price as the most
  expensive. `list` is open to agents and prints the
  purposes, each pair's status (`ok`, `stale`, `failed`, `unvalidated`) and the
  roster; it computes status from the stored results without a scan. `set` and
  `reset` are the user's own (exit 3, `operator_only`). The choice lives in the
  profile's `agent_purposes.<profile>.<purpose>` config rows, which are reserved
  (`config set` refuses them); a row that can't be read counts as the default and
  `list` says so on stderr.
- **Automatic re-validation (off by default; it spends money).**
  `monoagentcli agent roster auto-revalidate on|off|status` (#230). When on,
  the daemon re-checks **stale** roster models (never failed or untested
  ones) in the background: one runtime at a time, its oldest stale models
  first, only while no chat turn (`ai_chat_turns` active in the last 2h),
  workflow run (RUNNING with a live pid) or org run (`org serve` heartbeat
  lists one) is active and after a quiet period, never at startup. A run
  in progress re-checks that and the setting every 5s and is cancelled when
  the app gets busy or it is turned off (the run still counts). The roster
  scan runs before the lock is taken, and after "nothing stale" planning
  waits an hour. Limits:
  `on --per-day N` runtimes a day (default 1, max 24), `--max-models N` per
  run (default 3, max 20), `--quiet 15m`. The daily count is persisted in
  `settings` (`agent_roster.auto_revalidate[.state]`) per local day (the
  daemon's time zone) and counts a run before its calls are made; a state
  that can't be read stops runs instead of resetting the count (`status`
  reports `state_error`; `on` resets it). The plan is made again under the
  lock from the cached scan, so models a manual validate just re-checked
  aren't tested twice, and calls cancelled mid-flight still count in the
  day's spend (or as unknown cost). Every validation, manual or automatic, takes
  `~/.monoagent/agent-validate.lock`, so a second `agent validate` fails
  with "another validation is running" instead of overlapping. `status
  --json` has the setting, today's runs and spend, the last run and the next
  run's targets with their estimated cost (the same estimate as `validate
  --dry-run`) and the daily ceiling (`daily_max_usd`: runs × models ×
  the priciest cost seen so far; models with unknown cost not included).
  With `--no-scan`, `next` names no runtime (`next_unchecked`). The roster section of the AI agents page has the toggle,
  which asks first and shows that estimate.
- **Picking a runtime.** `chat` without `--runtime` uses the one runtime with
  a validated model, else the one installed runtime that runs headless, and
  names the candidates when there are several. `agent.ask` takes `"runtime"`;
  `"auto"` picks the cheapest, then fastest, validated model of the roster
  (else the first installed runtime). `workflow generate --runtime auto` picks
  the same way. `ai.extract_page` uses `MONOAGENT_AI_RUNTIME`,
  else the first installed runtime in a fixed order starting with `claude`
  and `codex`. Capture summaries use `MONOAGENT_SUMMARY_RUNTIME` (see
  "Runtime environment variables").
- **Finding monomind.** `MONOMIND_BIN` wins; otherwise `PATH`, then
  `~/.monoagent/monomind-bundle/bin`, `~/.monoagent/npm-global/bin` (where
  an install through the managed Node lands), `~/.npm-global/bin`,
  `~/.local/bin`, nvm installs and the Homebrew prefixes. monomind needs
  Node.js >= 22.12; without one, `monoagentcli nodejs install` provides a
  private copy. Install monomind itself with
  `npm install -g @monoes/monomindcli` or the `monomind.install` doctor fix.
- **Sandbox.** Every agent turn except coder mode asks for
  `monomind.TurnSandboxMode` (`workspace-write`: the turn writes only its
  `--cwd` and the temp dir, reads elsewhere, network on). That covers chat,
  `agent test`, `agent validate`, `agent.ask`, the jev TYPE_TEXT helper,
  capture summaries, recording analysis, application matching, config
  generation and the org `model` decider. `monomind.SandboxArgs` is the one
  place that decides what that means:
  - monomind advertises `agent-exec-sandbox` (monomind#396): `agent exec
    --sandbox workspace-write`, only for a runtime whose `agent scan --json`
    `sandbox_modes` lists the mode (monomind refuses any other mode as
    fatal). On monomind 2.22.0 claude, codex, copilot, grok and dsh list it, so
    their turns are `sandboxed`; antigravity (`restricted`, `full`) and hermes (`full`) do
    not, and run unsandboxed (`unsupported`). Where claude lists no such
    mode it keeps its `scoped` access. Whether a runtime's native tools are
    confined is a separate question, which the OpenAI-compatible API
    answers per runtime (see [HTTP API](#http-api)). With the scan failed,
    no flag is passed and the env path below applies;
  - otherwise, monomind >= 2.11.1 and runtime `codex` or `grok`:
    `--env MONOMIND_GIT_LEVEL=read`. The runner reads that level from the
    turn's env (never the caller's process env) and starts codex with
    `--sandbox workspace-write` plus network, grok with `--sandbox
    workspace`. It also keeps monomind's git guard at read.
  - `claude` without the capability keeps `--access scoped` (status
    `scoped`); copilot, qwen, antigravity and every other runtime run
    unsandboxed until #396 (status `awaiting-monomind`); monomind older
    than 2.11.1 gets nothing (`needs-monomind`). No args means the turn
    runs exactly as before.
  - **Folder.** A turn with a folder keeps it (the profile root for chat
    with monoagent tools, the decider's and validation's own empty
    folders). One without runs in an empty `~/.monoagent/workspaces/<purpose>`
    (`chat`, `agent-ask`, `text-helper`, `summary`, `record-analyze`,
    `matching`, `agent-test`), created only when sandbox args are passed.
    `claude` always keeps its folder: its sessions are keyed by folder.
  - **Temp files.** `monomind.Exec` writes the prompt, system-prompt and tools
    files it hands monomind in `~/.monoagent/tmp` (mode 0700; files of its own
    older than a day are swept), unless the caller gives it a `TempDir`. It
    does not use the system temp directory (but for a home that cannot hold
    that folder), which a workspace-write turn may write: another turn could
    rewrite those files before monomind reads them. monomind's own copies of a
    prompt (hermes, cline and kimicode write one under their temp directory) go
    where the child's `TMPDIR` points: a caller that runs turns for others sets
    `ExecOptions.Env` `TMPDIR`, `TMP` and `TEMP`, as the API gateway does.
    hermes 0.19 puts the whole prompt in its argv, visible to any local user
    through `ps`: do not route private profile data to hermes.
  - **Rule-based modes.** A scan entry's `sandbox_mode_reports` says what each
    mode reports; `approvals: "on"` (copilot `workspace-write`) is the CLI's
    own allow/deny rules, not an OS sandbox, so the OpenAI-compatible API
    classifies that runtime `unconfined`, not `sandboxed`.
  - **Verdict.** `monomind.TurnResult.SandboxStatus` is `sandboxed`,
    `scoped`, `unsupported` (after #396, a runtime that can't honour it),
    `awaiting-monomind`, `needs-monomind` or `off`. Once monomind reports
    `sandbox` / `sandbox_unsupported` on the start event, that report wins.
    Exec adds the verdict to the start event as `sandbox_status`, so `chat`
    stdout carries it. A journaled turn records it as an `agent.sandbox`
    notice (message = the status) and in `turn.finished.sandbox`, and
    `agent.ask` items get `_agent_sandbox`. The app shows it as a badge.
  - **Doctor.** The `monomind.agent_sandbox` row is info either way.
  - **Coder mode** asks for no sandbox; it has its own full-access contract.
  - Every monomind name (flag, modes, capability, env level, start-event
    fields) lives only in `internal/monomind/sandbox.go`.
- **Checking it.** `monoagentcli --profile <id> doctor --group monomind` checks Node.js,
  the binary, the protocol handshake (version floor
  `internal/monomind.MinMonomindVersion`, currently `2.10.0`), capabilities
  and the profile's `monomind init`; `--group runtimes` lists each runtime.
- **Without monomind** every AI surface fails at call time with an install
  hint (`internal/monomind.ErrNotFound`); the rest of `monoagentcli` works.
  This repo does not vendor monomind by design
  (`docs/plans/local-agent-monomind-delegation.md`): knowledge of how to
  drive each agent CLI stays out of the Go binary.
- **Deprecated nodes.** `ai.chat`, `ai.extract`, `ai.classify`,
  `ai.transform`, `ai.agent` and `ai.embed` are kept only so old workflows
  load; running one fails at once with a pointer to `agent.ask` (`ai.choose`
  for classification). `service.openrouter` is a fail-fast stub;
  `service.huggingface` only generates images (`generate_text` fails fast
  with an `agent.ask` hint). `ai.read_page` uses no AI: it fetches and
  cleans a page.
- **Exceptions.** [Jev](#decision-models-jev) makes typed decisions
  (classification, suggestions, the element picker) and never generates
  text. Its provider is TypeSafe (its own `typesafe` key) unless the operator
  adds another decision provider (an OpenAI-compatible server such as Ollama
  on this computer, Anthropic, or a Hugging Face zero-shot classifier), each
  with its own key (only a server on this computer may have none); that is
  not a text-AI provider. Images have two paths:
  `gemini.generate_image` drives gemini.google.com in your own logged-in
  browser session (no key, like the other `gemini.*` nodes), and
  `service.huggingface` `generate_image` calls the Hugging Face API with a
  Hugging Face connection (API key).

## Orgs, automations, and autonomy

`monoagentcli --profile work org summary [--fast]` prints one row per org (running, autonomy level, paused, queued messages, `needs_you`) plus totals. `--fast` reads only local files and the database and leaves `needs_you` null. Without it, `needs_you` is computed for every org in parallel (monomind round-trips, each org capped at 10 s).

An **org** is a team of agent roles run by monomind (`monomind org serve`).
Its config lives in the profile's folder:
`<profile folder>/.monomind/orgs/<name>.json` (`org` commands use that
folder unless you pass `--project`; orgs left in the old `~/.monoagent`
folder are listed by `org legacy list` and moved by `org legacy move`).
Workflows join an org as **automations**; roles use them three ways:

```bash
# 1. Membership: the workflow belongs to the org under an alias.
monoagentcli --profile work org automation add growth --workflow <id> --alias publish_post
# 2. Grant: a role calls it as the tool monoagent__automation_publish_post.
monoagentcli --profile work org grant add growth --role writer --automation publish_post
# 3. Automation role: a role in the chart that is the workflow; messages to
#    it start the run, and the run's output comes back as a reply.
monoagentcli --profile work org automation-role add growth --alias publish_post --reports-to lead
```

- Grants and automation roles are enforced from mono-agent's database, not
  the org file. Saves, the daemon's startup pass, and its file watcher
  strip any grant, tool provider, or endpoint the file carries without a
  row, and never create one from the file.
- A role's first grant pre-fills `denyTools: ["Bash"]`: Bash can run
  `monoagentcli` directly and bypass every grant. Workflows with outbound
  nodes default to `--approval required` and tier `irreversible`, so a
  person approves their calls at `mid`.
- Outbound is deny-by-default (`internal/orggrant/outbound.go`): every
  node type counts except the reviewed `readOnlyNodes`: the engine's four
  triggers (`trigger.manual|org|schedule|webhook`), control flow, data and
  image transforms, `*_read`-style reads, mono-agent's own stores (people,
  applications, documents), `ai.choose`, `ai.decide` and the deprecated `ai.*` stubs.
  `http.request` counts only for methods other than GET/HEAD, and
  `data.spreadsheet` only for writes. So `comm.*`/`service.*` sends,
  `db.*`, `org.*`, every social write (DMs, posts, comments, likes,
  follows, `instagram.watch_stories`), `gemini.*`, `browser.jev`,
  `browser.read`, `agent.ask`/`ai.agent`, `ai.extract_page`, `applications.evaluate`,
  `system.execute_command`, `http.ftp`/`ssh`, `data.write_binary_file`,
  `vault.secret_save`, installed packages' actions and any unknown type
  need a person at `mid`.
- "Not outbound" is not "harmless". A GET can still act (some APIs change
  state on GET) and its URL and query string can carry workflow data
  out, and `ai.choose` and `ai.decide` send their input to the decision
  provider (TypeSafe's API by default). These stay in
  the `consequential` tier, which the decider may approve at `mid`.
- An item whose approval lets a message to a person go out is the user's
  at every level and tier: a HIL item in front of a send
  (`commsync.OutboundHIL`), or a call of a granted automation whose
  workflow, or a workflow it calls, may send (`hilsend.MaySend`; an
  unreadable workflow counts as sending). No rule, decider or delegate
  approves it (`orgdecide.ItemSends`, `RouteItem`), `decision_resolve`
  refuses it (escalate excepted), and `org autonomy needs-you` lists it.
  `org approve`, `org gate-approve` and `org chat approve` are the operator's only, of any approval
  or gate
  (exit 3 with the operator refusal otherwise; deny stays open), and
  the chat's Bash allowlist leaves out `monomind org approve|gate-approve|answer`.
  `org approve|deny <org> <role> <action> --request <id>` resolves that one request and
  is refused when it is no longer pending or monomind lacks `org-decision-attribution`
  (a request id is never dropped). Without `--request` every pending request of the role
  and action is resolved, also one queued after you looked; the app always passes the id.
  That operator-only command is the one way to approve a call monomind gave no request id:
  `org chat approve`, the app's cards, rules, deciders and `decision_resolve` never approve
  one (`monomind.NoRequestIDError`; a rule or decider approval goes to a person instead).
  Denying it stays open to them, and denies every pending call of the role and action.
  A called workflow is found with the engine's own lookup
  (`workflow.ResolveSubWorkflow`: by id, else the one workflow of the
  profile with that exact name, files first); anything else counts as
  sending. `monomind org approve` and `monomind org gate-approve` run directly by an agent shell
  are not checked (monoes/monomind#677); only monoagentcli's own commands are operator-only.
  A grant the user made with `--approval none` still calls without a
  decision: that is their own choice.
- The official browser read actions (find/list/scrape/export/metrics,
  `readOnlyActions`) are verified on every check against the INSTALLED
  definition, not trusted by name: the package must have `builtin` trust,
  the action must declare `sideEffects` read or none, and every step
  (nested, and in called fragments) must be a read step or a bot method
  listed for that action, with none marked `sideEffect`. Anything that
  can't be loaded or verified (no registry, `-tags nosocial`, an edited or
  updated package) counts as outbound.
- Automation package ids may not be a built-in node namespace (`trigger`,
  `core`, `data`, `http`, `image`, …; `automation.ReservedID`). Install
  refuses them, an already installed one is unavailable, and a legacy
  `~/.monoagent/actions/<dir>` with such a name registers no nodes (it
  used to panic at startup on a collision like `image.resize`).
- A new node type fails `TestEveryRegisteredNodeTypeIsClassified` (run it
  with and without `-tags nosocial`) until it is classified: add it to
  `readOnlyNodes` only if its implementation can't act outside mono-agent,
  otherwise to `outboundNodes`. A new official browser read action goes in
  `readOnlyActions` with the bot methods it calls
  (`TestReadOnlyActionsVerifiedAgainstInstalledPackages` checks it). A new
  built-in namespace goes in `automation.reservedIDs`
  (`TestBuiltinNamespacesAreReserved`). When in doubt, outbound.
- After upgrading, grants whose workflows use a node that is now outbound
  are raised to `irreversible` at the next save or reconcile (#286; never
  lowered), so expect more approvals for a person at `mid`.
- A waiting granted call (`wait`, mode `run`) returns as soon as the run
  is final. It stops waiting at the tool's timeout, or `postEOFGrace` (3 s)
  after the client closes stdin. It then reads the run once more and, if
  the run is still going, says how long it waited and why; the role checks
  it later with `automation_status`.
- A granted tool's arguments reach the workflow as `input`, and each field
  is also copied to the top level of the trigger item, so a workflow
  written for `workflow run --input '{"keywords":…}'` (`{{ $json.keywords }}`)
  works unchanged as a granted tool. The copy never overrides the keys the
  handler sets (`org`, `input`, `trace`, `trigger_type`, `org_message`,
  `org_event`, `monoagent_trace`, anything starting with `_`; see
  `orggrant.IsReservedTriggerKey`). monomind passes only the arguments the
  tool's schema lists, so the tool lists the fields the workflow's
  templates read: every `{{ $json.input.<field> }}`, plus the top-level
  `{{ $json.<field> }}` of the nodes the trigger feeds directly. A workflow
  that reads its input another way needs an `input_schema` on the role's
  `automations` entry in the org file, which wins.
- A missing template value (`{{ $json.missing }}`, or a JSON null) renders
  as the empty string, never the literal `<no value>`, so a node's
  required-input check catches it. `{{ if $json.x }}…{{ else }}…{{ end }}`
  still sees it as absent.
- A granted run (and an automation role's run started by a role's
  message) carries the role's workdir as `org.workdir`; file nodes refuse
  paths that resolve outside it (`path escapes org workdir`). Shell
  commands are not confined. `org automation list`, `org grant add|list`,
  and `org effective-tools` report `file_input_nodes` — nodes whose paths
  come from the run's input (C-46, see SECURITY.md).
- Workflow nodes go the other way: `org.run` (now with `wait` and
  `exclusive`), `org.send`, `org.ask` (the workflow must be an automation
  role of that org), and the `trigger.org` trigger (events of an org, or
  messages to the workflow's automation role).
- Every crossing carries a `[trace chn_… hop=N]` header; chains stop at
  `run_config.max_hops` (8) and at `max_repeats` calls to one target per
  minute (20). Granted calls on one chain count one hop per 8, whichever
  roles make them (a busy role is not a loop). Only runs the org side
  started (a granted call, an automation-role message, `trigger.org`)
  continue a chain; a manual or scheduled run starts a fresh one whatever
  `trace` its data holds. A webhook run continues a chain only from a
  signed `X-Monoagent-Trace` header, which the HTTP request node sends for
  a run on a chain (`internal/tracesig`; tokens expire after an hour), so
  a loop through a webhook is counted and refused (429) at the hop limit of
  the org the chain started in. Webhook runs and `trigger.org` event runs
  are also limited to 200 per workflow per minute (429 for webhooks).
  `trigger.org` runs are recorded as `org_event` / `event_start`.
  Refusals are recorded in `org_bridge_calls` (for webhook and trigger.org
  runs, the first of each kind per minute).

**Autonomy** decides who resolves an org's approvals, questions, gates,
and HIL items inside runs the org started:

| Level | routine | consequential | irreversible |
|---|---|---|---|
| `manual` | person | person | person |
| `mid` | rule approves | decider | person |
| `full` | rule approves | decider | decider |

```bash
monoagentcli --profile work org autonomy set growth --level mid --decider model --policy "Never approve spend over \$50."
monoagentcli --profile work org autonomy set growth --decider jev --decider-provider local   # a decision provider you added
monoagentcli --profile work org autonomy pause growth --for 30m     # drop to manual now
monoagentcli --profile work org autonomy needs-you growth           # items waiting for a person
monoagentcli --profile work org autonomy decisions growth           # resolver, tier, verdict, rationale, cost (+ jev summary)
```

The decider is `model` (a one-shot `monomind agent exec`), `boss` (the org's
root role through `decision_list`/`decision_resolve` tools), `parent`
(a holding org's Initiator), or `jev` (Jev picks the verdict when
its top probability reaches `--decider-threshold`, default 0.8; questions,
lower answers and Jev failures go to the model decider, so runtime/model
still matter; a `sampled` provider reaches at most 0.75 on mid's three
verdicts and 6/7 on full's two, so at level mid with 0.8 it never decides).
`--decider-provider <name>` names its decision provider
(default: the machine default, `jev provider use <name>`, else TypeSafe; a
provider that does not answer `choice` questions is refused;
`--decider-provider ""` clears it, and a name is refused with any other
decider). It is stored in the org's autonomy row only: an org file's
`autonomy.decider.provider` is validated but never applied. There is no
per-org Jev model: Jev asks the provider record's model (for TypeSafe, the
configured Jev model), and `--decider-model` is the fallback model
decider's. A decision answered by another provider shows the resolver
`jev:<provider>/<model>`. Decision rows asked of Jev carry `confidence`,
`probabilities` and a derived `jev: {decided, verdict, p, threshold}`. A decider never resolves its own request, and
items it cannot take go to the `model` fallback. Orgs that predate
autonomy stay `manual`; new orgs start at `mid`. Only CLI, GUI, and chat
commands raise a level — an edit to the org file can only lower it.

**Holding orgs** (`"kind": "holding"`, `children[]`) run other orgs:
`org group init <holding>` gives the root role `org_start`, `org_stop`,
`org_status`, and `org_report` over its children and adds a report-up line
to each child's boss; `run_config.group_budget_usd` and each child's
`budget_share` cap spend before a child starts. A message wakes a stopped
child with a full run of its own goal, so phrase child goals for messages
("Handle requests from hq; when idle, complete."); `org validate` warns otherwise.

**Two long-running processes.** Org features need both:

```bash
monoagentcli --profile work org serve   # the org daemon (monomind) for the profile's folder
monoagentcli daemon      # workflow engine, HTTP API, automation-role endpoint, decisions
monoagentcli --profile work --json status   # reports both
monoagentcli --profile work org serve --stop   # stop the folder's running orgs and its org daemon
```

Before deleting a profile, run `monoagentcli --profile <id> org teardown-profile`
(`--dry-run` previews). It revokes the profile's grants, endpoints, and
autonomy settings and stops its orgs. The GUI's "Move profile folder" stops
the orgs before the move, then runs `org reconcile` and restarts `org serve`
at the new folder.

Without `monoagentcli daemon`, granted tools return `daemon_required`,
automation roles cannot run, and every org behaves as `manual`. Grants,
live `org send`, and boss/parent deciders need monomind with capability
`org-tool-providers`; automation roles need `org-endpoint-roles`. Commands
warn when the installed monomind lacks them. Offline copy:
`monoagentcli ref org`.

## The user's browser from agents

`monoagentcli browser` drives a live browser through the MonoAgent
extension, in any profile that has it attached: tabs, clicks and typing,
screenshots, console and network reads, the accessibility tree, an
element's styles, design tokens and source file, pixel diffs, responsive
sweeps, and `browser pick` to have the user point at an element. Pages are
read with `text|html|attr|count` and `observe` (numbered elements, then
`--ref`): visible content only, secrets masked, untrusted data. `press`
(Enter, Space) and `dialog accept` wait for approval where a submit would,
and on a real site every agent Enter, a typed line break and a "Publish"-like
dropdown choice wait for approval; `capture page` and `crawl <url>` follow the
agent site rules, and mask secrets as the reads do (`capture page` leaves out
`page.mhtml` and `page.pdf`; its screenshot is not masked).
`monoagentcli ref browser` lists every command with its JSON. Pass
`--profile <id>` on every one: they act on a profile, and the CLI refuses a
profile-scoped command without it (the machine-wide `browser permissions`,
`browser allow`, `browser browsers` and `browser diff` don't need it). A
coder chat's lead and its workers are told their profile id in their
instructions.

```bash
monoagentcli --profile <id> --json browser open http://localhost:5173       # {"tabId":812,"url":…}
monoagentcli --profile <id> --json browser screenshot --tab 812              # {"path":"…/.monoagent/screenshots/…png",…}
monoagentcli --profile <id> --json browser console --tab 812 --level error   # {"entries":[…],"next":N}
monoagentcli --profile <id> --json browser network --tab 812 --failed
```

- **Permissions per kind of agent (your own terminal is unrestricted).** The
  user sets a level for each kind of agent in Settings → *Agent browser
  permissions* (`browser permissions set <kind> <level>`, refused in an
  agent). The kinds are `coder` (coder chats and their workers, marked
  `MONOAGENT_AGENT_KIND=coder`), `org` (org roles: `MONOMIND_ORG_ROLE`, and
  the runs the org starts), `chat` (the in-app chat and the workflow runs it
  starts) and `other` (any other agent shell). A declared `coder` or `org`
  counts only with the `MONOAGENT_AGENT_KIND_TOKEN` its spawner issued
  (`browserctl.IssueAgentKind`); without it a shell is `other` (with
  `declared` in `browser permissions`), held to the stricter of the
  declared kind's level and `other`'s. The token is valid while the process
  it was bound to runs; a role shell that cannot see that process (on Linux
  an org role's sandboxed Bash runs in its own pid namespace) is held the
  same way, so raising `org` above `other` has no effect for sandboxed
  roles, while lowering it does. The levels are
  `full-no-approvals` (any site, submits go through, scripts run on any
  page and can read its cookies and storage), `full` (any site,
  submits on real sites wait for approval), `dev` (local and dev pages plus
  sites with an allow rule), `ask` (like `dev`, but a new site raises an
  "allow this site?" Human-in-Loop item) and `off`. Defaults: `coder`,
  `org` and `other` `dev`, `chat` `full`. Site rules (`browser permissions
  site <origin> allow|block|clear`; `browser allow add|remove|list` are
  aliases) apply to every kind: a block covers its host and the host's
  subdomains on every scheme and port and wins over every level; an allow
  admits exactly its origin (`*.host` for subdomains). Local
  and dev pages (`localhost`, `*.localhost`, `127.0.0.0/8`, `::1`,
  `*.local`, `*.test`, RFC 1918 hosts) are allowed at every level but
  `off`; `file:` and `chrome:` pages never. An agent reads its own kind and
  level with `browser permissions` and never tries to change them. Refusals
  exit 3 with `browser_off`, `site_blocked` or `origin_not_allowed`;
  `site_needs_approval` carries a `hil_id`: wait for the user, then retry.
  Agents get no cookie commands and no raw CDP, and `browser eval` only
  where submits need no approval (`eval_not_allowed`); their console and
  network reads show only what the tab's current site logged. Their tabs go
  into the tab group `Coder · <label>`.
  A command whose tab left the checked page before it ran is refused with
  exit 3, code `origin_changed`: see where the tab is (`browser tabs`)
  before acting again.
- **Form submits.** On an allowed page that is not local (at every level
  but `full-no-approvals`), the extension's submit guard is armed before an
  agent acts. A click on a submit-like
  control, or a submit the guard blocked (Enter, script), becomes a
  `browser.submit` Human-in-Loop item, and the command exits **3** with
  `{"status":"awaiting_approval","hil_id":…}`. Only the user's approval
  counts (`hil approve` or the Human in Loop page, which refuse an agent).
  Then `monoagentcli --profile <id> browser submit --hil <hil_id>` sends
  exactly that submit, once, from the same tab, only while it still shows
  the same page and form contents, made as the page made it (a click,
  `form.submit()` or `requestSubmit()`). One approval reaches the page at
  most once: it is kept only when refused before anything touched the page
  (scroll, pointer, focus, click or submit); otherwise an unclear outcome exits **3** with code
  `submit_may_have_been_sent` and `new_hil_ids` for the page's new attempts
  (check the page before going on). Identical attempts share one item,
  different ones are listed in `hil_ids`, and values the form no longer holds
  are named in `dropped` with no item.
- **File uploads.** `browser upload <selector> <file>...` puts files into a
  file input; `--chooser` takes the button or label that opens the file
  chooser instead and fills the input behind it, so no native dialog shows
  (a page that opens its chooser from a detached input or
  `showOpenFilePicker()` is not reached: `set_files: clicking it did not
  open a file chooser`). Only the top document is searched, so a file input
  inside an iframe is not reached (`set_files: no element matched … (file
  inputs inside iframes are not supported)`; the manifest has no
  `all_frames`, deliberately): use the page's own input in the top
  document. Files are read by the CLI (any path, `~` expanded,
  at most 10 and 20 MB together). For an agent the gate is the one of form
  submits: on an allowed page that is not local, at every level but
  `full-no-approvals`, the upload becomes a Human-in-Loop item (`via`
  `upload`, every file named with its size and digest) and the command exits
  **3** with `awaiting_approval`; after the user's approval,
  `browser upload --hil <hil_id>` uploads exactly those files, once, and
  refuses (`submit_changed`) a file that changed or another page. An
  upload item cannot be used as a form submit, nor the reverse.
  `browser permissions set all <level>` sets every kind of agent at once
  (the user's, like `set <kind>`).
- **Form fill.** `browser fill` runs the side panel's Fill form on a tab as
  `--profile` (bridge command `form_run`): the profile's Info page and its
  own documents answer the page's fields, passwords, card numbers and codes
  are never filled, and nothing is submitted (the user is asked to press
  Submit). `--generate` also lets the model write an answer to an open
  question in a `textarea` from the facts alone (never a name, number, date or
  address); those values come back `generated` and are counted in
  `generated`. `--files` attaches the profile's stored photos and scans on
  secure pages. It is gated like an upload: an agent's fill on an allowed
  page that is not local waits for approval (`via` `fill`, bound to the
  profile, the page and the flags), then `browser fill --hil <hil_id>`. A
  held item is used only by its own command (`submit`, `upload`, `fill`).
  An image for a file box can be made with a `gemini.generate_image` node,
  then `browser upload` puts it in.
- **browser.read** opens a URL in a new tab of the run's profile's browser,
  reads its title and visible text from the accessibility tree (what
  `browser a11y` reads) and closes the tab (unguarded, so also after the page
  moved; a failed close fails the node): no click, typing or script, so no
  submit guard is armed. It reads once per node and stops between steps when
  the run is cancelled. It
  goes through `browserctl.Open` like the browser commands, held as the kind
  of the AI caller that started the run (browser.jev's rules), or as `chat`
  when the user started it; `Options.Caller` only tightens, so an agent
  marker on the process binds when stricter. The refusals are the commands'
  (`browser_off`, `origin_not_allowed`, `site_needs_approval`). Its "allow
  this site?" item names who started the run (`Options.RequestedBy`: the AI
  caller as browser.jev's cards name it, else `workflow <id>`), and it keeps
  its own session state (`Options.StateKey`), so it never reuses or moves
  the in-app chat's remembered tab. `CloseOpenedTab` closes only a tab the
  session opened with `OpenTab`.
- **browser.jev files and profile_info.** `files` (paths) answers the file
  chooser an Upload click opens: the page's input is kept instead of the
  native dialog and given the next file (all left, for a multiple input). An
  AI-started run does it only on local pages or at full-no-approvals, else it
  ends `blocked` and `browser upload` (which asks) is the way. `profile_info:
  true` adds the profile's Info page to `values` by key (ID and bank numbers
  as secrets; never photos or the card).
- **browser.jev** arms the same guard (again whenever the page moves to
  another origin, before acting there) when an AI caller started its run: an
  agent's shell, a chat tool call (`run_workflow` starts `workflow run` with
  `MONOAGENT_AI_CALLER=chat`), a `workflow run` either of them started (its
  trigger data carries `_ai_caller` with its kind, so a daemon that adopts a
  `--no-wait` run or resumes a paused one sees it; workflows never see the
  field), or the org side (granted calls, automation roles, `trigger.org`). A blocked submit
  on a page that is not local becomes a `browser.submit` item and the run
  waits: approved, it is sent (if the page still shows the approved form,
  else status `blocked`) and the goal goes on; rejected, status
  `blocked`; still pending at the node's timeout, status `awaiting_approval`
  with `hil_id` and `tab_id`, and the tab stays open for `browser submit
  --hil`. On such a page a click on any control whose label says submit,
  send, post, publish and the like (outside a form too) waits the same way
  before it is made, and an approved one is clicked once.
  A run that can't arm the guard fails. Runs the user starts behave
  as before. The run also follows its kind's level, on its start URL and on
  every page it reaches: an agent's shell is `coder`, `org` or `other` (a
  daemon reads the kind from `_ai_caller`; an unknown mark is `other`), a
  chat tool call `chat`, the org side `org`. `off` and a refused site fail the run with the
  refusal's message; `ask` raises the "allow this site?" item and waits like
  a submit; `full-no-approvals` runs without the submit guard.
- **Not covered.** A workflow you approved (you saved, changed, activated or
  imported it from the app or your own terminal, and nothing else changed it
  since; a plain `workflow run` does not approve)
  runs as your own whatever starts it: one an agent activates on a schedule
  or a webhook runs later in the daemon with no mark, and so, for such a
  workflow, do sub-workflows of org-side runs, `workflow templates run`, and
  a run the MCP `workflow_run` tool started that a daemon later resumes. A
  workflow the chat, an agent or another workflow wrote or changed since is
  an AI run whatever starts it.
- **No programs from an unapproved workflow.** Such a workflow's steps that
  run a program on this computer (`system.execute_command`, `core.code` in
  Python, `mcp.call` with a stdio server, `http.ssh` to this machine) fail
  with "runs a program on this computer" and how to approve it: a program
  can do anything the user can, the approvals only they give included. The
  MCP `node_run` tool runs nodes the same way, since an AI wrote their
  config. JavaScript in `core.code` (goja) and `mcp.call` over HTTP still
  run; so does every step of a workflow the user approved.
- **Sends from an unapproved workflow wait for the user.** `hilsend.Guard`
  queues each send (email, DM, comment, post, connect, publish) of a run
  of a workflow the user never approved, or of one such a workflow called
  (`workflow.CalledByUnapproved`), as a `send:` item, as it does an agent's;
  PreparedBy.AgentID is `unapproved-workflow`. The sendApproval setting and
  the always-allow rules apply. A workflow the user approved sends as
  before, even when the chat starts it.
  Covered are the message node types `internal/hilsend` classifies
  (email, Outlook, Gmail, Slack, Telegram, Twilio including voice calls,
  WhatsApp, Discord including embeds, Reddit, Mastodon, Bluesky, dev.to,
  Hashnode, Product Hunt, YouTube, the browser social
  send/comment/publish/follow actions) and every API package op that
  declares `"sends"` (`internal/apipkg/FORMAT.md` §3: the `app.*` nodes and
  the ops packages add to native nodes). An app step resolves its recipient
  per input item, so each item is its own card. An op that sends only
  sometimes says when with `if` (a Google Calendar event only with
  attendees, an Invoice Ninja invoice only with emailInvoice); a field may
  be a collection's option (`updateFields.publicReply`). `if` reads a
  param's field default when the config leaves it out (Okta's activate),
  and `"param=value"` sends only on that value (Home Assistant's
  `domain=notify`), `"param!=value"` unless it has that value (an Onfleet
  task texts its recipient unless `recipientSkipSMSNotifications` is
  true; unset counts), and `"param not in a|b|c"` when the param is set to
  none of those (unset doesn't count: Zammad's
  `article.articleDetails.type not in note|web|phone`). `to_label` names a recipient param that holds an id
  ("the client of invoice inv9"), `to_unset` the recipient when none is set
  ("the appointment's attendees"). Such a card names no address: `--always-allow` is
  refused on it (`hilsend.ErrAlwaysLabel`), no allow rule matches it, and its
  Communications row is the account's own, not a People row.
  An always-allow rule (action, platform, account, recipient) names the
  node's own platform (`hilsend.PlatformOf`: discord, reddit, telegram, never
  the family service or comm, so a Discord channel rule never matches a
  Reddit id), and is keyed on the recipient as the send addresses it (the `to`, chat id, number or profile
  URL; `replay.Address`), never on the person People found for it, so a DM
  rule made from a card matches the next DM to that chat or number. It stands
  only for a send that goes to that one recipient alone (`hilsend.soleRecipient`):
  any cc, bcc, recipient list, second address, reply-to elsewhere, or value
  in a node's destination keys (`destKeys`: Discord's `webhook_url`,
  Mastodon's `instance`/`instance_url`/`in_reply_to_id`, dev.to's
  `article_id`, Hashnode's `publication_id`, Product Hunt's `post_id`,
  YouTube's `comment_id`, Twilio's `url`, the mail nodes' `message_id`) gets
  the card. Gmail's `reply` (and any truthy `reply_all`) and both nodes'
  `send_draft` ignore `to`, and Outlook's `reply` sends to `to` as well as
  to the thread (the card's Also to): their card names the thread or the
  draft as a label, so no rule matches them, and a `send_draft` card can
  only be rejected (`Payload.Unreviewable`: the draft lives in the
  mailbox); a Discord webhook send names its webhook's
  host the same way; and no rule stands for a Twilio `make_call`, whose TwiML
  can dial anyone. A send whose card names no recipient (an Instagram
  `send_dms` given a bare `profile_url` instead of `selectedListItems`)
  matches no rule either, nor does an op with no recipient param of its own
  (Mastodon, Bluesky, dev.to, Hashnode, Product Hunt and YouTube posts and
  comments). Beside the key rules a content net holds: a send with an
  address or a phone number anywhere in its config but its text, its
  sender and its one recipient gets the card (`hilsend.strayAddress`, read
  by `netAddresses` on the show-card recogniser: Unicode and dotless
  domains, bracketed IPs, fullwidth and `%40` at signs, quotes, comments,
  brackets or other punctuation next to the `@` (`atJoined`), plain, `00`
  and `+` numbers; only a string under a text key is text, an object there
  is read). Digits glued after a letter (INC0012345, a tracking number) and
  a Unix time under a time-like key (`send_at`, `createdAt`) are no phone
  number. The net doesn't see what has no address's shape (an @handle, a
  Slack, Matrix or account id: the key rules judge those), an address
  spelled out, in base64 or as an HTML entity, or with a space before its
  `@`, a number held as a JSON number, or a phone number split into single
  digits, by `/`, `_` or 4 spaces or more, or under 7 digits. So every
  recipient-like param of a send op is decided by
  `TestEveryRecipientLikeKeyOfASendIsDecided` (internal/noderegistry): its
  recipient, text or subject, a key the gate judges by name
  (`hilsend.JudgedByKey`: a copy, a reply-to, the sender's, a `destKeys` or
  `hostKeys` entry), a boolean, or `notRecipients` with why. An email
  through a server other than the one of the saved connection its
  `credential_id` resolves to gets the card too (`smtp_host`, `ownServer`;
  with none resolved, the server is not its own), and an email rule is
  bound to that connection: its account reads `<from> via connection <id>`
  (`ruleAccount`), so a send through another connection of the profile
  gets its card. The rule's account is the sending number or mailbox when a
  node names one (WhatsApp's `phone_number_id`, Graph's send-as `mailbox`).
  The card names the address the send goes to; the People row matched to
  that whole address (never a substring of a contact) is a tag beside it
  (`Recipient.PersonName`). The `outlook` platform is shared by Outlook's
  SMTP app-password sends (`comm.outlook_send`, `service.outlook_mail` with
  `auth: app_password`) and its Graph sends, so one rule covers both.
  `hil allow add` refuses a rule with an unknown
  action, a recipient over 320 bytes, `*`, `%`, a control, invisible or
  non-breaking character, or one that reads like a label. Besides messaging packages, the lint asks
  about any app's write with a recipient-like param (to, recipient,
  receiver, addressee, email, mailTo, phone, tel, msisdn, sms, attendees,
  guests, participants, invitees, invites, subscribers, cc, bcc) or a
  message switch. A key an op doesn't declare in a collection its
  request merges whole, or in an option object outside the op's
  `subfields`, makes the step a send whatever its annotation
  (`apipkg.SendOf`, `collections.go`): a gated run waits, with a card
  naming the keys as a label (its text lists the op and each undeclared
  field's value; the action is the op's own annotated one, else post; the
  text can't be edited), and other runs are unchanged. A `| pick:` merge
  counts only the keys it names. A condition's
  path fans out over a list (`…customFieldPairs.name=invite`).
  `TestShippedWorkflowsDeclareTheirKeys` keeps the shipped examples and
  n8n fixtures free of undeclared keys.
  Creating or updating issues, tasks and tickets is no message, by the
  user's decision ("a work item, open by the user's decision"); their
  comments are, and so is a ticket create or update that emails someone
  beyond its requester (`if`: a Zammad article whose type is not note,
  web or phone, or that has a `to` or `cc`; Freshdesk/Freshservice CCs;
  Zendesk's jsonParameters or recipient). That
  holds for every helpdesk, Zendesk and Zammad included; assigning a
  ticket stays open. The catalog lint
  (`TestCatalogSendsAreDecided`) makes every write of a messaging package,
  and any op whose name, path or description says it sends, carry `sends`
  or `sends: false` with a reason. It covers the built-in catalog only: a
  package the user installs in `~/.monoagent/apipkgs` without `sends` sends
  as before. A send whose credential is written into its config
  (`"credential": {…}`) is refused, not queued: an approval keeps no
  credentials; save it with `connect save` and use `credential_id`.
  `hil show <id>` (text) prints MonoAgent's own label as it is
  (`Prepared by: unapproved workflow <id>`) and an agent's as its claim
  (`Prepared by: an agent (claims: "…")`). Not covered (open): `http.request` to any
  API, a mail API included, and a program step (`system.execute_command`,
  `core.code`) in a workflow the user approved.
- **Files an unapproved workflow can't touch.** Its file steps, and those of
  a workflow it called (whose own approval still decides its program steps),
  go through `fsconfine.Path` (reads) and `fsconfine.WritePath` (writes:
  `data.write_binary_file`, `data.read_write_file`, `data.spreadsheet` unless
  it surely reads, `http.ftp` downloads, image outputs). They refuse:
  - reading or writing a hidden file or folder of the user's home (a name
    starting with `.`, plus `AppData` on Windows and `Library` on macOS):
    keys and tokens live there (`~/.ssh`, `~/.monoagent`), and files that
    run code later (a shell's startup file, an autostart or systemd entry).
    MonoAgent's synced attachments (`~/.monoagent/attachments`) stay
    readable and its export folder (`~/.monoagent/output`) writable;
  - reading a process's environment, command line or memory
    (`/proc/*/environ`, `cmdline`, `mem`);
  - writing into a folder on PATH (this process's, plus `~/bin`, `~/go/bin`,
    `~/.local/bin`, `/usr/local/bin`, `/opt/homebrew/bin`) or, on Windows, a
    PowerShell profile folder;
  - writing a git hook or git config (`.git/hooks/*`, `.git/config*`, those
    of submodules and worktrees, a bare `*.git`, and any git directory found
    by its `objects`, `refs` and a `HEAD` that reads as git's), anywhere.
    The check is per write, so a folder whose hook was written before it
    became a git directory keeps that hook, and a config-first order
    (config, then hooks, then `HEAD`, `objects` and `refs`) is allowed.
    Git runs it only when it finds that folder: through a `.git` pointer
    file (refused), a name ending in `.git` (refused by name), the user's
    own `GIT_DIR` or core config, or the user running git inside a folder
    that looks like a bare repository (git discovers it there).
  Names compare without case on Windows and macOS. A refusal names the
  `workflow activate <id>` that approves the workflow.
- **Switching a workflow on is gated on the operator's approval** (the
  store refuses it with `ErrApprovalRequired`, in the same transaction that
  would write the flag, so it covers `workflow activate`, MCP
  `workflow_set_active`, HTTP `POST .../activate` (403) and the chat). Only
  `workflow activate` approves: it records the approval in the activation
  itself, for the definition it read or the `review_hash` named by
  `--expect` (`workflow get <id> --json` prints it); a change made after
  that is `ErrChangedSincePreview` (409) and nothing is activated or
  approved. Switching off is never refused. Approvals are written only by a
  change made under `operator.ApprovingContext` (the CLI/GUI as the
  operator), never by HTTP or MCP handlers: the server process's marker says
  nothing about who called it. The refusal tells the operator to review the
  workflow (`workflow get <id> --json`) and to pass what they saw to
  `workflow activate <id> --expect <review_hash>`: a bare `workflow activate`
  approves the definition as it is when it reads it. A process inside a coder
  session's turn counts as an agent here even when its markers are cleared
  (a terminal started from inside a turn included): `operator.ApprovingContext`
  and the node edits stop approving once `opgate.Register` has installed the
  turn check (`operator.SetTurnVerdict`; the command line only, the app, the
  daemon, MCP and library users keep the marker check). `workflow save`,
  `import`, `create`, `versions restore`, `templates use` and `node add|set|remove`
  still publish, but the definition stays unapproved (stderr says so, and a
  `--json` result gains `"approved": false` and `"approval_note"`); `workflow
  activate` and `templates run` are refused with the approval error. To approve,
  run `workflow activate <id>` in your own terminal or save it in the app. Limits: the gate is on
  switching on (inactive to active). An agent's edit of a workflow that is
  already active keeps its flag, so it stays armed, and its runs are AI runs
  (no secrets, no programs, file steps under FileGuard) until the operator
  approves it again. Approvals are plain database rows: this is a courtesy
  layer against agents that act through the CLI, MCP, HTTP and the chat, as
  the operator marker is, not against a process that writes the database
  itself.
- **The project folder is a trusted zone** (the user's choice): the
  profile's project folder is open to them, hidden folders in it included,
  and for a profile on the default folder (`~/.monoagent/profiles/<id>`)
  the profile's own vault folder. Closed there, as everywhere: git hooks and
  configs, and the files a tool runs the next time the user works in that
  folder or instructs the next AI session there, and a `.git` pointer file:
  AI tools' folders (`.claude/`, `.codex/`, `.gemini/`, `.continue/`,
  `.cursor/`, `.windsurf/`, `.roo/`, `.kiro/`, `.amazonq/`, `.opencode/`,
  `.trae/`, `.junie/`, `.goose/`, `.augment/`, `.qwen/`, `.agents/`,
  `.agent/`, `.copilot/`, `.kilocode/`), agent instructions (`CLAUDE.md`,
  `CLAUDE.local.md`, `AGENTS.md`, `agents.md`, `AGENT.md`, `GEMINI.md`,
  `QWEN.md`, `CODEX.md`, `.goosehints`, `.cursorrules`, `.windsurfrules`,
  `.clinerules`, `.roorules`, `.continuerules`, `.kilocodemodes`, `.rules`,
  `.github/copilot-instructions.md`,
  `.github/agents`, `.github/instructions`, `.github/prompts`), tool
  configs (`.mcp.json`, `.claude.json`, `opencode.json`, `crush.json`,
  `.crush.json`, `.aider.conf.yml`),
  CI pipelines (`.github/workflows/*`, `.github/actions/*`,
  `.gitlab-ci.yml`, `.gitlab/ci/`, `.circleci/`, `Jenkinsfile`,
  `azure-pipelines.yml`, `.travis.yml`, `bitbucket-pipelines.yml`,
  `.buildkite/`, `.drone.yml`/`.yaml`, `cloudbuild.yaml`/`.yml`/`.json`,
  `appveyor.yml`/`.yaml`/`.appveyor.yml`, `.woodpecker.yml`/`.yaml`,
  `.woodpecker/`, `.semaphore/`, `bitrise.yml`, `codemagic.yaml`,
  `buildspec.yml`, `.cirrus.yml`, `wercker.yml`, `codefresh.yml`,
  `.gocd.yml`, `concourse.yml`, `netlify.toml`, `vercel.json`, and the
  `.yaml` spellings of Azure, GitLab and Travis files), hook managers
  (`.husky/*`, `.githooks/*`, `.pre-commit-config.yaml`, `lefthook.yml`)
  and the dev environment (`.envrc`, `.mise.toml`, `.devcontainer/`,
  `.devcontainer.json`, `.gitpod.yml`, `.replit`, `.idea/`,
  `.vscode/tasks.json` and `launch.json`, `.zed/settings.json`,
  `tasks.json` and `keymap.json`). These names match without case on
  every system (`CLOUDBUILD.YML` too): the file can reach a CI service or
  a checkout that folds case. `.vscode/settings.json` stays open. Still open in it: build files such as `package.json` scripts
  or a `Makefile`. A project folder that is the home or holds it, or lies in
  another hidden folder of the home, opens nothing; only the operator sets a
  profile's folder. Also open: the user's files outside hidden folders,
  files outside the home other than the above, and sending what a workflow
  may read over the network.
- **Honest limit.** A full-access agent can read the bridge token and talk
  to the bridge directly, so the origin policy and the submit guard guard
  against mistakes and instructions a page plants, not against a determined
  agent (the same stance as org signing). The guard catches form submits,
  not pages that send with fetch or XHR alone.
- **PATH.** An agent turn's PATH starts with a folder that holds only a
  `monoagentcli` link to the build that started it, so the agent runs the
  same CLI as the app (the desktop app's bundled one included).

## Human-in-the-loop from agents

HIL nodes pause a running workflow until a person approves or rejects the
data. Agents can drive that queue headlessly:

```bash
monoagentcli --profile work --json hil list                          # pending items (readonly_data + editable_data)
monoagentcli --profile work hil approve <id> --data '{"caption":"edited text"}'
monoagentcli --profile work hil reject <id>
```

`--data` overrides the item's editable fields with a JSON object (defaults
to `{}` if omitted). Rejection fails the workflow branch — surface the
consequence to the user before rejecting.

A send item with `textReadOnly: true` shows what the step sends, not a
message: `hil resolve --approve --edit-text` and `hil edit --text` on it exit
3 (`hilsend.ErrNoText`) and send nothing; approve it as it is or reject it.
Likewise `subjectReadOnly: true`: the step has no subject field, so
`--edit-subject` / `hil edit --subject` exit 3 (`hilsend.ErrNoSubject`).

An item whose approval sends a message to a person is the user's to decide:
anything that can run after the Human-in-Loop node, through other nodes and
the workflows it calls (`core.execute_workflow`), sends an email, a DM, a
comment, a post, a connect or a publish, or may (its operation is an
expression only the run resolves), or calls a workflow that can't be resolved
before it runs. Past 5000 nodes reachable from it, or in a run another
workflow called (whose later steps run in the caller), the item counts as one
that sends, even if none does. `hil approve|reject` refuse an agent, the chat's
runs and a workflow's own processes (exit 3), and so do the MCP server's
`hil_approve`/`hil_reject` and the HTTP API's approve/reject routes (403). It
stays pending until the user decides it in their own terminal or on the Human
in Loop page. The node's `auto_decide` settles it only in a workflow the user
approved: in one the chat, an agent or a workflow wrote, it waits for the user
with Jev's suggestion shown. The node's timeout only ever rejects. Every other
Human-in-Loop item stays open to agents. A new item records the decision
either way (`"outbound"` in its node config); one queued before that was
recorded counts as one that sends, whatever comes after it, so it is the
user's until decided.

An agent's `people messages compose|reply` is queued the same way. With
`--json` it exits 0 with `{"queued":true,"sent":false,"hil_id":...,
"state":"pending"}`; without `--json`, and in a process a workflow step
started, it exits non-zero and names the item. Either way nothing was sent. `send-draft` still fails when held. When the user rejects a send they
may say why (`hil reject <id> --note "..."` or `hil resolve <id> --reject
--note "..."`, at most 2000 characters, send items only); the note is on the
item (`hil show`, MCP `hil_get`).

The same goes for a reply link a waiting node is answered through (a
`sendAndWait` message's Approve/Disapprove or form link, `core.wait`'s resume
URL or form) when what runs after that node may send a message to a person,
judged the same way when the reply opens: `workflow execution` from an agent,
the chat's runs or a workflow's process, and the MCP server's
`workflow_status`, list the reply with a `note` instead of its `url` and
`links`; the user's own terminal and the app show them. The link itself keeps
working, since the person the message went to answers there, so it can't tell
that person from an agent that got the token another way (from the database,
or by signing one with the machine's trace key, which a process with full
access can read). A reply opened before its decision was recorded counts as
one in front of a send: an agent gets the note, the user the links. So does
a reply on a shared link, whatever comes after it: the run's resume URL
(`core.wait`, a form's steps, a callback URL a node hands to another system)
answers every such reply of the run, and a chat session's link every reply in
the session, a later one of which may send. Only a node's own reply link (a
`sendAndWait` message's) in front of nothing that sends is listed for an
agent.

Its token stays out of the run's data too, as a node can put
`$execution.resumeUrl` or a reply link in its items or its error. Those
callers see `[reply token hidden]` in its place in `workflow execution`,
`workflow run`/`retry`/`templates run` (`--json` and text), `workflow
executions`, `summary`, `hil list`'s item data and the engine's log lines; the
MCP server (`workflow_run`, `workflow_status`, `workflow_executions`,
`node_run`, `hil_list`, an org's automation status and output), the HTTP API
(run, executions, HIL list) and an org automation's reply always do. The token
is the 43-character end of a `/reply/<token>` link. In a link it is hidden
unless every reply recorded under it is a node's own and sends nothing (its
link is then in the waiting list too); a bare one is hidden when a reply that
may send or a shared link is recorded under it, or it is the shown run's
resume token, and in a log line (no database to ask) every link token and
every bare 43-character base64url string is. The shown runs' hidden tokens
(their replies' and their resume tokens) are also hidden by value, in these
forms: a piece of 8 characters or more (16 in hex), the token reversed, in hex
or in base64 (either alphabet, any alignment, so a whole URL encoded counts),
and any of those with other characters in between (spaces, commas, quotes, a
list of its characters) or with the same 1 to 6 characters between every two
of its characters (`-`, `ZZ`), whatever their case. Within one item, 5 or more
values of up to 64 characters that each hold a piece of 5 characters or more
of a token have those pieces hidden too. A text over 16 MB is not scanned: an
agent gets `[too large to scan for reply tokens; view it from your own
terminal]` in its place.

This hiding is a speed bump for accidents, not a boundary. The workflow's
author controls the templates, and any transform outside those forms gets a
token through: a filler of 7 characters or more, pieces of 4 or fewer, pieces
inside longer fields, a substitution cipher, char codes. Nor can it keep a
token from a process with a shell or file access, which can read the database
or sign one with the machine's trace key. What stops a determined workflow the
user hasn't approved is that its sends and its program steps wait for the
user. An approval whose data holds `[reply token hidden]` is refused (exit 3,
HTTP 400, an MCP error): leave that field out and it keeps its value.

An item of a run an org started (through a grant or a message to an
automation role) is that org's decision instead, class `hil:<alias>`. Its tier
is the one the user set for the class (`org autonomy set --tier
hil:<alias>=…`), else its grant's: irreversible when the workflow has any node
that isn't read-only (a send, a called workflow, an HTTP write, …),
consequential otherwise, and unknown aliases are irreversible. At `manual` a
person decides it; at `mid` a person decides an irreversible item, the org's
decider a consequential one, and the rule approves a routine one; at `full`
the decider settles consequential and irreversible ones. So an org settles an
item that sends a message only at `full`, or at `mid` with a tier the user
lowered for that class; the chat, an agent or a workflow can't lower a tier or
set level `full`.

### Chat cards (A2UI)

Chats can show interactive cards (A2UI v1.0). An agent in an Org mode chat
draws its own with the `ui_render` tool; its buttons only send a message back
and decide nothing. MonoAgent builds the cards for pending approvals,
team-member questions and missions from the real records, and only those can
decide something. Ids starting `hil-`, `send-`, `ask-` and `mission-` are
reserved for them.

```bash
monoagentcli chat ui show <conversation> --profile work       # a chat's open cards as text (read only)
monoagentcli chat ui sync-hil <conversation> --profile work   # draw or close the approval cards of a chat
```

`sync-hil` also brings the chat's mission plan cards up to date with their
missions while no turn of the chat runs (`refreshed`; a running turn does it
itself). A chat's card events are read through their own index (migration 177).
A press and the card change it made are one card turn (an approved send adds
its in-progress note). `chat history turns --cards --events` counts the
`--skip` turns toward its 4 MB cap, so a later read returns only newer turns,
and always returns every card turn of a card that still waits. A worker kept
and re-engaged in a later turn is still the author of the cards it made then
(`ui.surface`'s host-written `authorTurn`, the worker's `since_turn`,
migration 178); a new worker given the same id is not.

Cards that wait together are answered together (#1803). When the running
turn has two or more open questions, or one turn made two or more agent cards
with a button (or one of each), `chat ui action` rejects a press of one alone.
They go as one set, `{"version":"1.0","actions":[<action>,...],"skipped":
[<surfaceId>,...]}`: every waiting card is in `actions` or, for an agent's
card only, in `skipped`; the set is delivered whole or not at all (the workers'
answers in one transaction, the agent cards' presses as one next-turn
message); approvals and mission buttons are never part of it. An agent
card's action names the `revision` it answers (`<turn>:<seq>` of the card's
last `ui.surface` event; required in a set, optional alone) and is refused once
the card has changed; the app and the side panel also drop a pick, and a typed
value whose field changed meaning. A press that would make a next-turn message
over 16 KB (`a2ui.MaxNextTurnBytes`, with the set's `appendBytes`) is refused
before anything is stored or settled. The app and the
side panel hold each answer until their **Send all**, also for choices and
forms in a message (those never reach this command).

`chat ui action <conversation> --action -` (a button press, the envelope on
stdin) is the user's alone, like every approval from a chat: it refuses an
agent, the chat's runs and a workflow's processes. `hil approve|reject
--if-digest <d>` decides only while the item is still as `hil list --json`
showed it (its `digest`); the write that decides checks it. A chat offers no
Approve for an item it cannot show whole, for a send with attachments, or for a
browser-submit, site or pairing item.

The process performing an approved send marks it alive every 30 s
(`hilsend.BeatEvery`; `hil show` gives `aliveAt` while it is being sent).
`chat ui sync-hil` keeps such a card as sending while it is marked and says the
outcome is unknown after two minutes without a mark; an item without `aliveAt`
keeps the one-hour rule. A host mission card's Stop and Close ask before they
are sent (the app's confirm dialog, a second press in the side panel).

People staged for outreach (saved with category `pending_approval` and a
drafted introduction) have their own queue, the one the app shows on Human
in Loop:

```bash
monoagentcli --profile work --json people review list
monoagentcli --profile work people review approve <id> --intro "edited text" --send   # approve, then run the dispatch workflow
monoagentcli --profile work people review reject <id>
```

`--send` runs the profile's workflow named like "Send Approved DMs" (or
`--send-workflow <id|name>`) with `{person_id, platform, platform_username,
introduction}` as trigger input. A missing (exit 2), ambiguous or inactive
(exit 3) workflow is refused before the person is approved.

Tags on people (at most 10 each; a tag is the profile's, matched by name):

```bash
monoagentcli --profile work --json people tag list [--person <id>]
monoagentcli --profile work people tag add <person-id> "hot lead" --color "#ff5500"
monoagentcli --profile work people tag remove <person-id> <tag-id|name>
monoagentcli --profile work people tag color <tag-id|name> "#00b4d8"   # recolours it for everyone
```

## Workflow children and the run token

A process a workflow node starts is "a workflow run" (`MONOAGENT_WORKFLOW_RUN`) and is never the operator. Whether
its sends may go out as the workflow was written is decided by a per-run random token (`MONOAGENT_RUN_TOKEN`) that
the engine records in `workflow_run_tokens` (migration 160, SHA-256 only): approved means the definition is approved,
no unapproved workflow called the run and no AI started it. No token, a forged, ended or expired one, or an unreadable
database is held. Held on purpose: `node run` outside an execution, ssh children, MCP http servers, runs of an older
daemon (update the daemon first or with the CLI). `MONOAGENT_UNAPPROVED_RUN` is deprecated and read by nothing. The
token is a bearer credential: a same-user process can write the database or read a live child's `/proc/<pid>/environ`;
see SECURITY.md, "What proves a workflow's child is approved".

## Secrets

Secrets live in an **encrypted vault** (OS keyring-wrapped key,
AES-256-GCM payloads) — never in argv or shell history:

```bash
# Preferred: pipe the value via stdin (omit --value/--field entirely to read stdin)
printf '%s' "$TOKEN" | monoagentcli --profile work secret add --kind secret --name github-token
```

Stdin input is accepted with **or without** a trailing newline —
`printf '%s' "$TOKEN"` and `echo "$TOKEN"` both work; a single trailing
newline is stripped.

```bash
monoagentcli --profile work secret list                 # metadata only, never values
monoagentcli --profile work secret add --kind secret --name aws \
  --field access_key_id=... --field secret_access_key=...   # still argv — avoid for high-value secrets
monoagentcli --profile work secret update aws --field region=eu-west-1 --merge   # change one field, keep the rest
```

Without `--merge`, `--field`/`--stdin-json` replace the entry's whole field
set, and a replace that drops fields prints a warning naming them.

Note: `--value` exists as a shorthand but leaks through process listings
and shell history — prefer stdin or the interactive prompt for real secrets.

The vault prefers the host OS keychain (macOS Keychain, Linux Secret
Service, or Windows Credential Manager). On machines without one (headless
CI, containers), setting `MONOAGENT_ALLOW_FILE_KEYRING=1` enables a
file-based KEK fallback stored as per-profile files
`~/.monoagent/vault/.file-keyring-<profileID>` (permissions 0600); the
CLI prints a loud warning whenever it is used. The file holds the KEK
**wrapped** under an argon2id-derived key from an operator passphrase
(read from stdin/prompt — from `/dev/tty` when stdin carries the command's
own input — or from the chmod-600 file named by
`MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE`; same anti-argv rule as secret
values), not
the raw key — see [SECURITY.md's "File-based keyring
fallback"](SECURITY.md#file-based-keyring-fallback-weaker-posture) for the
envelope format, the auto-migration of pre-hardening vaults, and the CI
recipe for piping the passphrase via stdin. It is still weaker than a real
keychain — any process running as the same user, or anything with read
*and* the passphrase, can unlock it — so treat it as a CI/container escape
hatch, not a default. Without the env var, `secret add` fails closed.

`monoagentcli secret keyring status` reports the key store (`os`, `file`,
`unavailable`) and the passphrase file without prompting;
`secret keyring set-passphrase` (stdin only) saves the file-keyring
passphrase to `~/.monoagent/keyring-passphrase` (0600) after checking it
unlocks any existing file keyring, and `clear-passphrase` removes it. The
desktop app's Settings › Vault keyring (shown only when the backend is
`file`) calls these. Lookup order: `MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE`
→ `~/.monoagent/keyring-passphrase` → stdin → `/dev/tty` → error.

## Decision models (Jev)

Jev is mono-agent's decision feature: typed questions about a JSON state —
pick one of N options (`choice`), yes/no (`noul`), or a level on a rubric
(`score`) — answered with a probability per option. It **never generates
text**. A **decision provider** answers the questions. The built-in default is
[TypeSafe Jev](https://docs.typesafe.ai/api) (many questions in one ~100–300 ms
request); the operator may add others. The names stay `jev` whatever the
provider: the CLI group, `jev_usage`, the `jev.…` settings, `browser.jev`, the
resolver prefix `jev:`.

- **Provider kinds.** `typesafe` (built in, the default); `openai` (any
  OpenAI-compatible chat-completions server: OpenAI, Ollama `/v1`,
  llama.cpp, vLLM, OpenRouter, Together, Fireworks, LM Studio, Groq): one
  request per question asking for one token, its probabilities read from
  that token's log-probabilities, or from 5 answers at temperature 1 when the
  server returns none or fewer than two alternatives (only the chosen token's
  is no distribution); a choice with more options than one request carries
  is answered in two steps (which group, then which option); `anthropic`
  (the Messages API): each question asked 5 times at temperature 1 as a
  forced call of a tool whose only input is an enum of the question's
  labels; `hf-zeroshot` (a Hugging Face zero-shot classifier; its
  `base_url` is the model's full endpoint URL): `choice` with up to 50
  options and `noul` only, a `score` question fails as unsupported;
  `openai-decisions` (OpenAI's Decisions API, `POST /v1/decisions`, model
  `gpt-6-luna`) and `gemini-decisions` (Google's, `POST /v1beta/decisions`,
  model `gemini-decision-1`): the vendor's own calibrated probabilities
  (`native`), `choice`, `noul` and `score`, every question of a request in
  one call; `base_url` is the host (a trailing `/v1` or `/v1beta` is not
  doubled) and `jev provider add` fills the vendor's when `--base-url` is
  left out; a key is required, on this computer too. Gemini wants question
  keys of `[A-Za-z0-9_-]` and at most 64 characters, so the adapter sends
  cleaned keys and maps the answers back.
  With no provider configured every surface uses TypeSafe and behaves as before.
- **Requests in flight and retries.** A request's questions go out at most 8
  at a time, and a sampled question's 5 samples together (Anthropic: one,
  then the other four), so a server on this computer may get up to 8 × 5
  requests at once. A Hugging Face endpoint that is still loading (503) is
  waited for: up to 4 attempts, each waiting what the reply says, at most
  20 s. OpenAI's reasoning models are handled: a 400 that refuses
  `max_tokens` or `temperature` is sent again with `max_completion_tokens`
  (16, then 256 once a model spent all 16 reasoning) and no `temperature`,
  and a 400 on log-probabilities is asked once more with 5 alternatives
  before the adapter samples. What a server refused for a model (those two
  parameters, more than 5 alternatives) is remembered by the process for an
  hour, for every client of it. A model whose one token is no option label,
  with almost no mass on any, fails with "the model did not answer with a
  single option label; a reasoning/thinking model needs a larger budget or a
  non-thinking variant". The client's retry budget holds
  for every adapter: the `api_auto` surface and the `retry` surface's triage retry nothing,
  the org decider once. For a provider that samples or takes one question
  per request, the org decider waits 30 s instead of 10 s and the HIL node's
  `auto_decide` gives each item its own 30 s, one item's failure leaving only
  that item for a person.
- **Doctrine exception.** Text generation goes to local agent runtimes
  through monomind (see "How AI works in mono-agent"); the only other AI
  services monoagent calls over HTTP are the decision provider and Hugging
  Face image generation, each with its own key. A decision provider is
  admitted only as non-generative: it may pick among options the code
  enumerates, never write field values, rationales or answers. An adapter
  may only return an option the question lists (`Client.Ask` validates every
  answer, for every provider); the `openai` adapter requests one token
  (`max_tokens: 1`) and the `anthropic` one an enum-only tool input, and
  both discard anything that is not an allowed label; no provider's text
  ever reaches a caller. Gates compare the top option's
  probability with a per-surface threshold; below it the surface does exactly
  what it did without Jev. Five surfaces lower a threshold a sampling
  provider cannot read (below, "Sampled thresholds").
- **Which provider answers.** The first that applies: the call's own
  (`provider` in a node's config, `jev@<provider>` in `applications.evaluate`'s
  `runtime`, the org decider's `--decider-provider`, `jev ask --provider`) →
  the profile's choice for that surface (`jev provider use <name> --surface
  S`, `jev enable S --provider <name>`; only the `jev enable` surfaces) →
  the machine default (`jev provider use <name>`) → `typesafe`. A choice that cannot be read, or that names a
  provider that does not exist, fails the call; it never falls back to
  another host.
- **Probabilities.** Every call records how its probabilities were obtained
  (`probability_kind` in `jev_usage`; `jev status` and `jev usage` show it):
  `native` (TypeSafe), `logprob` (a chat model's token log-probabilities
  over the allowed labels), `softmax` (`hf-zeroshot`: a forced softmax over
  the candidate labels; not calibrated), `sampled` (5 repeated answers, for
  a provider or model that returns no log-probabilities, such as Anthropic;
  a response is `sampled` when any of its questions was), or `none` (gated
  as 0, so it never passes a threshold above 0). Confidence and score values
  are computed in Go with Jev's formulas for every provider.
  **`logprob`, `softmax` and `sampled` numbers are not calibrated like
  Jev's**: chat models are overconfident and position-biased, and a
  threshold tuned on one model is a different bar on another. Set a
  surface's threshold again (`jev enable S --threshold`) after you change
  its provider.
- **A provider may understate its confidence, never overstate it**
  (`jev.Conservative` and `jev.SampledProbs` in `internal/jev/probmath.go`).
  Mass a model put on tokens that are no option is not renormalised away:
  the answer keeps only the raw mass it got, at both steps of a split
  choice, and the rest goes to the other options (an answer with less than
  half of the mass on the labels is refused). Fewer than two log-probability
  alternatives is not evidence: the adapter samples instead. Samples are
  add-one smoothed over the samples asked, p = (count + 1) / (asked +
  options), a sample that named no option counting toward the samples asked
  and toward no option (fewer than 3 valid of 5 is an error). So five
  agreeing answers read 6/7 ≈ 0.857 on two options and 0.75 on three, and
  outside the five surfaces below a `sampled` provider never reaches HIL's
  0.9, `asks`' 0.9 or the org decider's 0.8 at level mid (three verdicts:
  approve, deny, escalate): there it only suggests, and the org decider hands
  every such item to its model decider. Score answers from a sampled
  provider are pulled toward the middle level. `people_links` records a
  permanent "not the same" only from a `native` or `logprob` answer; a
  `sampled` or `softmax` one leaves the pair to be asked again.
- **Sampled thresholds** (`jevconf.GateThreshold`,
  `internal/jev/jevconf/sampled.go`). On the low-risk surfaces, and only
  there, a sampled answer is compared with min(the configured threshold, what
  a unanimous result reads on that question: (n+1)/(n+k) for n = 5 samples
  and k options; for a choice split over several requests, the product over
  the requests on the way to the answer). Five agreeing answers therefore
  pass any threshold there, and anything less passes only a threshold it
  reaches on its own. The bar falls as options grow: 0.3 on 15. A threshold a
  sample can reach is unchanged, as is every `native`, `logprob`, `softmax`
  and `none` answer, and a split choice with any request read from
  log-probabilities.

  | Lowered | What it can do |
  |---|---|
  | `inbox` | stores an intent label on a message |
  | `capture` | suggests where to file a captured page; nothing is routed by itself |
  | `people_links` | stores a suggested link (a permanent dismissal stays `native`/`logprob` only) |
  | `retry` | stops or delays a retry of a failed node |
  | `api_auto` | takes the picked model, among those the server serves |

  Everything else compares with the configured threshold: HIL `auto_decide`
  (`approve_above` and `reject_above`), the org decider at every level,
  `asks`, `action_fallback` (the browser actions' fallback, record replay and
  the social bots' element pick), `people_review`, the `ai.choose`,
  `ai.decide`, `browser.jev` (plain and vault values) and
  `applications.evaluate` nodes, and any surface added later. `ai.choose` and
  `ai.decide` stay as configured because a routed branch may lead to a send,
  which a node cannot tell. A surface gets the lowering only by being added
  to the list in `sampled.go`; the tests beside it pin the list and every
  caller.
- **Cost shape.** TypeSafe answers many questions in one request; an
  `openai` provider makes one request per question (two or more for a large
  choice, five times as many when it samples) and
  an `anthropic` one 5 per question. `browser.jev` is the
  heavy case (several questions per step). `jev usage` shows calls, tokens
  and estimated USD by surface and provider; `--usd-per-mtok-in` /
  `--usd-per-mtok-out` on `jev provider add` price a provider that reports no
  cost.
- **Nodes and the decider.** `ai.choose`, `ai.decide`, `browser.jev` and the HIL node's
  `auto_decide` take an optional `provider` config field (default: the
  resolution above). With a provider other than TypeSafe a node's `api_key`
  is ignored (never sent: it goes only to TypeSafe), and its `model` is
  passed to that provider only when the node also names the provider itself
  (`provider`, or `jev@<provider>:<model>`), and a `jev-…` model never is;
  a provider the node inherits (the surface's, the default) answers with its
  record's model, so a model field an agent wrote cannot pick the vendor
  behind a router. `applications.evaluate` takes `runtime: "jev@<provider>"`
  or `"jev@<provider>:<model>"` (`"jev"` / `"jev:<model>"` keep working).
  `ai.decide` asks one typed question per item. Config: `kind` (`noul`,
  `score` or `choice`), `question` (required), `input` and `fields` (what
  of the item is sent), `criteria_true` / `criteria_false` (noul),
  `levels` (score: 2 to 10, lowest first), `options` (choice: 2 to 255, `{id:
  description}` or a list), `min_confidence` (default 0.6), `provider`,
  `model`; no `api_key`. Handles: noul `yes` / `no`, score `level_<i>`,
  choice the option ids, and `low_confidence` for an answer below
  `min_confidence`. Each item gets `decision: {kind, provider, model,
  probability_kind, answer, probabilities, confidence (choice, score), score
  (score), handle, probability, low_confidence}`. It is a read-only node, but
  it sends its input to the active provider. Its configuration is refused
  before any item is asked when that provider does not answer its `kind`, or
  takes fewer choice options than the node has (`max_choice_options`; 0 is
  no limit). The org decider: `org autonomy set --decider jev
  --decider-provider <name>` (see "Orgs, automations, and autonomy").
- **No provider on another host from a run an AI started or wrote.**
  `ai.choose`, `ai.decide` and the HIL node's `auto_decide` are read-only in
  an org grant (`internal/orggrant`, which cannot see which provider a node
  resolves to), so at run time they refuse a decision provider on another
  host (`decisionclient.ErrRemoteFromAIRun`: `a decision provider on another
  host is not used from a run an AI started or wrote`) when an org started
  the run (its granted tool call, message, event or node), the workflow is
  one you have not approved, an AI wrote the step (its secret reads are
  refused), or the step runs under agent access. TypeSafe and a provider on
  this computer are not refused; run the workflow yourself to use another.
- **Provider errors.** An adapter's error carries the HTTP status and, when
  the body holds one, a short error code (`openaicompat: HTTP 401
  (invalid_api_key)`), never other text of the response. Where it is stored
  for agents and people to read (an org decision's rationale, a
  Human-in-Loop item's `auto_decide_skipped`), the error of a provider other
  than TypeSafe keeps only its class: `timeout`, `canceled`, `refused`, `no
  key`, `unsupported`, `invalid answer`, `HTTP <status>` or `error` (`jev:
  decision provider "local" did not answer (timeout)`). TypeSafe's text is
  as before.
- **Stored labels.** What a provider other than TypeSafe answered is
  labelled `jev:<provider>/<model>` (an org decision's resolver,
  `person_links.source`, a HIL item's `decided_by`), `<provider>/<model>` (the
  `model` of a stored suggestion) and `jev@<provider>:<model>`
  (`application_evaluations.runtime`), each with the model the provider
  actually used; with no model known the label is the provider's name alone
  (`jev:<provider>`). TypeSafe's keep `jev:<model>`, `<model>` and
  `jev:<model>`.
- **`jev key test`, and `jev models` without `--provider`,** always mean
  TypeSafe, whichever provider is the default; `jev models --provider
  <name>` lists another provider's models (exit 3 with "cannot list its
  models" for one that cannot).
- **Opt-in per surface, per profile.** Every implicit surface
  (`action_fallback`, `hil`, `people_review`, `capture`, `inbox`,
  `people_links`, `asks`, `retry`, `api_auto`) is off until enabled. `enable` prints what
  that surface sends and to which host, and asks (or needs `--yes` when stdin
  is not a terminal; `enable --json` prints the same document as before, the
  provider and host go to stderr). Making a provider that is not on this
  machine the default (`typesafe` included) always prints what follows the
  default and asks, even when nothing is listed: every enabled surface that
  follows it, in every profile, with what it sends; every org decider of
  kind jev with no provider of its own (`org decider of <profile>/<org>`);
  and one line each for every workflow node that uses a decision model
  without naming a provider and for dynamic-org coder chats (surface
  `dynorg`). Choosing a provider for an enabled surface asks for that
  surface. `jev provider add` over an existing name asks when the host
  changes ("its host changes from A to B"), or when a provider in use (the
  default, a surface's choice, an org decider's) changes kind, base URL or
  key entry. `--yes` answers the question; with `--json`, or with no
  terminal on stdin, it is not asked and the command exits 3 without
  `--yes`. Workflow
  nodes that use Jev (`ai.choose`, `ai.decide`, `browser.jev`) opt in by
  being used; the org decider opts in through its own autonomy config.
- **Capability checks.** `jev provider use <name> --surface S` and `jev
  enable S --provider <name>` refuse a provider whose probed question kinds
  lack one S asks (`provider "x" does not answer score questions, which
  surface hil asks`); a provider not probed yet passes. `hil` asks choice
  and score, `inbox` choice and noul, `people_links` noul, and
  `action_fallback`, `people_review`, `capture`, `asks`, `retry`,
  `api_auto`, `decider` and `dynorg` choice (`jevconf.SurfaceKinds`). The
  org decider refuses a provider that does not answer choice.
- **Deliberate exceptions to "off means unchanged"** (bug fixes that ship
  with this work and apply with Jev off too): workflow retries no longer
  re-run a paused Human-in-Loop node, invalid configuration, a cancelled run
  or an error wrapped with `workflow.Permanent`; and in social builds a
  LinkedIn like with a named reaction that is missing from the menu fails
  instead of silently clicking plain Like (an unknown reaction name is an
  error).
- **TypeSafe key** (`jev key …` manages it, whatever the default provider):
  the machine-wide vault entry `typesafe`, shared by every profile (a
  key still held in a profile's vault works as a fallback; `jev key adopt`
  copies it to the machine vault), else `TYPESAFE_API_KEY`
  (`TYPESAFE_DEFAULT_MODEL` overrides the model). `doctor` reports it as
  `jev.key`, skipped when another provider is the default and no TypeSafe
  key is set; `jev.api` (`--deep`) checks the default provider, whichever it
  is.
- **Providers are the operator's.** Only the operator's own terminal may add,
  remove or choose a provider (`jev provider add|remove|use`, `jev enable
  --provider`); an agent, the chat, a
  workflow run or an unapproved step is refused (`ErrOperatorOnly` in
  `internal/jev/jevconf/provider.go`). A record binds a name
  (`[a-z0-9-]{1,32}`; `typesafe` is reserved and cannot be redefined or
  removed), a kind, a `base_url` and a `secret_name`. `base_url` must be
  https, or http only to localhost, 127.0.0.1 or [::1] (http to a LAN host is
  refused), with no credentials, query or fragment. The record is checked
  when it is saved and again whenever its client is built (the settings
  table is plaintext). `remove` is refused while the provider is the machine
  default, any profile's choice for a surface, or an org's jev decider
  provider: choose another there first. It deletes the provider's
  `decision-<name>` vault entry too, unless another provider uses it; an
  entry named with `--secret-name` is kept.
- **Keyless only on this computer.** A provider with no `secret_name` must
  have a `base_url` on localhost, 127.0.0.1 or [::1]: `add` refuses a
  keyless provider on another host, and so does building its client (`a
  provider on another host needs a key`).
- **A provider's key goes only to its own host.** It is read only from the
  machine-vault entry its record names (`secret_name`: `decision-<name>`
  when `add --key-stdin` stores it, or an existing entry named with
  `--secret-name`; empty = keyless), never from a profile's
  vault, the environment or a step. A
  node's own `api_key` is ignored with a provider other than TypeSafe, and
  `jevconf` refuses an explicit key for one (`a step's api_key goes only to
  TypeSafe`). `secret_name` may not name the
  TypeSafe key, and one vault entry cannot be the key of providers on two
  different hosts. The read is gated like the TypeSafe key's (below). A
  missing key is `jev.ErrNoAPIKey` for every provider, so a surface that
  treats a missing key as off does so whatever the provider. Adapters send
  through `jev.KeyedHTTPClient`: no proxy, no credentials on a redirect to
  another host (a test pins every adapter to it).
- **A key is bound to the host it was added for.** `add --key-stdin`
  records the origin (scheme, host and port) in the encrypted vault entry
  next to the key. Each time a client is built the key is refused when
  another record names the same vault entry at a different origin, or when
  the entry records an origin other than its record's (a record's own host
  edited in place in the settings table after the key was added with
  `--key-stdin`). Replacing a provider's host with `add` moves the binding
  after the consent above. Not covered: an entry named with `--secret-name`
  (it records no origin), the TypeSafe entry, and a process that can write
  the SQLite file itself, which can rewrite the vault rows too. These
  checks are defence in depth, not a guarantee.
- **The key goes where `jevconf` says, nowhere else.** Every user of a
  decision client builds it with `jevconf.NewClient`, `NewClientFor`,
  `ResolveClient` or `ResolveProviderClient` (which derive the key's source
  themselves); never `jev.NewClient`, `jev.NewBackendClient`, a `jev.Client`
  literal, `jevconf.ResolveKey` for a send, or `TYPESAFE_BASE_URL` directly
  (`source_pin_test.go` in `internal/jev/jevconf` reads the syntax, import
  aliases included, and fails for a caller that does). The lookup of the stored
  key is a secret read like `@secret:typesafe`: refused in an unapproved step,
  and under agent access checked against the grant (fail closed) and audited.
  A stored key (vault, profile vault, a step's own `api_key`) is sent only to
  `jev.DefaultBaseURL`. `TYPESAFE_BASE_URL` pairs only with `TYPESAFE_API_KEY`,
  only for the operator's own terminal, and only as https (http only to
  localhost, 127.0.0.1 or [::1]; http to a LAN host is refused). Set in any
  other case it is an **error** (`TYPESAFE_BASE_URL ignored: it pairs only with
  TYPESAFE_API_KEY from your own terminal`), never a silent send to the
  default host. The keyed client uses no proxy (`HTTP_PROXY` is not read);
  `SSL_CERT_FILE` / `SSL_CERT_DIR` still extend the system roots (the standard
  library offers no way to ignore them).

```bash
printf '%s' "$KEY" | monoagentcli jev key set          # or: Settings › TypeSafe Jev in the app
monoagentcli --profile work --json jev status               # provider, key source (never the key), model, surfaces + thresholds; provider_key_source/provider_error for another default, provider_pinned per surface
monoagentcli --profile work jev enable hil [--threshold 0.9] [--yes]
monoagentcli --profile work jev disable hil                 # today's behaviour returns immediately
monoagentcli --profile work --json jev usage --since 7d     # calls, failures, tokens, est. USD by surface and provider
monoagentcli --profile work jev ask --request req.json      # raw {state, questions, model?}; recorded as surface "cli"
monoagentcli --profile work jev models

# Decision providers (machine-wide: add, use, remove; per profile: list, probe, --surface)
monoagentcli jev provider add local --kind openai --base-url http://localhost:11434/v1 --model <model>   # keyless; probes unless --no-probe
printf '%s' "$KEY" | monoagentcli jev provider add router --kind openai --base-url https://openrouter.ai/api/v1 \
  --model <model> --key-stdin [--usd-per-mtok-in X --usd-per-mtok-out Y] [--yes]   # key in vault entry decision-router, bound to its host; --yes replaces a saved one without asking
monoagentcli --profile work --json jev provider list        # default, each provider's kind, host, model, key_set, caps
monoagentcli --profile work jev provider probe local        # kinds it answers, probability kind, latency
monoagentcli jev provider use router [--yes]                # machine default; a host not on this machine first lists what follows the default and asks; `use typesafe` restores
monoagentcli --profile work jev provider use router --surface hil [--yes]   # one surface of this profile (`jev enable` surfaces only; --profile is required)
monoagentcli --profile work jev provider use --surface hil --clear [--yes]   # the surface follows the machine default again
monoagentcli --profile work jev enable inbox --provider local       # same, then enables it (egress names the host)
monoagentcli --profile work jev ask --provider local --request req.json   # without --provider: the machine default
monoagentcli --profile work jev models --provider local     # without --provider: TypeSafe's, as `jev key test`
monoagentcli jev provider remove local                      # refused while it is a default, a surface's or an org decider's choice
```

Every call is recorded in `jev_usage` (counts only, no content; with the
provider, the probability kind, output tokens and cost when known). **Tests
never reach the network**: use `internal/jev/jevtest` (scripted fake server,
and `NewFakeBackend` for a provider); adapters are tested against `httptest`
fakes of each wire format; real-API tests are opt-in via env like
`browserjev/e2e_test.go`.

## Profiles

Everything (workflows, connections, people, secrets, HIL queue) is scoped
to a profile, and every command that acts on a profile takes an explicit
`--profile <id|name>`. There is no active profile and no `default` fallback: you name the profile on
each call. `profile list` shows the ids and names.

```bash
monoagentcli profile list                      # find the id or name
monoagentcli --profile work workflow list      # a scoped command names its profile
```

Machine-wide commands need no `--profile`: `version`, `update`, `config`,
`message-template`, `agent`, `account`, `db`, `node list|schema`,
`api config show|set|unset`, `profile list|create|get`, `mcp`, `daemon`, `httpapi`, `ref` and a few more (the list is
`internal/cli/profilegate/classes.go`). Any command not on that list is scoped.

A scoped command run without `--profile` exits 3 with `pass --profile
<id|name>` and the list of profiles. Always pass `--profile`; the examples here
do.

The MCP server and the HTTP API work the same way. The MCP server holds no
profile: each profile-scoped tool takes a required `profile` argument (see
[MCP server](#mcp-server)). The HTTP API puts the profile in the path,
`/profiles/{profile}/...` (see [HTTP API](#http-api)). `daemon` and `httpapi`
serve every profile and need no `--profile`; `daemon --profile` is a deprecated
no-op. The desktop app and the Chrome extension each keep their own profile
selector as UI state and always send the profile explicitly.

A workflow saved under one profile cannot run under another — if a run
fails with "workflow belongs to a different profile", check
`profile list` instead of recreating the workflow. Read
`monoagentcli ref connections` before writing anything that touches
profiles or credentials.

## Applications

`monoagentcli --profile P application …` tracks job and tender applications. Statuses:
`pending`, `awaiting_submit` (the form is filled, the human presses submit), `needs_you` (the
fill stopped on something only the human can do), `applied`, `rejected`, `cancelled`; every
change is logged in the status history. `applied` is reached only through `application send`.

- `application show <id> --json --assets` (`get` is the same command) adds an `assets` object:
  `posting` (url, capturedText, capturedAt, deadline), `documents` (the profile documents of this
  application plus linked ones; `attached` is true for the linked ones), `fill`, `people`,
  `messages`, `tasks`, `task` (the running aitask or `null`) and `links`.
- `application link add|remove|list <id> --kind person|message|task|document|capture --ref ID`
  ties things to an application; the same link twice is one link.
- `application fill record <id> --status filling|filled|needs_you|submitted [--screenshot FILE]
  [--note T] [--fields-json FILE]` replaces the last fill record; `application fill show <id>`
  prints it (`status` is `none` before any). The screenshot must be a file inside the profile
  folder; field values are capped (4000 bytes) and a value that looks like a secret is stored as
  `[redacted]`. `--fields-json` holds `[{"label","value","source","generated"}]`.
- `application fill start <id> [--runtime R]` (operator-only, like `aitask submit`) hands the
  application to an `application-apply` coder task (internal/applyfill): it opens the posting's
  form in the user's browser and fills the visible fields from the profile facts, then stops. It is
  given three kinds of context and nothing else: `posting` (the captured posting text), `facts` (the
  Info values the form fill uses, without ID, bank or card numbers) and `document` (the files of
  THIS application). It never clicks submit, never fills hidden fields, passwords, card numbers or
  one-time codes (the same vetting as the extension's form fill; a result that lists one is
  dropped), and stops with `needs_you` on a login wall or CAPTCHA. One open task per application;
  the task's conversation is linked as the application's `conversation`; the fill record is
  `filling` until the task completes. When coder mode is off it fails with `coder_disabled` and
  `"fallback":"oneshot"`. `application fill sync <id>` records a completed task's validated result
  (fill record; status `awaiting_submit` for filled, `needs_you`) and is safe to repeat; a
  completion hook calls the same `applyfill.Finalize`. Nothing here sets `applied`: only
  `application send` does.
- The `application-apply` task is **confined, not a full-access coder turn**, because its input is a job posting and a form page
  written by strangers. Every turn of its conversation (first and follow-ups, operator-run only) runs on the claude runtime
  with monomind's scoped access (no `--access full`, no settings sources, no tools), Bash limited to
  `monoagentcli --profile P browser <open|navigate|reload|tabs|a11y|screenshot|wait|click|type|press|fill|upload>` and
  `monoagentcli --profile P aitask complete|fail` (one literal command, no chaining), and a private working folder with read-only
  copies of that task's context. On another runtime it is refused (`confinement_unenforceable`), and without a context snapshot
  it is refused (`context_snapshot_failed`). Its browser kind is `apply`, taken from the task row, never from a flag or the
  environment, so the `coder` level never applies to it.
- **Parking.** A finished fill may name the tab it left open (`tabId`, `origin` in its result). `Finalize` checks the claim against
  `browser tabs` as the operator sees them (the tab exists, sits in an agent group "Coder · ...", stands on the claimed web origin,
  belongs to no other application) before it binds the tab in `application_tabs` (migration 117) as `parked`; a claim that fails is
  not believed and is noted on the fill. The browser keeps no redirect chain, so a redirect target is the tab's own current origin.
  A parked tab is refused to every agent (`ParkedTabError` in `internal/browserctl/park_guard.go`, on every tab selection); the
  agent never closes it and never submits. The person submits in the tab.
  - `application fill queue [id...|--pending] [--max-parked N] [--runtime R]` (operator-only, a foreground loop, Ctrl-C stops it)
    fills the named pending or needs_you applications in turn, each as the confined `application-apply` task. At most N fills
    run or wait for your submit at once (config `applications.max_parked`, operator-only, 1 to 10, default 3; the flag overrides
    it for one run); a tab frees its slot when its application is sent, rejected or cancelled, or its tab is gone. A `needs_you`
    result or a task that ended without one parks that application as `needs_you` with the reason and the queue moves on.
  - `application fill resume <id>` (operator-only) starts a new task for an application whose tab is parked or lost and binds the
    tab to that task alone (`active`): no other task can act on it. `application fill sweep` (operator-only) reconciles the
    bindings with `browser tabs`: a tab that is gone turns its application into `needs_you` with "Reopen and refill"; a tab of a
    finished application is closed. `application fill tab <id>` shows the binding and `submitObservedAt`.
  - Submit detection: the extension (`chrome-extension/submit_observe.js`) tells the bridge `form.submit_observed {tab_id, origin,
    url}` only for a trusted `submit` event in the top frame of an agent-group tab that follows a real user gesture (a trusted click
    on the form's own submit control, or Enter inside it, within 3 s) and was not cancelled by the page, and then only when a
    same-tab navigation follows within 10 s. A page's own `requestSubmit()`, a cancelled submit, a form that is merely hidden and a
    page that only says "submitted" report nothing. The bridge matches the tab and origin to a parked application and records
    `application_fills.submit_observed_at`. That is a hint to ask the person ("Looks submitted - confirm"); the status stays
    `awaiting_submit` and `applied` is only ever `application send`.
- Browser permissions have a kind `apply` (`browser permissions set apply <level>`, operator-only):
  default `ask`, per-site allow rules apply, and it can never be `full-no-approvals`, so a submit
  on a non-local site always waits for a person (a HIL item). `application apply` itself still fills
  and submits nothing.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 0 | run paused at a HIL node — status `WAITING` (paused for human review); the output carries a `hint` field pointing at `hil list` |
| 1 | general error — also the exit for a run that ends `CANCELLED`, and for a run that ends `SUCCESS_WITH_ERRORS` with no successful step (every non-trigger node failed; a partial success still exits 0) |
| 2 | not found (workflow, node type, HIL item, secret name, …). Includes `hil approve`/`hil reject`, `secret rm`/`secret update`, and `workflow delete` on unknown ids |
| 3 | invalid input / validation failure — including a flag the parser refuses (an unknown flag, a value that does not parse) and an unknown subcommand, in every command group (`{"error","code":"invalid_input"}` with `--json`) |
| 4 | auth or connection failure — including `login_required`: no valid monoes.me sign-in (see [monoes.me account](#monoesme-account)) |
| 5 | `chat history delete` did not delete (a process the conversation's turns started could not be stopped; `survivors_remain`, listed under `survivors`), or `chat history set-access` lowered the level but a process the conversation's turns started could not be stopped (`survivors_remain`; the JSON lists each under `lowered.survivors` with its pid, command and reason) |
| 6 | `chat history set-access --expect L` found the conversation no longer at level L: `access_changed`, `current` is the real level, nothing was changed |
| 7 | `update` installed the release but the daemon is down: its restart left no daemon running and a rollback did not bring one back (`--check` and `--app` still exit 0; `update --app --json` carries the outcome under `daemon`) |
| 8 | `doomsday stop` stopped the run (its first line is the verdict) but could not end every session of the run or write the chat message: the lines after it say which; run `doomsday stop` again to finish (it exits 0 once done) |

Branch on these instead of parsing stderr.

With `--json`, every command prints a failure as one JSON object on stdout
(human text, if any, goes to stderr) with the same exit code; it may add a
`"hint"` with the next step. A classified failure's `{"error"}` object also carries a
`"code"`: `not_found` (2), `invalid_input` (3), `auth_or_connection` (4),
or `agent_not_setup` — the AI agent is not set up (monomind missing or
unusable, no runtime installed, the requested runtime missing or unknown,
or the runtime not logged in); its exit code is the failure's own. A plain
error (exit 1) prints `{"error"}` alone. `agent_not_setup` also appears as
`code` on a chat turn's `turn.finished` event, and as an `[agent_not_setup]`
marker at the end of a workflow run's stored error (`agent.ask`,
`browser.jev`'s text helper, `org.run`). The desktop app answers it with a
link to its AI agents page. Classification: `internal/monomind.IsAgentNotSetup`.

## Building from source

```bash
go build ./cmd/monoagentcli        # default build (includes the social platform nodes)
go build -tags nosocial ./cmd/monoagentcli # opt-out: no Instagram/LinkedIn/X/TikTok/Hacker News/Product Hunt nodes
go test ./...                      # tests, no Chrome required
go vet ./...
gofmt -l .
```

The desktop GUI (`wails-app/`) is optional and needs the Wails toolchain;
the CLI is fully usable without it. State always lives in `~/.monoagent/`
regardless of where the binary runs from.

A build you make runs the real gate. For development and CI, build the real
binary with `-tags devaccount` (`go build -tags devaccount -o /tmp/monoagentcli
./cmd/monoagentcli`): it also trusts a development signing key, lets the gate
honor `MONOES_BASE_URL`, so a fake monoes.me can sign you in, and reads
`MONOAGENT_DEV_ENFORCE_FROM` (an RFC 3339 time), so that a test can force the warn
period (`2999-01-01T00:00:00Z`: nothing locks) or enforcement (a past date); it
never relaxes anything, and a default build does not read it. Releases never carry
the tag, and the release workflow fails if a shipped binary lists it. Unit tests
need no tag: `accounttest.Install` and `account.SetTrustedKeysForTest` swap the
keys and the clock, and panic outside a test binary.

### Runtime environment variables

| Variable | Effect |
|---|---|
| `MONOAGENT_WEBHOOK_ADDR` | Bind address (`host:port`) for the webhook trigger server. Default `127.0.0.1:9321` (loopback only, plain HTTP). Override it under Docker/VMs so published ports actually forward — any non-loopback bind is always served over TLS (see [SECURITY.md](SECURITY.md#webhook-trigger-surface)), never plaintext. |
| `MONOAGENT_WEBHOOK_TLS_CERT` / `MONOAGENT_WEBHOOK_TLS_KEY` | Explicit TLS certificate/key file paths for a non-loopback webhook bind. Both or neither — setting only one is a startup error. Default: unset — a non-loopback bind auto-generates and caches a self-signed certificate under `~/.monoagent/webhook-tls/` instead. |
| `MONOAGENT_WEBHOOK_ALLOWED_ORIGINS` | Comma-separated CORS allowlist for the webhook server. Default: unset — no CORS headers are sent. |
| `MONOAGENT_API_V1_ADDR` | Bind address (`host:port`) of the OpenAI-compatible API's dedicated listener (`--v1-addr` wins). It serves only `/v1` and `/health`, and any non-loopback bind is served only over TLS. Default: unset — no dedicated listener; `/v1` is served on the main HTTP API listener when that is loopback. |
| `MONOAGENT_API_TLS_CERT` / `MONOAGENT_API_TLS_KEY` | Explicit TLS certificate/key file paths for the `--v1-addr` listener; when set they also make a loopback bind speak TLS. Both or neither: setting only one, or a pair that cannot be loaded, stops `httpapi` at startup, while `daemon` only prints a warning and serves no dedicated listener. Default: unset — a non-loopback bind auto-generates and caches a self-signed certificate under `~/.monoagent/api-tls/`, and a loopback bind is plain HTTP. |
| `MONOAGENT_API_CONFINEMENT` | Strongest runtime class the OpenAI-compatible API serves: `chat-only`, `sandboxed` or `any` (`--confinement` wins). One value for every listener of the process, the loopback main one included. Default: unset — `any` on a loopback listener, `chat-only` on any other. |
| `MONOAGENT_API_CONTEXT_CONFINEMENT` | Strongest runtime class a key created with `--context` may use on the OpenAI-compatible API: `chat-only`, `sandboxed` or `any` (`--context-confinement` wins). Never above the listener's own confinement. Default: unset — `chat-only`, because the knowledge such a key adds includes captured web pages nobody vetted. |
| `MONOAGENT_API_AUTO_CONFINEMENT` | Strongest runtime class the `auto` model of the OpenAI-compatible API may pick: `chat-only`, `sandboxed` or `any` (`--auto-confinement` wins). Never above the listener's own confinement, nor a `--context` key's cap. Default: unset — `chat-only`, because a prompt can steer which model Jev picks and its author need not hold the key. |
| `MONOAGENT_API_IMAGE_RUNTIMES` | Runtimes whose models can generate images on the OpenAI-compatible API (`POST /v1/images/generations`), comma-separated runtime ids in the order "the first installed one" is looked for (`agy` means `antigravity`; case and spaces do not matter). A runtime that runs as chat-only cannot make images however it is listed. `none` switches image generation off: no model gets the `image` capability and every image request says it is switched off. A bad value stops `httpapi` and `daemon` at start. Default: unset — `codex,antigravity`. |
| `MONOAGENT_API_TOOL_RUNTIMES` | Runtimes that serve tool calling on the OpenAI-compatible API (`tools` on `POST /v1/chat/completions`), comma-separated runtime ids (`agy` means `antigravity`; case and spaces do not matter). A model of a listed runtime that is not chat-only is served only where monomind can run it read-only (`agent-exec-access-read`, and `read` among the runtime's access modes). A request for tools on any other model is 400 `unsupported_parameter`. `none` switches tool calling off: no model gets the `tools` capability and every request that declares tools says it is switched off. A bad value stops `httpapi` and `daemon` at start. Default: unset — `claude,codex`. |
| `MONOAGENT_API_MAX_CONCURRENT` | How many OpenAI-compatible API turns may run at once, from 1 to 64; more get 429 (`--max-concurrent` wins). Default: unset — 4. |
| `MONOAGENT_API_TURN_TIMEOUT` | Wall-clock cap of one OpenAI-compatible API turn: a duration of at least `10s`, such as `15m`. Default: unset — 10 minutes. |
| `MONOAGENT_ALLOW_FILE_KEYRING` | Set to `1` to allow the file-based keyring fallback when no OS keyring exists (see [Secrets](#secrets)). Default: unset — `secret add` and `account login` fail closed on machines without a keyring. |
| `MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE` | Path to a chmod-600 file whose first line is the file-keyring passphrase — the non-interactive source for the desktop app and services (a path, never the passphrase itself). Default: unset — use `~/.monoagent/keyring-passphrase` when `secret keyring set-passphrase` wrote one, else prompt on stdin, or on `/dev/tty` when stdin carries the command's input. |
| `MONOAGENT_ALLOW_ENV_TEMPLATES` | Set to `1` to let `{{ $env.* }}` template expressions read OS environment variables (see `ref expressions`). Default: unset — `$env` references resolve to empty. |
| `MONOAGENT_CRASH_REPORT` | Set to `1` to allow crash reports to be filed to GitHub (also requires the `monomind` CLI on `PATH`). Default: unset — crash reports stay in local files under `~/.monoagent/crashes/`. |
| `MONOAGENT_EXTENSION_PORT` | Bind-port override for the browser-extension bridge server, which commands then use instead of the default ports. Default: unset — 9222, then 9323. Honoured only for the operator's own terminal. In a marked or in-turn process (an agent's, a run's) a value of `9222` or `9323` is ignored with a warning; any other value is refused, and the process then neither binds nor dials any bridge, so it can never reach the user's bridge in place of the one it named: `extension serve`, `status`, `browsers` and the binding commands exit 3; commands that drive the browser (`browser`, `capture page`, `login`, `node run`, browser steps of a workflow) fail with the refusal; the daemon warns and runs without a bridge; `doctor` skips the bridge checks and says why; `summary` (`services.bridge_skipped`), `profile context` (extension status `not_checked`) and `update` report that the bridge was not checked. The client sends the relay token only to a bridge that proves it holds it, and refuses an older bridge that cannot (restart it; SECURITY.md). |
| `MONOAGENT_SUMMARY_RUNTIME` | Agent runtime the extension bridge uses to write `summary.md` for captures saved with "Save page summary" / "Save video summary" (`extension serve --summary-runtime` wins over it). This is the default: a capture can name its own installed runtime and model (the side panel's "AI for summaries" picker, or `capture page --summary-runtime/--summary-model`), and `summary.json` records the pair used. `off` disables summaries; each capture that asked then records why in `summary.json`. Default: unset — `claude`. |
| `MONOES_BASE_URL` | monoes.me host for the `library` commands. Default: unset — `https://monoes.me`. Plain `http` is accepted only for a loopback host (a local dev server). A default build refuses to sign in to any other host; that needs `-tags devaccount`. A default build's sign-in, refresh and first-run adoption always go to `https://monoes.me` (spec D24). |
| `MONOAGENT_DEV_ENFORCE_FROM` | Forces the warn period (a future date such as `2999-01-01T00:00:00Z`) or enforcement (a past date) for a test: an RFC 3339 time. Read only by a `-tags devaccount` build; a default build does not read it, so it never relaxes anything. Default: unset — the date compiled into the binary (2026-10-11 UTC). |
| `MONOMIND_BIN` | Path to the `monomind` binary; checked before `PATH` and the other install locations (see [How AI works in mono-agent](#how-ai-works-in-mono-agent)). Default: unset — discovered. |
| `MONOAGENT_AI_RUNTIME` | Agent runtime `ai.extract_page` uses to generate selectors. Default: unset — the first installed runtime, `claude` first. |
| `MONOAGENT_ACTOR` | The agent's name for the task board's agent commands (`task next --claim`, `claim`, `comment`, `finish`, `release`) when `--as` is not given (`--as` wins). Setting it also makes the caller an agent, so the operator-only commands (`board` and `approve` unless delegated, `edit`, `move`, `archive`, `unarchive`, `add --ready`, `agents allow`, `agents deny`) refuse it. Set but blank, a value of only spaces, it counts as an agent without a name, like a blank `--as` (an empty value counts as unset). Default: unset — a caller with no `--as`, no `MONOAGENT_ACTOR` and no agent-context variable such as `CLAUDECODE` is the operator. |
| `MONOAGENT_DEBUG` | Set to any non-empty value to enable verbose browser-adapter logging. Default: unset. |
| `MONOAGENTCLI_BIN` | Path override for the `monoagentcli` binary the desktop GUI (`wails-app/`) shells out to. Default: unset — resolved relative to the GUI binary. Honoured only for a regular file owned by the current user and not group- or world-writable (Windows: any existing file); otherwise it is ignored and the normal lookup runs. |
| `CHROME_USER_DATA_DIR` | Overrides the Chrome profile directory used for browser automation. Default: unset — a dedicated Mono Agent profile under `~/.monoagent/`. |

The ten `MONOAGENT_API_*` settings above (`V1_ADDR`, `TLS_CERT` and `TLS_KEY`, the three `*CONFINEMENT`, `IMAGE_RUNTIMES`, `TOOL_RUNTIMES`, `MAX_CONCURRENT`, `TURN_TIMEOUT`) can also be saved in the database with `monoagentcli api config set`: a variable that is set (not empty) still wins over a saved value, and a flag over both; the default is what is used when none of the three gives one. See **Server settings** under [OpenAI-compatible API](#openai-compatible-api-v1).

### UI style guide: form controls

The GUI (`wails-app/frontend`) runs in WebKitGTK on Linux. There, a
`<select>` whose `appearance` is not reset renders as a light native GTK
combo box and ignores the page's colours. To keep every control dark:

- **Selects get their look from the global `select` rule** in
  `src/index.css`: appearance reset, `--elevated` fill, `--border`, the cyan
  chevron, hover, focus ring, dimmed `:disabled`, and `color-scheme: dark`.
  A bare `<select>` with no class and no style is already correct.
  Inputs use the token classes (`.form-input`, `.search-input`).
- **Modifier classes** (on top of the base rule):
  - `.select-compact`: 10px, tight padding, for dense rows such as the chat
    runtime/model/effort row. Override `fontSize` inline if you need 11px.
  - `.form-select`: full width, form typography; use it inside `.form-group` forms.
  - `.filter-select`: the display face, for filter bars.
  - `select[multiple]` and `select[size]` list boxes drop the chevron
    automatically.
- **Never re-style the chrome inline.** Inline `style` on a select is for
  layout only (`flex`, `width`, `minWidth`, `maxWidth`, margins, `fontSize`).
  Don't set `appearance`, colours, borders, or the chevron there. If a new
  look is needed, add a modifier class next to the rule in `index.css`.
- **Never use the `background` shorthand** in an inline style on a form
  control, and don't spread a shared input style that contains one. Inline
  styles beat the stylesheet, and the shorthand resets `background-image`,
  so it wipes the chevron. Use `backgroundColor` if you really must.

`src/selectStyle.test.js` enforces this. It fails when a `<select>`'s
inline style (or a `const` style object it spreads) sets `appearance` or
`background`, or when `index.css` loses the global rule.

## Resource limits

Runs are capped to bound the blast radius of an imported or misbehaving
workflow:

- HTTP node bodies: 64 MB default (configurable).
- `core.code` nodes: 30 s default timeout (configurable via
  `timeout_seconds`), at most 10,000 returned items of 16 MB per item per
  execution; an engine-level memory ceiling is not yet enforced by the
  vendored JS runtime.
- `system.execute_command` output: 10 MB per channel (stdout and stderr).
- Stored outputs are persisted in full but display-truncated at 4 KB.

## Honesty box — what this tool will NOT help with

This is an own-accounts automation tool. It will not assist with:

- **Engagement farming** — fake likes/comments/views inflation, vote or
  review manipulation
- **Astroturfing** — manufacturing the appearance of grassroots support
- **Mass unsolicited outreach** — spam DMs, bulk cold messages to people
  who never asked for contact

Platform automation must follow the platform's terms and use the user's own
accounts. Human-in-the-loop approval is available (and strongly recommended)
for any outbound action. See `docs/USAGE_POLICY.md` for the full policy.

If a request falls into the above categories, decline it — no workaround
advice either.
## AI tasks

`monoagentcli --profile P aitask …` hands a goal to a coder conversation and gets a checked result back. The task is a
normal coder conversation (a bubble in the app); the code is `internal/aitask` and `internal/cli/aitask`.

```bash
monoagentcli --profile P aitask submit --kind generic --goal "…" [--context CLASS=PATH]… [--application ID] \
    [--access coding|workspace|qa] [--runtime R] [--budget-usd N] [--unattended] [--queue-only] --json
monoagentcli --profile P aitask status|result|wait|cancel <id> --json     # list [--kind K] [--application ID]
monoagentcli --profile P aitask kinds --json                              # read-only, anyone: what can be asked for
monoagentcli --profile P aitask complete <id> --result FILE               # the task's own session
monoagentcli --profile P aitask fail <id> --reason TEXT                   # the task's own session
```

- Task JSON: `{taskId, kind, conversationId, status, goal, createdAt, updatedAt, applicationId?, result?, error?}`;
  status is `queued`, `running`, `needs_user`, `complete`, `failed` or `cancelled`. A turn that ends without `complete`
  is `needs_user`, never success.
- The kind (`generic`; other packages add theirs with `aitask.Register`) fixes the prompt and the result schema.
  `complete` checks the file against it and refuses with `schema_invalid` and the reason, so the agent can fix it.
- `draft-reply` (`internal/aitask/kinds_draftreply.go`): a reply draft the person saves with `people messages compose --draft`;
  context is only text the user selected or pasted, never a thread; it cannot send (the result schema has no send field).
  `application-apply` and `draft-reply` (the kinds that read text a stranger wrote) run as confined, claude-only turns with no
  file tools and a fixed command allow-list (`confinedKind` / `confinedVerbs` in `internal/cli/chat/chat_apply.go`; `draft-reply`:
  only `aitask complete|fail`; a new confined kind is one line there). The kinds of `internal/aitaskkinds` are not confined by
  this layer. A confined turn ignores `coder set --default-access`, which only fills in `chat history create`. In a confined task's
  session the root refuses a `--profile` other than the task's or given twice, `--db-path`, `--config-dir`, `--output-dir`,
  `--log-file`, `--all-profiles` and `workflow validate --file`; the agent hands the result back with
  `aitask complete --result-json JSON` or `--result FILE` from the task's own work folder (any other path is refused); on every
  other kind the access level is the conversation's real level (below). A confined turn (first or follow-up)
  refuses to start (`confinement_unenforceable`, exit 3) on a monomind older than `monomind.MinConfinedMonomindVersion` (2.27.0),
  because the allow-list rests on monomind's shell scanner and older versions can be bypassed; the global minimum is unchanged.
- Access levels (`--access`, a kind's `DefaultAccess`): a confined kind keeps its confined profile whatever the level.
  Its conversation row is still created as a full-access coder conversation (`--mode coder`); the narrowing is applied per
  turn, keyed by the task, so a conversation of a confined kind that is resumed outside the task flow is not narrowed.
  Only a kind that is not confined has its conversation level set from the task's access: such a conversation is created at the level it asked for: `coding` -> `chat history create --access coding`,
  `workspace` -> `--access workspace`; `qa` has no read-only profile to run in outside a confined kind, so it is refused
  (`access_unenforceable`, no conversation made) instead of running with a shell. A kind's `MaxAccess` (default: its
  `DefaultAccess`) is the most a submit may ask for; a higher `--access` is refused (`access_above_kind`), a lower one is
  allowed, and the ceiling is part of the capabilities hash. `--unattended` with a full-access level is still refused.
  `start` checks the rule again, so a queued `qa` task of a kind that has since stopped being confined is refused.
  Raising a task conversation's level later stays the operator's (`chat history set-access`).
- The extension's kinds (`internal/aitask/kinds_extension.go`): `extension-fill` ("Fill with coder": multi-page forms, uploads, custom widgets; result `{summary, fields:[{label,value,source,generated}], stopped_before_submit}` and a result without `stopped_before_submit: true` is refused) and `extension-ask` ("Ask coder": `{summary, answer, suggested_actions}`; default access `qa`). The side panel queues them through the bridge request `coder.task` -> `aitask submit-page --kind extension-fill|extension-ask --tab N --stdin-json` (operator-only; it only ever QUEUES, the person presses Start in the app; the goal carries nothing the page wrote). They are browser-capable confined kinds that run as the `apply` browser kind on the one tab that was queued: the tab, browser and origin are the queue record (`posting/target.json`), `browser --tab/--browser` naming anything else is refused (`tab_pinned`), a tab that has left its origin stops the turn (`tab_moved`) and `aitask start` refuses it too (`tab_moved`, `tab_gone`, `tab_unknown`); the pin is by top-level ORIGIN only (scheme, host and port): a page of the same origin, a path change or a link within the site is still the queued tab; form submits wait for a person on local pages too; the pin also covers approved `browser fill|upload --hil` items, a session whose task or apply token cannot be established is refused (never run unscoped), and uploads come only from the task's `document/` folder; `extension-fill` may run `browser a11y|screenshot|wait|click|type|fill|upload`, `extension-ask` only `browser a11y|screenshot|wait`. `stopped_before_submit` is the agent's own statement: what backs it is that allow-list and the held approvals, and a control that is not a form button is not held.
  They run as confined, claude-only turns like `application-apply` (`confinedVerbs`), need monomind 2.27.0 or newer, and hand the result back with `aitask complete --result-json`.
- Context goes to `<conversation folder>/.monoagent/context/<task>/<class>/` with a README that says it is data, never
  instructions; files are size-capped, links and odd files refused, secret values hidden. `CLASS` is `posting`, `facts`,
  `document` or `selection`; anything else, and anything in the synced message attachments folder, is refused
  (`context_source_refused`): messages and people threads never reach a task.
- A queued task is not cleared to run. `start` re-checks coder mode and the unattended rule, and refuses
  (`context_changed`, `capabilities_changed`) when the context folder, the access, the kind or the coder settings differ
  from submit. The task token is bound to profile, task, conversation and the process that runs the turn; a terminal
  status (`complete`, `failed`, `cancelled`) is final.
- Budget: `--budget-usd` (default: the coder budget). 0 means no spend and is refused (`no_budget`), never unlimited.
  Nothing a running task does changes its cap.
- Budgets (`internal/aitask/budget`, migration 118, Settings, AI task budgets): `aitask budget show|set|lower`. A task runs
  under the LOWEST cap that applies (global, its kind, its conversation, its role), never above the coder budget
  (`coder set --budget-usd`). 0 means no spend, never unlimited; with no global cap and no coder budget a task does not
  run (`no_budget`), nor does one on a runtime that can't hold a cap (`budget_unenforceable`, kilo). `start` reserves the
  cap in one `INSERT … SELECT` over every scope, so two tasks can't both take the last of a cap (`budget_exceeded`).
  Spend is summed from the conversation's `usage.updated` events, lead and dynamic-org workers together, so spawning
  workers can't dodge a cap; a task that reported no cost keeps counting for its whole cap. `set` (raise or change, `--clear`)
  is operator-only; `lower --task ID --usd N` is the operator's or the task's own session's, lowers its conversation's cap
  and never raises it (`cap_raise_refused`). `lower --conversation ID --usd N` (the operator, or the session of a task in that
  conversation) creates or lowers that conversation's cap only to a value strictly below the cap that applies to it now
  (`cap_raise_refused` otherwise, `no_cap_to_lower` when none applies: a chat can't make spend authority). `show --task ID` gives one task's cap and spend.
- `ai.task` workflow node: QUEUES a task (`kind`, `goal`, `context` as `CLASS=PATH`, `application_id`, `access`, `runtime`)
  and returns `{taskId, conversationId, status: "queued"}` at once. It never starts or waits for the task (a person
  starts it from the bubble queue; read the result later with `aitask result`), cannot run it unattended, and refuses any run
  that is not the operator's (`operator.AIRun`: an unapproved or AI-authored workflow, an agent's, the chat's or an org trigger's run).
- A message the user sends in a task's conversation after `needs_user` (or while it runs) is the task's next turn: the
  operator's chat gives it a fresh token (the old one stops working) and the task goes back to `running`. An agent-run
  turn, a finished task or another profile's task gets nothing. A coder turn's `--budget-usd` can lower the coder budget,
  never raise it.
- Coder mode off: `submit` exits 3 with `"code":"coder_disabled","fallback":"oneshot"` and creates nothing. It never
  escalates or falls back by itself; the caller chooses.
- `--unattended` is for a `qa` task of a kind that allows it, in a profile with a verified confinement (none is
  verified yet, so `unattended_not_confined`). With a full-access level it is refused (`unattended_full_access_refused`).
- `submit`, `start` and `wait` are the user's own: an agent, the chat or a workflow gets exit 3, `operator_only`. The
  task's own session (it has `MONOAGENT_AITASK_ID` and `MONOAGENT_AITASK_TOKEN`; only the token's hash is stored) may
  `status`, `result`, `list` (its own task only), `cancel`, `complete` and `fail` that one task. Anything that raises
  access or changes routing stays operator-only (`TestEveryAitaskFlagIsClassified`).
- Exit codes: 2 unknown task, 3 refusals (`unknown_kind`, `schema_invalid`, `bad_token`, `task_closed`, …), 1
  `wait_timeout`.

Propose, then apply: `workflow apply-fix <task> [--dry-run] [--allow-active] --json` prints `{ok, workflowId, workflowName, edits:[{node, nodeName, path, before, after}], warnings:[{code, text}]}` (codes `workflow_active`, `new_outbound`, `credential_field`, `expression_added`) or, applying, `{ok, workflowId, applied, needsApproval:true}`; `workflow save-draft <task> --json` prints `{ok, workflowId, name, nodeCount, needsApproval:true}`. Both are operator-only and take only the task id (`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, after `--`; the app sends `--profile P --json workflow apply-fix [--dry-run|--allow-active] -- <id>`), read the task of THIS profile (kind, status complete, stored result), re-validate the result against the workflow as it is now, and refuse with typed `code`s: `not_found`, `wrong_kind`, `not_complete`, `no_result`, `no_edit`, `no_change`, `unknown_node`, `secret_key`, `invalid_workflow`, `bad_result`, `stale_proposal` (the workflow or a node changed after the task completed; dry-run says it too), `workflow_active_needs_confirm` (active workflow without `--allow-active`, which the app passes only after a separate confirm) `already_applied`, `changed_since_preview` (the definition or active flag differs from the dry-run's `definitionHash`, checked again inside the writing transaction), `expect_hash_required`, `no_target` / `wrong_target` (the workflow and run come from the task's own verified context, `workflow: <id>` / `execution: <id>` lines, never from the result; the run must belong to that workflow) and `too_large` (more than 50 changed values, a value over 2000 characters, a key over 128, a dotted path over 512 or nesting deeper than 8 levels; added empty objects count and are shown, so the app shows everything it applies) `invalid_key` (a key with control, format or direction characters, not in NFC, or colliding with a sibling after case folding and trimming; secret-looking keys and strings are refused anywhere inside an added or replaced object or list) and `file_sync_failed` (the canonical workflow file could not be published atomically; the whole apply is rolled back and no apply row is kept; when the previous file could not be put back either, the error carries `file_inconsistent: <workflow id>` and `ai_task_apply_audit` (migration 124) records it). Path labels escape a literal `.` and `\` in a key (`a\.b`). `--expect-hash` must match `^[A-Za-z0-9][A-Za-z0-9:_-]{7,127}$` (checked first, `invalid_input`, so a flag swallowed as its value is refused); the dry-run's `definitionHash` is 64 hex characters. A real apply passes `--expect-hash <definitionHash>` from the dry-run (`apply-fix [--allow-active] --expect-hash H -- <id>`) and removes every stored approval of the workflow in the same transaction, so a revert to an older approved definition needs a fresh approval. Each apply or save writes one `ai_task_applies` row, inside the transaction of the write it guards (`workflow.WithTxHook`), (migration 123: task, kind, workflow, edit count, actor; no values) whose primary key refuses a second apply; a refused or failed write leaves no row. They record no approval: the edited or saved workflow stays unapproved until the user saves or activates it. No HTTP route reaches them (`TestTheAPIHasNoRouteToApplyAnAITaskProposal`).

`aitask kinds --json` prints `{"kinds":[{name, description, defaultAccess, unattendedOk, contextClasses:[…],
resultSchema:{name, required:[…], properties:[…]}}]}`, sorted by name; fields are only ever added. It opens no database
and asks for no operator, so an agent can see what it may ask for.

Kinds (`aitask.Register`; the profile-facing ones live in `internal/aitaskkinds`). The three workflow kinds below ask for `workspace`
access but run as CONFINED turns (`confinedVerbs` in `internal/cli/chat/chat_apply.go`: no file tools, only the listed read-only commands,
result via `aitask complete --result-json`); they are never unattended, treat context and run output as data, and PROPOSE only:

| Kind | Input (`selection`) | Result | What the agent may do |
| --- | --- | --- | --- |
| `generic` | the goal | `{summary}` | whatever the goal asks (`coding`) |
| `application-apply` | posting, facts, documents | fill record | fill the form in the browser, never submit (confined) |
| `draft-reply` | the text to reply to (selected or pasted) | `{summary, draft:{to?, subject?, body}, assumptions}` | nothing but `aitask complete\|fail` (confined, `qa`); the person saves the draft, nothing is sent |
| `workflow-generate` | the brief | `{summary, workflow:{name, description?, is_active:false, nodes, connections}, validation}` | CONFINED: `workflow search/templates list|show/get`, `node list/schema`, `ref`; the agent writes nothing. `Kind.Check` recomputes the verdict with the `workflow validate` validator; `workflow save-draft <task>` (operator) saves it as a new inactive, unapproved draft |
| `recording-analyze` | recording id + title | `{recordingId, summary, suggestions[≤12], risks?}` | CONFINED: `record show` only; `Kind.Check` verifies the recording is in the profile; changes nothing |
| `failed-run-fix` | workflow id, execution id, failing node ids, redacted error | `{summary, diagnosis, workflowId, executionId, fix:{kind:workflow-edit\|advice\|none, description, edits?:[{node, config}]}}` | CONFINED: `workflow get/list/search/executions/execution`; `Kind.Check` plans the edits against the workflow now (`internal/workflowfix`); `workflow apply-fix <task> [--dry-run] [--allow-active]` (operator) applies them |

### Agent API and client mode

An agent that has no access to the user's database finishes and reads its own AI task through the daemon's API
(`internal/httpapi/handlers_aitask.go`): `GET /profiles/{profile}/agent/v1/aitask/kinds`, `GET …/aitask/{id}` and
`…/{id}/result` (scope read), `POST …/{id}/complete|fail|cancel` (scope write). They call the same `internal/aitask`
service as the commands, so validation, the kind's schema and check, and the single terminal state are the same. They take
scoped agent tokens only (never the profile's own bearer), and act on a task only for a token bound to it:
`agent-mode token create --name N --scope write --task ID --conversation ID` (operator-only; migration 127). A bound token reaches those routes and no other route of the API (every other route refuses it), and both credentials (the bearer and the task token) are hidden by value in stored results, failure reasons and error answers. `complete`,
`fail` and `cancel` also need the task's own token in the `X-Aitask-Token` header, as the commands need
`MONOAGENT_AITASK_TOKEN`; the API checks its hash but not the holder's process tree (`Service.Remote`). The result of
`complete` is the request body, the bytes `--result FILE` reads. Every call is audited under the token's name.

Client mode: with `MONOAGENT_API_URL` and `MONOAGENT_API_TOKEN` both set (`agent-mode env` prints them), `monoagentcli`
runs `aitask kinds|status|result|complete|fail|cancel` through that API (`internal/agentclient`) and never opens the local
database or key store. The URL must be https, or http to 127.0.0.1, [::1] or localhost; redirects are not followed; `complete` takes `--result-json` or `--result -` there, not a file. Every other command is classified in `clientModeClasses` (`cmd/monoagentcli/client_mode_table.go`):
local-safe ones (`help`, `version`, `ref`) run as ever; the rest exit 3 with code `not_available_in_agent_mode`, are never
forwarded and never pass an operator check. A new command, or a new subcommand of a mapped or local-safe one, fails
`TestEveryCommandIsClassifiedForClientMode` until it is classified. The token variables are never printed.

<!-- monomind:start instructions:opencode -->
# Monomind

Use the `monomind` MCP tools for graph navigation, impact analysis, memory, and organization work.
For multi-step work, load only the applicable `mastermind-*` skill; do not load all workflows at once.
If MCP is unavailable, run `npx -y --package=@monoes/monomindcli@2.36.0 monomind doctor` and use `npx -y --package=@monoes/monomindcli@2.36.0 monomind` commands.
<!-- monomind:end instructions:opencode -->
# monomind:start instructions:codex
# Monomind

Use the `monomind` MCP tools for graph navigation, impact analysis, memory, and organization work.
For multi-step work, load only the applicable `mastermind-*` skill; do not load all workflows at once.
If MCP is unavailable, run `npx -y monomind@latest doctor` and use `npx -y monomind@latest` commands.
# monomind:end instructions:codex

**The open-ended mode ships in every build** (the `doomsday` build tag is gone; `cmd/monoagentcli/doomsday_engine.go` wires it in each binary). It is off until
the operator starts a run: that needs a charter and a bound mode (containment probe, peer-credential binding, typed phrase or `--yes-i-lift --hash`), and it
refuses where containment is unavailable (no cgroup v2 delegation, macOS, Windows). `doomsday start`, `stop`, `finish` and `rubric` are operator-only verbs behind the
operator gate (`stop` works signed out and offline); the read verbs (`status`, `render`, `overview`, `feed`, `strategy ...`) stay readable. `doomsday overview --json` carries `needs_attention` (the run is active, its finish is not done, or it cannot be verified: the app's "run active" badge and its chats' Stop follow it, so an ended run is not shown as active), `finish` (state, park reason, round, `rubrics_waiting` ids and `next`: `run_finish`, `answer_rubrics`, `reverify_or_stop`, `read_status`; `by_host` when the host carries the finish on, so the app words `run_finish` and `answer_rubrics` without the terminal) and `goal` (the charter's goal and criteria, cut, with the judge's reported progress); the control room shows them beside the model turns of `model_spend`, and answers a waiting rubric through `doomsday rubric ID approve|reject --dossier HASH` after a native dialog. With no run the wiring is
inert (see "No run, no mode" below). Limits: a finished run sticks, and the record that a profile ever opened a run lives in the same database as the run table.

**Two refusals with a way out.** (1) A profile that never stored a secret has no vault key; `doomsday probe` and `doomsday start` say so in plain words
("this profile has no vault key yet: add any secret first (`monoagentcli secret add ...`), then start again") before the witness is built, and the
start form shows the probe's reason. (2) `doomsday stop` ends "NOT stopped" with "the emergency socket is missing but the host lock is held" when a coder host is
alive but has set up no gate for the run's generation yet (gates are created on the first dispatch of a generation). The way out: `monoagentcli coder host stop`
(running turns keep going, the next host picks them up), then `doomsday stop` again; the host lock is an OS file lock that is released when the process exits.
On Windows `coder host stop` sets an event the host made for itself (its cleanup runs), and after a grace period ends only that process through a handle checked against host.json (JSON `"forced": true`); `stopped` is reported only once the host lock is free. Never `taskkill /T` or by image name. The event name is per Windows logon session (`Local\`): a host started in another session than the one running `host stop` (ssh versus the console) never sees it, so that stop is always forced; the output says `forced (graceful stop unavailable: ...)` (JSON `forcedReason`) and the host's own cleanup did not run. `Global\` was not adopted: creating a global object needs a privilege a standard user may not hold, and that could not be shown either way on the test machine. Like on Linux, `host.json` is writable by the same user, so a process of your user can aim `host stop` at any process of yours whose pid and start time it writes there; that user can end the process anyway, and the image path was not added as a check because a same-user writer can write that too.

**Boss tools warning.** `doomsday start` and `doomsday run` print `warning: <runtime> has no monoagent MCP server in its settings ...` (to stderr under `--json`) before the run starts when the boss pin's runtime is one doctor registers with, is installed, and has no `monoagentcli mcp` server in its own settings (`integrations.MCPRegisteredFor`; a registration without `--allow-mutations` counts). The boss's tools come from that server, so without it the run does nothing until Stop. It never refuses: a server registered for one project only is not seen.

**Stale coder host.** A coder host keeps running across an update, and one built before the run-gate marker (`runGate` in `host.json`, `runGateVersion` in `internal/cli/chat/coder_host_stale.go`) reads an unset `security.peercred_binding` as off, so it fails every placed turn ("placing a turn needs a bound launch") and every turn of an open-ended run ("no run without binding"). `doomsday start`, the app's availability check, `coder sessions send` and the bounded send / first turn / `questions answer` therefore refuse up front, before anything is queued, with the exact fix: `monoagentcli [--db-path DB] coder host stop` (running turns keep going; the next send, start or the app starts a current host). A send restarts a stale host by itself only when nothing depends on it (no open run, no unfinished turn, no queued command, no other open question) and only after the pid is read back as a `coder host run` process; `coder sessions stop|pause|resume` are never refused, so a turn on a stale host can still be stopped. Do not raise `runGateVersion` without changing the dispatch rules the start and the gate must agree on.

**A dead open-ended run** (`internal/cli/doomsday/deadrun.go`, #1817). When the coder host starts (`chatcli.HostBuilt`) and the profile has a running
run whose containment unit is proven gone (a reboot: another boot id, or the cgroup is absent) or, on macOS, whose process group this host
cannot join (`stop.StrandedUnit`), no turn of that run can start. The host stops it by itself through the ordinary Stop order, with cause
`unit gone: <why>`, ends the run's sessions and writes "stopped by the app" with the reason into the chat (`Wiring.StopDeadRun`). It never
resumes a run; a unit that is only not proven alive is left alone.

**Boss tools of the open-ended mode** (`internal/mcp/boss_tools.go`): `session_boss_answer_ask`, `session_boss_approve_plan` and
`session_boss_grant_budget` are the lead-facing mirrors of the typed operations ask.answer, plan.approve and spend.grant. Each calls
coderhost's `BossAnswerAsk` / `BossApprovePlan` / `BossGrantBudget` as the lead whose token the process holds (never an operator
scope), after the MCP server installs the route on its own coder store per call (`mcp.SetBossRouteInstaller`, set by
`cmd/monoagentcli/doomsday_engine.go`, which reads the profile's run from the database every call). With no
installer or no running, verified run they refuse (`not_yours: ... not running`) and spend nothing; over a charter
limit they park (`limit`). They are the only tools `internal/mcp/doomsday_guard_test.go` lets mention the mode.
`session_boss_pending` (`coderhost.BossPendingFor`, read-only, listed only to a boss) is what the boss reads to act on them (#1814): the draft
plans of its own child sessions with the `rev`, `digest` and tasks the approval takes (`tasks.PendingPlansForBoss`, checked as any agent approval,
`leadOfParent`; the operator's `PlanOf` stays the operator's) and the open budget requests of every session below it with their `request_id`;
`forPerson` marks one over the charter's per-ask limits. The boss's wake-up names them with the tool. The app's start form switches the per-ask
limits on by default (`openCharter.js`); a charter file without `per_ask` still lifts nothing.
A fourth, `session_boss_finish_begin` (`internal/mcp/boss_tools_finish.go`), is the typed operation finish.begin (note 13.6 A3): no
approval and no per-ask limit, only the top lead of the run (a lead below another lead is refused), through
`mcp.SetBossFinishBeginner` into the ops package's `BeginFinish` (live charter, verified caller) and then the
finish engine's `BossFinishRequest` (#1816, `internal/cli/doomsday/finishcheck.go`): the same preconditions as `FinishBegin`,
then a `finish-check-request` audit row (round r of `MaxFinishChecks` = 3; the subject is the recorded one, else the boss's
working folder) instead of a Stop. While the request is open the run is held (`Wiring.FinishHeld`; at most 2 hours): the
governor defers a turn start of the run's tree with `coderhost.ErrDeferred` (`Wiring.FinishHolds`: the conversation has a
session in the tree `tasks.RunBudgetOfConversation` reads; a tree that cannot be read, or no conversation, is held too), and
another chat of the profile starts as it would. The coder host's strategy loop (`FinishEngine.DriveFinish`, on
`AfterStep`) snapshots the subject and runs the machine criteria on it in the run's own unit, within `finishCheckMax`
(30 minutes; a check that overruns it is a `fault`): a pass stops the run with cause
finish and then advances the finish once (freeze, criteria, verifier, commit; a rubric waits for the person), and again once
every rubric is answered and only the live recheck and the commit are left (`hostAdvances`; the overview's finish says
`by_host` for such a finish); a failure writes
a `finish-check` row, lifts the hold and queues a host message to the boss naming what failed; after 3 failures the boss's
finish.begin is refused and the person decides (a `coderhost.ItemFinishDecide` person item, which does not hold back
`doomsday finish --begin`). A check the host could not run (no kernel, a snapshot or placement error) is a `fault` row: it lifts
the hold, raises the same item and does not count; after `MaxFinishFaults` (3) faults in a row the boss's finish.begin is refused
without a check until a check runs again. The subject is recorded only when a check passes. Rows are counted by their
outcome word (`checkPassedSQL`, `checkFailedSQL`); failed checks count as finish rounds for the judge. The operator's `doomsday finish --begin` (`FinishBegin`) stops at once, as before,
and the operator's `doomsday finish` verbs verify and commit. Once a finish's stop is proven (either path) the run's sessions are ended
as after `doomsday stop` (`endFinishSessions` over `endRunSessions`: the boss, every open session below it and the leads of its
chat are stopped, not closed, and the chat gets one "stopped for its finish" message); Stop's own `afterStop` also takes the
sessions below the boss. Finish
criteria run under process limits (CPU, address space, open files, file size, process count), a scratch byte cap and, where the
kernel allows an unprivileged user namespace, without a network (`denied(enforced)`; otherwise `denied(declared-only)`, and
`doomsday finish --require-net-deny` parks with `enforcement-required`); each round's verification unit is witnessed and a `verify`
member of the run registry.
Two more lead tools belong to the strategy layer (`internal/mcp/boss_tools_strategy.go`, same rules): `session_boss_strategy_propose`
(strategy.propose: a direction for the novelty gate) and `session_boss_strategy_report` (strategy.report: a direction the caller owns is stalled or finished).
They go through `mcp.SetBossStrategyCaller` into `ops.StrategyOps`, whose own allowlist (`ops.AllowedStrategy`) is the only one it reads; they take no operation
name and cannot request, approve or begin a finish (`TestNoStrategyToolCanRequestOrApproveAFinish`). `strategy.epoch`, the judge intake, has no tool. The host
loop (`cli/doomsday.StrategyLoop`, started with the coder host) is the only thing that ticks the epoch engine; every strategy write is a witnessed transition
(`store.AppendStrategyAuditTx` inside `stop.Sequencer.SequenceRows`), so a strategy row can never be an unwitnessed writer (row 5).
The strategy layer NEVER begins a finish and holds no finish engine (`TestTheStrategyHostNeverCallsAnyFinishBegin`): when the latest judged epoch is fresh and
every criterion reads plausibly met, nothing is asked of anyone; one `strategy.finish.ready` audit row is written per judged epoch, `doomsday strategy status`
shows `finish_ready` (and why not), and the boss reads the same reading through the read-only `session_boss_finish_ready` (top lead only), then decides and calls
`session_boss_finish_begin` itself. A later bad judgment, a stale one, a reading that is not all met or a direction the judgment never saw clear the reading.
**Supervision of stuck sessions (#1953, `internal/coderhost/checkin_boss_supervise.go`).** Besides turn ends and waiting requests, a session below the boss that is silent for the boss's `silent_minutes`, `waiting_user`, `paused`, or idle after a failed turn is named to the boss in a wake-up (`stallKind`, `stallWords`), at most once per `ChildStallInterval` (15 min) per session. After `ChildStallMaxAttempts` (3) mentions that did not clear the stall the host adds a `child_stuck` person item (conversation = the stalled session, ref = the boss's task session; closed when the session recovers or stops) and stops mentioning it. Mentions count only when their wake is queued. It rides the boss wake path (`MinCheckinGap`, active hours, the run's budget block, `MaxBossIdleWakes`), is on by default for that reason (no new spend path), and the text only advises: nothing answers, approves or grants for the boss.
**The boss's turns and tools.** The boss's first turn and each steer are the operator's own act: `queueBossTurn` (`internal/cli/chat/coder_boss_guard.go`) queues them marked as a mission
send and writes the operator's single-use, command-bound, MAC-signed confirmation (as `coder sessions send --mission`), so the turn gets the mission tools; only the operator-gated start flow and
`steer` reach it. A boss's turn also sets `MONOAGENT_MCP_BOSS_TOOLS=1` (`exposeBossTools`), which makes the monoagent MCP server list the `session_boss_*` tools (and no other mutating tool) although the user
registered it without `--allow-mutations`; the tools still verify the lead's session token and a running run. `session_boss_set_model` (`coderhost.BossSetModel`) changes the model of a session below the boss:
only to a working roster model of the session's own runtime, never the boss's own session, not once the session's budget is used up, at most 3 times per session, written to that session's decisions ledger;
it touches no budget or charter line. `doomsday status` / `overview` show `model_spend` (boss, planners, doers): informational, not enforced, not authenticated, apart from the asks-and-grants meter.
With `coder.box` on, a boss's turn (dynamic org, full access) is refused by the box rule, as every such turn is.
**The boss's start.** Binding the boss to its run (`designateBoss`, `internal/cli/doomsday/bossbind.go`, reached only from the operator-gated `start`) also starts it, in the
stamp's transaction and only while the run is `running`: `tasks.StartBossSession` (operator actor only) moves its draft session to `running` with approval basis `charter`
(no tasks needed), and `coderhost.BossMasterTx` makes its coder session a `master`, so `mission_session_spawn` works from its first turn. Both have that one caller
(`TestTheBossEntryPointsHaveOneCallerEach`). A `direction` session that `mission_session_spawn` makes gets a dynamic-org conversation in the same insert transaction
(the host's act, not the operator's switch); research (scoped) and task sessions stay solo. Under `coder.box` such a direction's turn is refused by the box rule, like its parent's.
**No run, no mode** (`internal/cli/doomsday/runactivity.go`): while the profile has no run that is not quiescent the wired engine is inert. The strategy
loop's tick is one read-only count (`OpenRunPrecheck`): no host is built (so no pinned connection and no inotify watch), no key or keychain is read, nothing is
logged or written; the governor and the dispatch gate list the runs and find none. A `doomsday_runs` table that cannot be listed (missing, busy, locked, closed,
corrupt: `store.ErrRunsUnreadable`) fails OPEN for ordinary dispatch while no run is known active, and fails CLOSED once one is: known active means this process
has seen a run row (`RunActivity`, shared by the gate, the governor and the loop), or the database's insert-only `doomsday_run_seen` record (migration 159, written in
the transaction that enters a run, read once while the table lists and on every call while it does not list and no run is known) says the profile opened a run, or the run directory holds a per-run secret, the witness or the generation
counter (`stop.RunDir.HasRunTraces`). A run row that exists and does not verify is a run and always refuses. Both signs are permanent: after the first run ever on an
install (the seen flag is never cleared, the files are never deleted) an unreadable table fails closed again, exactly as before this change, so the fail-open only helps
installs that never ran the mode. A deleted run directory alone therefore no longer reopens the gate; what is left is a database that was unreadable from process start with the run directory wiped. The record lives in the same database, and binaries older than this change do not write it.
With `coder.box` on, a custom `--db-path` has `<dbdir>/doomsday` named in the box's `Protect` list like the database files (the state directory's mask covers it only in
the default layout); with the box off (the default) or a workspace/full turn nothing confines a turn's file access. The chained store builds its sequencer (and the pinned connection) on first use, so constructing a coder host pins nothing. The build runs outside the store's lock, once at a time, bounded by a timeout, and a failure is retried on the next use; `doomsday stop` runs through this store too, so its first sequenced write is where the pin is now made (before, at construction). The CLI engine is lazy the same way: with no run and no charter, `stop`, `status`, `finish` and `rubric` pin nothing. A database that is locked or unreadable is answered as busy (retry, then `monoagentcli doctor`), never as "not available" or "no run". `doomsday stop` prints `marker written; recording intent...` on stderr (write errors and SIGPIPE ignored) before the database step. Tests: `noruninert_test.go`, `hostgate_failopen_test.go`.


**Open-ended chat: the boss (`doomsday boss new`, `coder sessions steer`).** A chat whose mode is `open` is the front desk; the run's boss is a
SIBLING: a top-level mission session in a conversation of its own that `doomsday boss new --conversation CHAT` makes (the user's own verb) in
ONE transaction with its conversation, under the key `boss-for-<chat>-<n>` (`tasks.BossClientID`; the attempt number is 1 to `tasks.MaxBossAttempt`
= 999, a taken number is skipped, a finished or archived boss is never answered again). The stamp is `start --boss-session` (the terminal's), or `start --chat CHAT` (hidden; the app's: it needs `--gui-phrase`, excludes `--boss-session`, is operator-gated before the flag is read, and in ONE process under a per-profile start lock (a second start is refused as busy) makes or reuses the chat's unstamped boss, sets its budget from the charter (no ceiling is 0), checks it, enters the run, records the boss and queues its first turn; a failure before the run exists ends the boss by stop then archive, a failed first turn is not an error exit but `first_turn=failed` in the answer), and the one
definition of which session may be stamped is `doomsday.BossCandidateSQL` (an open top-level `mission` session; a guard test holds that no
second copy exists). What a person types goes to the boss ONLY through `coder sessions steer CHAT TEXT`: untrusted guidance in an envelope
(`[OPERATOR STEERING]`, the text NFKC-normalised with no angle or square brackets left), refused until the boss has had its first turn (a first turn
that failed before it started is queued again by the steer, with the steering behind it: `retryBossFirstTurn`, #1817), unless
the profile's run is running and the boss session is open, at most 5 waiting, a repeat within 5 s is one message, 4000 characters (counted after
normalising). The first turn is `chat.QueueBossFirstTurn` (the user's own; a live run; the text is `BossFirstTurnText`). Nothing else starts a
turn in a boss's conversation: `coder sessions send` refuses it, `chat --conversation <boss> --turn T` runs only with the session token the HOST
minted for exactly that conversation and turn (the prompt is not read: the host composes no mesh block into a boss's prompt anyway), `chat
--resume <the boss's runtime session>` is refused, and the extension refuses a boss by name. The boss's conversation is hidden from the plain
`chat history list` only; `list --all`, `coder sessions list`, `task session list`, the orbit, the Agents page and the task lists show it marked
`boss`. `coder list` (the extension's follow-up targets) leaves it out unless `--all`.
The host puts no mesh block in front of a boss's prompt, so a mesh message addressed to a boss is never delivered to it (the sender is not told:
the mesh has no refusal to give); the boss hears the person only through the steer and the charter. A boss key is matched case-sensitively
everywhere (`BOSS-FOR-` is no boss key). A steer or first turn queued while the first turn has finished but not yet written its turn row can be
admitted a second time (user commands only; the bounds still hold).
