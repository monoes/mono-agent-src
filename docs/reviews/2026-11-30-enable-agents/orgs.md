# Orgs and dynamic orgs: what would enable agents more

Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). All paths below are relative to it.

## Summary

1. A dynamic org is a strict star: workers talk only to the lead, only when finished, in a 200-word report. There is no worker-to-worker channel, no shared notes, no way to steer a running worker, and nothing a worker learns outlives its conversation.
2. Parallelism is lower than the settings suggest: every workspace-profile role (tasks, documents, people, vault) holds both the write lease and the browser lease for its whole run, and each spawn runs several monomind and Jev calls one after another.
3. Static orgs can be designed by an agent but barely operated by one: the MCP server has no run, status, report, chat or memory tool, `org run` blocks until the run ends, and the org's memory search is not proxied.

## Findings (ranked by value)

### 1. Workers have no shared notes and no channel to each other
- Today: a worker's only output is its final report to the lead (`internal/dynorg/prompt.go:90`), and its only input is the brief. Two workers on related parts cannot share an interface, a finding or a decision; the lead has to relay everything by hand in briefs and follow-ups. The worker is told "You can't hand work to other agents" (`prompt.go:83`).
- Evidence: the lead's whole tool set is roster/spawn/wait/message/stop/clear/compact/rate (`internal/dynorg/tools.go:57-78`); worker tools are only `ask_user`, the sub-worker tools and `ui_render` (`internal/dynorg/ask.go:88-110`). No file, table or tool is shared between workers.
- Proposal: a per-turn blackboard: `org_note` (append a short note, tagged with the worker id) and `org_notes` (read them), given to the lead and every worker that can take caller tools; for runtimes without caller tools, a notes file path in the worker prompt. Add the current notes to each new worker's brief.
- Effort M. Verified in code. No existing issue found.

### 2. A running worker cannot be steered or asked anything; a worker cannot ask the lead
- Today: `org_message` is refused while the worker runs ("is still working; org_wait for it first", `internal/dynorg/conductor.go:553-555`). The lead's only action on a running worker is `org_stop`, which throws the run away. In the other direction a worker can ask only the user (`ask_user`, 10-minute timeout, `ask.go:37`), never the lead that wrote its brief, so a brief gap becomes a guess or a question to a person.
- Proposal: (a) queue a lead message for a running worker and deliver it at the worker's next tool boundary, or at least as an automatic follow-up when it finishes; (b) an `ask_lead` worker tool that surfaces the question in the lead's next `org_wait` result and takes the answer through `org_message`. Mid-run delivery needs runner support (monomind) — that part is inferred, I did not check whether `agent exec` can take input mid-turn.
- Effort M (b), L (a). Verified in code (the refusals); inferred (runner support).

### 3. Reports are cut to 200 words and 8,000 characters, silently, and research workers cannot leave a file
- Today: every worker is told to finish with "a report for the lead of at most 200 words" (`prompt.go:90`), the stored report is cut at `maxReport = 8000` (`conductor.go:22`, `conductor_events.go:110`), and `WorkerInfo` has no truncated flag (`conductor.go:279-302`), so the lead cannot tell a cut report from a complete one. A research worker is read-only (`types.go:24`), so it cannot write its full findings to a file either. Detailed research is produced, paid for, and then discarded.
- Proposal: give every worker a per-turn scratch folder it may write to (also under read access), have it save long findings there and name the file in the report; add `report_truncated` and `report_path` to `WorkerInfo`; raise the word limit for research and review roles.
- Effort S-M. Verified in code.

### 4. Workspace roles serialize on two leases they do not need
- Today: `writes()` is true for every profile but research, and `usesBrowser()` is true for qa, automation and workspace (`types.go:36-42`). Both leases are taken before the run starts and held to its end (`conductor_run.go:89-104`). The built-in task-manager, doc-writer, people-researcher, vault-keeper and org-designer are all workspace (`roles_app.go:8-33`), so two of them never run at the same time, and neither can run beside a coder or a browser worker, although they edit no files and may never open the browser.
- `needs_write: false` does nothing: it is only read to raise a research worker to coding (`staff.go:119`).
- Proposal: take the browser lease on the first `monoagentcli browser`/`node run browser.*` call the conductor sees (it already journals every tool call, `conductor_events.go:24-36`) instead of at start; honour `needs_write: false` by skipping the write lease; mark the app roles that only use `monoagentcli` as not needing it.
- Effort M. Verified in code.

