# cli-gui: gaps between the desktop app and the CLI

## Summary

The app is already a thin shell: of about 480 Wails bindings, almost all run `monoagentcli … --json`, and a doctrine test (`wails-app/doctrine_db_test.go`) keeps it so. The one real exception is the Org Designer, which edits org files in process and has no CLI or MCP equivalent for most of its actions.
The other gaps are things the app process does in the background that nothing else does: it receives pushed events (agents must poll), it runs the folder watchers, and it keeps its log only in memory.
Most "only a person can do it" cases are operator-only gates. Those are deliberate and are listed in section 3 only.

All paths are in `/home/monoes/scratch/wt-enable` (origin/master, v0.310.0). None of the six findings matches an open issue.

## Findings, ranked by value

### 1. Org Designer edits exist only in the app
- **Today:** an agent cannot add or change a section, draw a document handoff between sections, set an org's schedule, promote a role to root, or set a role's budget, policy, provider, instructions file or turn limit. Through the CLI it cannot add, edit, move or remove a single role either.
- **Evidence:**
  - `wails-app/app_orgs_design.go:13-30` says it breaks the CLI doctrine because no command exists; it calls `internal/orgdesign` directly.
  - GUI-only mutators: `app_orgs_sections.go:32-139` (sections, role assignment, document edges), `app_org_schedule.go:31` (schedule), `app_orgs_design.go:234` (promote to root), `app_orgs_design.go:187-227` (role patch with 15 fields).
  - The CLI's `org role` has one verb, `set-access` (`internal/cli/org/role.go:15-18`). The only write path is `org create-json`, a whole-document overwrite that drops the org's signature (`internal/cli/org/create.go:54-71`, `:86-90`).
  - MCP has `org_role_add`, `org_role_update`, `org_role_set_reports_to` and `org_role_remove` only, and `org_role_update` covers six fields (`internal/mcp/monoagent_tools.go:320-378`). A search of `internal/mcp` for section, schedule, promote and layout tools found none.
- **Proposed change:** add CLI verbs over the same `orgdesign` mutators and the app's save path (validate, reconcile, roll back), then point the app and MCP at them:
  - `org role add|update|move|remove|promote`
  - `org section add|update|delete|assign`
  - `org edge add|remove`
  - `org schedule set`
- **Effort:** M. **Status:** verified in code.

### 2. No CLI command reads an org's design
- **Today:** a CLI-only agent cannot read an org's roles, sections or schedule as JSON, so it cannot make a safe `create-json` round trip. It has to find and read `.monomind/orgs/<name>.json` itself. Orgs that have never run may also be missing from `org list`.
- **Evidence:**
  - `GetOrgDesign` and `ListOrgDesigns` read the files in process (`wails-app/app_orgs_design.go:34-93`).
  - The `Use:` strings in `internal/cli/org` include no show, get or designs command.
  - `org list` passes straight to `monomind.OrgList` (`internal/cli/org/org.go:148-158`).
  - MCP `org_get` exists (`internal/mcp/monoagent_tools.go:295`).
- **Proposed change:** add `org show <name>` (the document, `sections_enabled`, validation result and file hash) and `org designs` (every config file, run or not).
- **Effort:** S. **Status:** the missing command is verified. That `org list` omits never-run designs is inferred from the comment at `app_orgs_design.go:58-61`.

### 3. The app gets pushed events; agents can only poll
- **Today:** after `coder sessions send`, an agent gets back a `commandId` and `turnId` and must loop on `coder sessions command ID` and `chat history events --after-seq` to learn the outcome. Waiting for an approval to be resolved or a task session to change state is the same polling loop, and each poll costs a turn.
- **Evidence:**
  - `send` returns only ids (`internal/cli/chat/coder_sessions.go:244`); `command ID` is a one-shot read (`:294-327`).
  - `chat history events` has `--after-seq` but no follow flag (`internal/cli/chat/chat_history_turns.go:120-162`).
  - The only wait verb in the CLI is `aitask wait` (`internal/cli/aitask/aitask.go:312-331`); the only follow flag is on `org events` (`internal/cli/org/org.go:470`).
  - The app is fed by events instead: `chat:event` (`wails-app/app_chat_bindings.go:359-363`) and the board watcher (`wails-app/app_tasks_watch.go`).
- **Proposed change:** copy the `aitask wait` contract (timeout, typed `wait_timeout` exit):
  - `coder sessions send --wait` and `coder sessions wait CONVERSATION`, returning the final turn status and last message
  - `chat history events --follow`
  - `hil wait <id>`
  - `task session wait ID --until <state>`
- **Effort:** M. **Status:** verified for flags named wait, follow, watch and timeout; a wait under another name would have been missed.

