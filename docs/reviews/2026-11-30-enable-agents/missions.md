# Missions: what would enable agents more

Area: mission mode (throughput, parallel workers, planning, handoffs, tools the lead and workers lack). Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). Paths are under `internal/`.

## Summary
- The biggest gaps are in handoffs: a retried worker is not told why the last attempt failed, the lead cannot answer a worker's question or see a running worker's progress, and workers share no mission-wide context.
- Throughput is held back by two defaults that work against each other: missions in a git repo get isolated writers, which silently turns off sessions of their own, and concurrency stays at 3.
- After approval the lead can only add, split or reword tasks; it cannot rewire dependencies, files or executors, and every status read is a full dump of the plan.

Everything in #1838 and PR #1841 is left out (100 s `org_wait`, next-turn queueing, first verifiers, lost isolated work, merge-before-dependents, start limit, prompt/tool mismatch, blocked tasks, stuck wake-ups).

## Findings, ranked by value

### 1. A retried worker is not told why the last attempt failed
- **Today:** a failed verification sends the task back to Ready with a note "the next worker reads". The next worker's brief does not carry it, nor the earlier worker's report or branch. It starts blind and can repeat the same mistake until the retry cap blocks the task.
- **Evidence:** `dynorg/mission_brief.go:23-67` builds the brief from goal, notes, acceptance and dependencies only. `failureNotes` (`dynorg/mission_verify.go:337`) is used only by `mission_status`, `mission_report` and `mission_finish` (`mission_tools_plan.go:361`, `mission_exec_tools.go:188`, `mission_final.go:244`). The note is stored as a `verify_failed` event, not in the task notes (`tasks/session_work.go:366`). The verifier is told "the next worker reads it" (`mission_verify.go:216`).
- **Change:** add an "Earlier attempts" section to `buildTaskBrief`: failure notes, the last report, crash or timeout comments, and the earlier branch when there is one.
- **Effort:** S. **Verified in code.** Related: #1823 (retry from the earlier branch) does not cover the notes.

### 2. The lead cannot answer a worker's question
- **Today:** a worker has two ways to ask, and neither reaches the lead that wrote the plan.
  - `ask_user` goes to the person. Unanswered after 10 minutes, the worker goes on with its best guess.
  - `task finish --question` parks the task in Review "for the operator", and it cannot be verified until answered.
  - `org_wait` shows the lead the question text, but the lead has no tool to answer it.