### 5. The lead cannot see what a running worker is doing
- Today: `org_wait` on a running worker returns status, model and files only; the report is included only once it finished (`conductor.go:471`). No elapsed time, last tool, turn count or spend so far. The lead cannot tell a stuck worker from a busy one, so it either waits blind in 100-second calls (`conductor.go:19`) or stops a healthy run.
- Proposal: add `elapsed_s`, `last_activity` (last tool name and age), `cost_usd` so far and the tail of its text to `WorkerInfo` for running workers; the conductor already tracks all of them (`worker.stream`, `worker.liveCost`, `worker.started`).
- Effort S. Verified in code. Related: #1828 (the 100 s polling and re-read reports; do not duplicate that part).

### 6. Static orgs have no operate surface over MCP
- Today: the MCP org tools are list, get, create, role add/update/move/remove, validate, reload, automation add, grant set, autonomy set (`internal/mcp/monoagent_tools.go:286-447`). There is no tool to start a run, read status, report, logs, costs or events, send the boss a message, read the chat thread, list or answer questions, or stop/pause. An MCP-only agent can design an org and then cannot use it. The CLI has all of these (`internal/cli/org/org.go:41-92`).
- Proposal: add read tools `org_status`, `org_report`, `org_logs`, `org_chat_history`, `org_questions`, `org_costs`, and mutating tools `org_run` (detached, see 7), `org_chat_send`, `org_answer`, `org_stop`/`org_pause`/`org_resume`, each a thin wrapper over the existing `monomind.Org*` functions.
- Effort M. Verified in code.

### 7. `org run` blocks for the whole run
- Today: `monoagentcli org run <name>` "blocks until it completes" (`internal/cli/org/org.go:205-206`); `monomind.OrgRun` documents "minutes to hours" (`internal/monomind/org_run.go:15-22`). Its only flags are `--task` and `--dry-run` (`org.go:218-219`). An agent calling it from a shell tool hits its tool timeout, and killing the call kills the run's process group (`org_run.go:67-71`). The detached start already exists as `monomind.OrgRunStart` (`org_run.go:107`), used only by the workflow node and the GUI binding.
- Proposal: `org run --detach` that calls `OrgRunStart` and prints the run id, plus `org status --wait <seconds>` that returns when the state changes.
- Effort S. Verified in code.

### 8. Org memory search is not reachable
- Today: mono-agent proxies only `org memory <name> stats` (`internal/monomind/org.go:298-300`, `internal/cli/org/org.go:376-388`). monomind also has `search <query>` and `rules` (monomind `packages/@monomind/cli/src/commands/org-memory-command.ts:19,99`). The coder lead and dynamic workers cannot look up what a static org learned in earlier runs, and nothing puts dynamic-org results into any memory at all.
- Proposal: `org memory <name> search <query>` and `rules` in the CLI and as MCP read tools; mention them in the workspace rules (`internal/dynorg/workspace.go:94-100`).
- Effort S. Verified in code (both sides).

### 9. Results are reusable only inside one conversation
- Today: finished workers are kept per conversation (`internal/ai/chat_org_workers.go:12`, table `ai_chat_org_workers`), the latest 12 are loaded (`internal/dynorg/veterans.go:24`), and they are dropped with the conversation's access reset (`internal/ai/chat_access.go:159-166`). A new chat in the same folder starts from nothing: the same research is done and paid for again. Follow-ups to a veteran are also capped at 3 per turn (`conductor.go:216`).
- Proposal: a per-folder "earlier findings" index: when a worker finishes, store role, brief, report and files keyed by the chat folder; `org_roster` (or a new `org_recall <query>`) returns matching earlier reports from any conversation in that folder so the lead can reuse them or brief from them.
- Effort M. Verified in code (the scope); the reuse value is inferred.