### 4. Documents and media are only picked up while the app is open
- **Today:** an agent that writes a file into the profile folder with the app closed (a headless machine, or a daemon-only setup) gets no document row, so `profile documents list` and knowledge search do not see it. The agent has to know to run the sync itself.
- **Evidence:**
  - `docscan.NewWatcher` and `imagescan.NewWatcher` are constructed only in the app (`wails-app/app_documents_watch.go:90`, `wails-app/app_images_watch.go:56`). The only watcher the CLI side runs is for org files (`internal/cli/orgsvc/watch.go:95`).
  - The watcher's whole job is to run `profile documents sync` on a change (`app_documents_watch.go:40-45`, `:84`).
  - A search of the daemon, scheduler, HTTP API and MCP packages found no sync call.
- **Proposed change:** make `profile documents list`, `search-knowledge` and `media list` run the cheap sync first (or take `--sync`), or run the two watchers in the daemon.
- **Effort:** S for sync-on-read, M for daemon watchers. **Status:** the watcher locations are verified. That no read command syncs lazily is inferred; I did not read the `list` bodies.

### 5. No command lists the models a runtime accepts
- **Today:** before `chat history create --model`, `agent validate roster add <runtime> <model>` or an org role's `model`, an agent cannot ask which model ids a runtime takes. It guesses, or runs the vendor binary itself.
- **Evidence:**
  - `GetAgentRuntimeModels` calls `monomind.ListModels` in process (`wails-app/app_ai.go:69-84`).
  - The only other caller is internal (`internal/capturesummary/catalog.go:123`).
  - The `agent` command has scan, test, install, validate, roster, purposes and auto-revalidate, but no models verb (`internal/cli/agent/*.go`).
- **Proposed change:** add `agent models <runtime>`, or put a `models` array in `agent scan --json`, and use it from the app.
- **Effort:** S. **Status:** verified in code.

### 6. The app's log is in memory only
- **Today:** many bindings log a CLI failure with `emitLog` and return nil or false to the page. An agent asked "why does the app show nothing" has nothing to read.
- **Evidence:**
  - `emitLog` appends to a 500-entry slice and emits a Wails event; it writes no file (`wails-app/app.go:223-239`). `GetLogs` and `ClearLogs` are the only readers (`:323-341`).
  - Examples of failures that go only there: tagging (`wails-app/app_tags.go:54`, `:66`), folder sync (`app_documents_watch.go:138-142`), chat turn reconciliation (`app_chat_bindings.go:373`).
- **Proposed change:** also append each entry to a rotating file in the state folder, and add a read command for it (or include its tail in `doctor`).
- **Effort:** S. **Status:** verified in code.

## Blocked by a deliberate limit

Not designed around; listed so the owner knows what an agent hands back to a person today.

- **Task board:** `task edit`, `move`, `archive`, `unarchive` and `add --ready` are operator only (`internal/cli/ref/catalog/commands_tasks.go:9-137`). `task board` refuses an agent caller (`wails-app/doctrine_db_test.go:36-38`). An agent can add and comment but not retitle, reorder or tidy.
- **Coder sessions and missions:** send, stop, pause and resume without a master token; session budget, close, resume and archive; goal set and confirm; pursuit begin, start, pause and resume; the mission-children switch (`commands_coder.go`, `commands_tasks_session.go`). The app does these by acting as the operator.
- **Machine setup:** `doctor --fix`, `doctor fix <id>`, `setup`, `daemon install|uninstall|restart`, `update`, `agent install`, `agent validate` and `agent purposes set` (`internal/cli/doctor/doctor.go:171`, `:363`; `internal/cli/daemon/*.go`; `internal/cli/agent/deps.go:115`). An agent can diagnose but not repair.
- **Other:** `library install` of code packages and `library publish`; `automation trust`, `rerecord` and `new --install`; profile create, update, delete and folder move; people approve, reject and dedupe; `people messages send-draft`; Jev key and provider changes; `org sign`, and grants and autonomy beyond a proposal.
- **Needs a person by nature, not a limit:** social `login` and `login confirm`, `connect oauth`, native file pickers.

## What I did not check

- **Frontend-only logic:** I did not audit the JSX. State or computation that lives only in the browser side (local storage, canvas-only derived views) is not covered.
- **Per-binding argument parity:** I read about 25 of the 96 binding files fully. For the rest I relied on the import list (no file outside the Org Designer imports a mutating internal package) and the doctrine test.
- **MCP mutation switch:** this session's monoagent MCP offers only read tools; I did not check how the mutating ones are turned on.
- **monomind:** whether `monomind org` has gained role or section edit commands since the comment at `app_orgs_design.go:15-20` was written. If so, part of finding 1 belongs there.
- **Open PR #1841 and the #1838 index:** not diffed against these findings. They cover mission and open-ended UI, which I left out.
- **Runtime behaviour:** nothing was run, so every claim is from reading code.
