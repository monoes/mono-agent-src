# Open-ended (doomsday) mode: what would let the boss and sessions do more

## Summary
- The boss can start sessions but has no tool to read what they wrote, and every spawn it makes is refused once by a rule meant for leads that could do the work themselves.
- Parallel directions share one folder and one model, and the boss sees its own run (criteria, directions, spend) only as counts through a hidden shell command.
- Nothing here was run. All evidence is from reading the snapshot (v0.310.0) and three hunks of PR #1841; items already in #1838 / #1841 are left out or only linked.

## Findings, ranked by value

### 1. The boss cannot read what a session below it wrote (research reports above all)
- **Today:** the boss is told to "read their reports as data" and to cite research reports as evidence, but no tool returns a child session's text. A research session runs scoped (no folder, read only), so it cannot leave a file either.
- **Evidence:**
  - `internal/cli/chat/coder_boss_first.go:26` (the instruction), `internal/dynorg/mission_evaluate.go:54` (evidence = references to research reports).
  - `internal/mcp/session_tools.go:104` and `internal/coderhost/children_control.go:91-108`: `session_list` / `session_status` hold "records of the host only, never text an agent wrote".
  - `internal/coderhost/checkin.go:14-19`: the wake digest carries no agent text; PR #1841's `bossDigestText` keeps that.
  - `internal/coderhost/children.go:85`, `:356`: research is scoped with `cwd ""`.
- **Proposed change:** a `session_report` tool for a child (bounded text stored on its task session, marks a research session done) and a `session_read_report` tool for its ancestors, returned wrapped as data. Name new report ids in the wake digest.
- **Effort:** M. **Status:** verified in code that no tool exists. Inferred: the boss may be able to reach the text with `monoagentcli chat history turns|events` from its shell (no user-only check found in `chat_history*.go`), but nothing tells it so. Inferred: I found no code that moves a research task session to `done` when its turn ends (`checkin_reeval.go:184` only reads that state).
- **Related:** #1818 (judge gets no evidence) is the same gap one level up.

### 2. Every spawn by the boss is refused once with "doable in this session"
- **Today:** the spawn advisory refuses a "small scope" once. The boss holds no tasks, so it passes no `task_ids`, which reads as zero open tasks = small. Each research or direction spawn therefore costs two calls and a refusal row in the ledger, although the boss's role forbids it to do the work itself.
- **Evidence:** `internal/coderhost/sessionspawn_store.go:44-46` (no ids → `FactsOf(nil)`), `spawnadvice.go:116-118` (`Small()`), `:147-156` (refused once), `sessionspawn.go:165-175`. PR #1841 keeps it: its test helper `spawnAsLead` retries after the refusal.
- **Proposed change:** skip the advisory when the caller is the stamped boss of a running run, or when no `task_ids` are given for kind research/direction.
- **Effort:** S. **Status:** verified in code.

### 3. All sessions of a run write in the same folder
- **Today:** a lead's spawn refuses `cwd`, so every direction and task session works in the boss's checkout. Two directions that write at the same time collide; there is no branch per direction and no merge step for the boss.
- **Evidence:** `internal/mcp/session_tools.go:166-168` ("a lead's session works in the lead's folder; cwd is not taken"); no worktree code in `internal/coderhost` (grep for worktree/isolat finds only the spawn reason name, `spawnadvice.go:19`). Worker-level worktrees exist only inside one turn (`internal/dynorg/worktree.go`).
- **Proposed change:** give a direction session its own git worktree and branch when the reason is `parallel` or `isolation`, and give the boss a merge tool modelled on `org_merge`.
- **Effort:** L. **Status:** verified in code that no session-level isolation exists; the collision itself is inferred.
- **Related:** #1823, #1824 (same problem for isolated workers inside a mission turn).

### 4. Children are locked to the boss's runtime and model at spawn
- **Today:** a child always starts on the boss's own runtime and model; naming another is refused. The boss can change the model only afterwards, one call per session, same runtime only, three times at most. A boss on a strong, costly model staffs every doer and researcher with it by default.
- **Evidence:** `internal/coderhost/children_tree.go:16-24`, `internal/dynorg/mission_session_spawn.go:77-78`, `internal/coderhost/doomsday_model.go:20`, `:104-112`.
- **Proposed change:** accept `model` at spawn for the boss under the rules `checkModelChange` already applies (a working roster model), so the first turn runs on the right model. Allowing another runtime is the larger step and may be a deliberate rule (it returns `ErrAccess`).
- **Effort:** S for model at spawn, M for runtime. **Status:** verified in code.