### 10. Staffing a worker is a chain of serial subprocess and Jev calls
- Today: a spawn with nothing named runs `monomind pick --agents`, `monomind pick --skills`, `monomind org skills show` once per skill (each a new process with a 60 s timeout, `internal/dynorg/monomindlib.go:58,100-130,206-212`) and then up to four Jev calls for role, skill, model and effort (15 s each, `monomindlib.go:273`; `router.go:67,132`; `staff.go:253,312`), all one after another inside the `org_spawn` call. Nothing is cached except the registry. `org_roster` with a brief repeats the full staffing for up to four roles just to suggest a team (`plan.go:57-63`).
- Proposal: run the agent pick and skill pick concurrently; cache pick results and skill texts for the turn; ask Jev for model and effort in one question set; make `SuggestTeam` skip skills and effort.
- Effort S-M. Verified in code (the call chain); the time lost is inferred, not measured.

### 11. A worker allowed to spawn gets no roster and cannot stop or rate
- Today: a worker with `allow_spawn` gets only `org_spawn`, `org_wait` and `org_message` (`tools.go:125-136`), but its `org_spawn` schema still says "see org_roster" for runtime, model and role (`tools.go:86-89`). It cannot list ready models or registry agents, cannot stop a sub-worker that went wrong, and its sub-workers' results are never rated. A wrong model name costs it a failed call to learn the list from the error.
- Proposal: give spawning workers `org_roster` (their own sub-workers and the limits), `org_stop` scoped by `messageScope`, and `org_rate`.
- Effort S. Verified in code.

### 12. `files_changed` misses everything not done with an edit tool
- Today: changed files are collected only from edit/write/patch tool calls (`conductor_events.go:53-90`). Files changed by shell commands (formatters, code generators, `sed`, `git mv`) are missing, and a runtime with start-only or no tool fidelity (`types.go:79-81`) reports none. The lead then reviews or merges on an incomplete list.
- Proposal: in a git folder, take `git status --porcelain` before and after the run (isolated writers already commit per run) and report the union.
- Effort S. Verified in code.

## Blocked by a deliberate limit

- Org depth is two levels: sub-workers cannot spawn (`tree.go:13-18`, `tree.go:40-45`).
- Defaults of 6 workers and 3 at once per turn (`types.go:59`); 3 follow-ups per worker per turn; 3 skills per worker (`router.go:30`).
- One writer at a time unless the operator sets `--org-writers isolated` (`worktree.go:20-23`); it is off by default.
- Every worker is cancelled when the lead's turn ends (`conductor.go:268-276`), so no work continues in the background between turns.
- MCP: `org_grant_set` and `org_autonomy_set` only propose; `approval none`, level `full` and the policy are the user's (`monoagent_tools.go:414,432`). Gate approval is operator only (`org.go:414`).
- Workers on a runtime without caller tools under full access get no `ask_user`, no sub-workers and no `ui_render` (`ask.go:88-92`); the whole org is off when the lead's runtime lacks them (`internal/cli/chat/chat_org.go:30-42`).

## What I did not check

- Mission, pursuit and open-ended code paths in `internal/dynorg/mission_*.go` and `doomsday_*.go` (covered by #1838 and PR #1841).
- `internal/orgbridge`, `orgchat`, `orgdecide`, `orggroup`, `orgproposal` internals: I read only the `org send`, `org chat send` and group command entry points.
- The GUI side (`wails-app/`) and whether any of the above is GUI-only there.
- Whether monomind `agent exec` can accept input mid-turn (finding 2a) and how monomind's org runtime handles role-to-role messages and `org_recall`.
- Nothing was built or run; timings in finding 10 are read from the code, not measured.
- Open issues were checked by title only (the 50 open ones); none matched findings 1-4 and 6-12.