- **Evidence:** `dynorg/ask.go:37,48-61` (person only, 10-minute timeout); `conductor.go:298-299,308` (`Question` in `WorkerInfo`); the tool switch in `tools.go:167-288` has no answer tool; `mission_verify.go:138-139` and `tasks/session_work.go:301-302` (a question waits for the operator).
- **Change:** an `org_answer` tool for the lead, fed through the same `AnswerSource`. Route a worker's question to the lead first and to the person only when the lead passes it on. Let the lead send a `--question` task back to Ready with its answer added to the brief.
- **Effort:** M. **Verified in code** (the operator's own answer path was not traced).

### 3. The lead cannot see or steer a running worker
- **Today:** while a worker runs, `org_wait` returns its status and changed files only. There is no last activity, elapsed time, tokens or text so far, though all of that is already journaled for the GUI. `org_message` is refused while the worker works, so a wrong turn can only be stopped and restarted from scratch.
- **Evidence:** `conductor.go:304-318` (`infoLocked`), `conductor.go:471` (report only when finished), `conductor.go:553-554` ("still working; org_wait for it first"), `workerstream.go:43-56,123-146` (text and usage go to the journal only).
- **Change:** add `progress` to `WorkerInfo` for running workers: elapsed, tokens, cost, last tool, last few hundred characters of text. Queue an `org_message` sent to a running worker and deliver it when its run ends, without spending one of its 3 follow-ups.
- **Effort:** S for progress, M for the queued message. **Verified in code.** True mid-run steering would need monomind support: **inferred**, monomind was not read. Mark that part for monomind.

### 4. Isolated writers silently turn off sessions of their own
- **Today:** a mission in a git repo defaults to isolated writers. With isolated writers no task ever goes to a session of its own, so every task dies with the lead's turn. `own_session` marks are still accepted, and neither the plan result nor `mission_next` says they will not be used.
- **Evidence:** `cli/chat/chat_mission.go:136-141` (isolated by default in a git work tree); `dynorg/mission_child.go:90-92` ("v1: a writer in its own worktree stays in-turn"); `mission_child.go:343-375` (the note covers only a host that is not ready); `conductor.go:270-276` (`Close` cancels all workers).
- **Change:** short term, say so in the `mission_plan`, `mission_add_tasks` and `mission_next` results. Real fix: give a child session a worktree of its own and merge its branch like a worker's.
- **Effort:** S for the note, L for the fix. **Verified in code.** Related: #1826 (queues the next turn, does not make tasks outlive one).

### 5. A mission turn still runs only 3 workers at once
- **Today:** a mission raises the worker cap from 6 to 12 and turns on parallel writers, but the concurrency default stays 3, and verifiers use the same slots. A plan whose parallelism is 8 runs 3 wide.
- **Evidence:** `dynorg/types.go:59` (`MaxConcurrent: 3`); `cli/chat/chat_org.go:164,192` (only `MaxAgents` gets a mission value); `dynorg/mission_cap.go:5-8,19-28` (verifiers are outside the agent cap, not the concurrency cap); `mission_sched.go:474-476`.
- **Change:** a mission default for concurrency when the operator set none, as `missionMaxAgents` does, for example `min(plan parallelism + 2, 8)`. An operator's value stays authoritative.
- **Effort:** S. **Verified in code.** The right number is a judgment call.

### 6. The lead cannot rewire an existing task
- **Today:** `mission_replan` edits only title, notes and acceptance. The lead cannot change a task's dependencies, files, size or suggested executor, and cannot remove a task. A wrong `files` list keeps blocking parallel work or lets two writers collide. A missed dependency can only be fixed by adding a new task.
- **Evidence:** `dynorg/mission_replan_edit.go:14-19,101-108`; the planning tools in `mission_tools_plan.go:17-24`. The CLI already has `task session ... depend` and `undepend` (`cli/task/session_task.go:339,380`), which the lead's tools do not use.
- **Change:** let `edit` also take `depends_on`, `files`, `size` and `executor` for tasks that have not begun, with the same validation as a plan.
- **Effort:** M. **Verified in code** (whether the store accepts these edits from the planner was not checked). Related: #1821 covers dropping a blocked task only.

### 7. Workers share no mission-wide context
- **Today:** a brief carries the goal (2,000 characters), the task's notes and the results of direct dependencies (1,500 characters each). Conventions, decisions made on the way and findings of unrelated tasks reach a worker only if the lead rewrites task notes one by one.
- **Evidence:** `dynorg/mission_brief.go:11-17,28-46`.
- **Change:** a session-level "working notes" text the lead sets with one tool call and every later brief includes, fenced like the goal.
- **Effort:** S to M. **Verified in code** that nothing like it is in the brief.

### 8. Workers cannot hand back structured results or propose follow-up work
- **Today:** a worker has three commands: comment, artifact, finish. Work it discovers goes into free text. The lead sees that text cut to 600 characters in `mission_report`, and dependents see 1,500.
- **Evidence:** `dynorg/mission_brief.go:57-62`; `mission_exec_tools.go:187` (600); `mission_brief.go:15,75`.
- **Change:** a `task propose` command for a bound worker (title, acceptance, files) that lands as a proposal the lead accepts with `mission_add_tasks`. Ask for a fixed report shape (done, checked how, left open, follow-ups) and keep the "left open" part uncut.
- **Effort:** M. **Verified in code** for the bounds and the command list. That nothing else carries proposals is **inferred**.

### 9. `mission_session_spawn` offers a reason it then refuses
- **Today:** the tool lists `different_access_or_model` as a reason to spawn, and in the same schema says another runtime or model is refused. A lead that wants a cheaper or stronger model for a direction cannot get one, and loses a call finding out.
- **Evidence:** `dynorg/mission_session_spawn.go:65,73,77-78`; `coderhost/spawnadvice.go:20` ("another access level, runtime or model"); same text in `mcp/session_tools.go:86,98-99`.
- **Change:** allow any ready roster model the operator's purposes permit for a child session, or rename the reason to `different_access`.
- **Effort:** S for the wording, M to allow it. **Verified** in the tool text. The host's refusal itself is **inferred** from that text.

### 10. Every status read is a full dump of the plan
- **Today:** `mission_status` returns every task and 20 events. `mission_report` returns up to 200 tasks, each with evidence and results. Neither takes a filter. A check-in wake carries counts only, so each woken turn starts with one of these dumps on a growing context.
- **Evidence:** `dynorg/mission_tools_plan.go:92-94,340-365`; `mission_exec_tools.go:157-193`; `coderhost/checkin_mission.go:160-174`.
- **Change:** optional `task_ids`, `only` (open, review, blocked) and `since_event` arguments. Default `mission_status` to open tasks plus counts.
- **Effort:** S. **Verified in code.** The token cost was not measured. Related: #1828 covers `org_wait` reports only.

### 11. `mission_next` staffs every ready task again on every call
- **Today:** each pass calls `chooseExecutor` for every ready task before checking whether it can start. That includes tasks that only wait, and calls with `start=false`. Tasks without a suggested executor go through `SuggestTeam`, which staffs one worker per concern.
- **Evidence:** `dynorg/mission_sched.go:352-359,412-428`; `dynorg/plan.go:48-65`.
- **Change:** check `cannotStart` first where the answer does not depend on the executor, and cache the choice per task for the turn.
- **Effort:** S. Call path **verified**. That a staffing call costs a model call (Jev) is **inferred**: `staff.go` was not read.

### 12. Plan review costs the lead three calls and the prompt is stale
- **Today:** after `mission_plan` the lead must itself spawn the reviewer on the returned brief, wait, then replan. That worker counts toward the turn's worker cap. The prompt still calls shared writers "the default" and says replan can only add and split.
- **Evidence:** `dynorg/mission_tools_plan.go:301-303`; `mission_prompt.go:21-22`; `mission_cap.go:23-28` (only task-bound spawns are outside the cap); `cli/chat/chat_mission.go:136-141`.
- **Change:** let `mission_plan` start the reviewer itself and return its id, outside the cap. Build the two prompt sentences from the live writers mode and the real replan fields.
- **Effort:** S. **Verified in code.** Related: #1827 (other prompt mismatches).

## Blocked by a deliberate limit
- Plan approval, closing, verdicts and budget raises are the operator's (`mission_prompt.go:23,27`).
- The 12-workers-per-turn cap and concurrency are operator-only settings, at most 20 and 10 (`cli/chat/coder_set.go:108-119`).
- Mission child sessions are off until the operator enables them (`coderhost/mission_children_switch.go:10-24`).
- A worker gets at most 3 follow-ups per turn (`conductor.go:216`). A plan gets 2 review rounds (`mission_plan.go:19`). Size `l` tasks are refused.
- The check-in digest carries numbers only, never agent-written text (`checkin_mission.go:11-14`).

## What I did not check
- Nothing was run: no build, tests or real mission. Every finding comes from reading the snapshot.
- PR #1841 was read by its description only, not its diff. A finding here could already be touched on that branch.
- monomind (the runner) was not read, so mid-run steering in finding 3 is an assumption.
- Not read: `staff.go`, the tasks store's edit rules, the coder host's child-session code, pursuit, open-ended mode, the GUI and the MCP mission tools.
- Issues #1810-#1822 and #1829-#1836 were read by title only. #1823-#1828 and #1837 were read in full.