### 5. The boss has no structured view of its own run
- **Today:** criteria, directions and judge results reach the boss only through `monoagentcli doomsday status` and the hidden `doomsday strategy …` commands, run from its shell. Those views are counts and capped titles: no per-criterion reading, no direction rationale, no ranking. `session_boss_finish_ready` returns one reason string. So the boss cannot tell which criterion the judge thinks is unmet.
- **Evidence:** `internal/cli/doomsday/strategyrender.go:15-18` (redacted by construction), `:37` (criteria as reading → count), `:60-69`, `:81-90`; `strategyverbs.go:23-27` (hidden); `internal/mcp/boss_tools_finish_ready.go:91`; `internal/cli/chat/coder_boss_first.go:28`, `:50`.
- **Proposed change:** one read tool, `session_boss_overview`: each criterion (id, charter text, judge reading as an enum, counted progress), each direction (id, title, state, criteria ids, linked session), run budget left, and the sessions below. Enums and ids only, so no judge text is exposed.
- **Effort:** M. **Status:** verified in code.
- **Related:** #1837 (wake lists directions without criterion id), #1834 (same data missing in the UI).

### 6. Criteria ids and charter terms are given to the boss once, in its first message
- **Today:** `session_boss_strategy_propose` needs criteria ids. They are only in the first turn's text. On a long run the runtime will compact that conversation, and `doomsday status` prints lifted lines and counts, not the criteria.
- **Evidence:** `internal/cli/chat/coder_boss_first.go:45-48` (terms only in `BossFirstTurnText`), `internal/mcp/boss_tools_strategy.go:69`, `internal/cli/doomsday/command.go:504-513`. No compaction or notes store for a session in `internal/coderhost` (grep).
- **Proposed change:** put the charter terms in the boss's per-turn system prompt (PR #1841 adds `bossSystemPrompt`, the natural place) or return them from the overview tool in finding 5. A small notes ledger for the boss would also survive compaction.
- **Effort:** S. **Status:** verified that the terms are sent once; the loss after compaction is inferred. Compaction behaviour belongs to **monomind**.

### 7. `session_list` shows no progress or spend for a child
- **Today:** a child's row has state, last turn status, budget and carve, but not what it spent, its task session id, kind, title or task counts. The boss must match conversation ids against `task_session_list`, which lists every session of the profile.
- **Evidence:** `internal/coderhost/children_control.go:93-108`, `:129-147`.
- **Proposed change:** add `taskSessionId`, `kind`, `title`, `spentUsd` and the task counts to `ChildStatus`.
- **Effort:** S. **Status:** verified in code.

### 8. A finished direction keeps holding its budget
- **Today:** an open child session holds the larger of its budget and its spend; only a closed one holds its spend alone. Closing is the operator's, and the boss has no tool that closes a child's task session. With no person in a run, money given to a finished direction stays unavailable to the next spawn.
- **Evidence:** `internal/tasks/reservation_commit.go:71-73`, `:144-147`; `internal/dynorg/mission_prompt_phases.go:28` ("only the operator closes"); boss tool list in `internal/mcp/boss_tools.go:50-82`.
- **Proposed change:** let the boss close a session below it that reports finished, which returns the unspent part.
- **Effort:** S–M. **Status:** the holding rule is verified; that nothing else closes the session in a run is inferred.
- **Related:** #1815 (slots never freed) is probably the same root; check before filing.

### 9. Spawn texts and the direction lead's prompt still speak of an operator
- **Today:** the spawn tool and its result tell the boss the new session's plan "waits for the operator's approval", though the boss approves it. A direction lead in a run gets the mission prompt: ask the person with `ask_user`, never approve, only the operator closes.
- **Evidence:** `internal/dynorg/mission_session_spawn.go:67`, `:110`; `mission_prompt_phases.go:23`, `:26-29`.
- **Proposed change:** in a running run, word these for the boss (the boss approves; ask upward with `session_ask_ancestor`).
- **Effort:** S. **Status:** verified in the snapshot. PR #1841 changes the boss's prompt; I did not see it change these texts (inferred).
- **Related:** #1812, #1827.

## Blocked by a deliberate limit
- A new session takes at most 40% of what its parent has left, 20% by default (`sessionspawn.go:34-38`), so budget thins quickly by depth.
- 12 live sessions per tree and 6 spawns per 10 minutes (`children.go:56-61`); working depth 3, hard limit 4.
- A child's access is never full (`children.go:165-166`).
- The boss cannot open the control room (`doomsday overview` refuses an agent, `coder_boss_first.go:50`); judgment text is never shown (`strategyrender.go:15-18`).
- Model changes by the boss: 3 per session, same runtime (`doomsday_model.go:20`).

## What I did not check
- The bodies of #1810–#1836 (I read #1837, #1838 and the titles), so findings 1, 8 and 9 may overlap #1814, #1815 or #1827 more than I state.
- PR #1841 beyond the boss prompt, `checkin_boss.go` and the `sessionspawn.go` hunk.
- The monomind runner, the app UI, the resource governor, the finish driver and verifier, and how a scoped research session reaches the web.
- Whether the boss's shell can really run `chat history` inside its box, and whether the boss can send the person a note outside the failure paths.
- Nothing was built or run; no live run was observed.
