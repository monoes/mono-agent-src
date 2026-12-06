# Reliability: why agent turns and runs fail or stall

Scope: coder turns, the coder host, mission workers and child sessions, and the runner (monomind `agent exec`).
Snapshot paths are relative to `/home/monoes/scratch/wt-enable` (v0.310.0). Static reading only; nothing was run.

## Summary

1. A turn is one runner call with no second chance: when it ends early (provider error, time limit, step limit, host restart), nothing continues it, and only masters with children and mission leads are ever looked at again.
2. Failure causes are lost on the way up: a master or lead sees "failed" or "no_finish" with no reason, a turn cut at the step limit reads as "completed", and a queued message that failed or expired is invisible to the agent that sent it.
3. The cheapest wins are in the host: one bounded continuation turn after a classified early end, the failure code in the status and digest, and a longer life for a master's queued messages.

## Findings, ranked by value

### 1. Nothing continues a turn that ended early
- **Today:** a coder turn is a single `monomind.Exec` call. When it fails, is interrupted, or is cut at a limit, the host only clears the session. A session without children that is not a mission lead is never looked at again, so an unattended agent stays idle until a person writes.
- **Evidence:** `internal/cli/chat/chat_coder.go:278` (one call, no loop); `internal/coderhost/host.go:189-204` (the watcher only settles); `internal/coderhost/checkin.go:63-68` and `:76` (check-ins are for masters with children and mission leads only).
- **Change:** when a turn of an unattended session ends with a host-classified early end (rate-limited, timeout, step limit, host restart, process gone), the host queues one continuation turn that resumes the bound runtime session with a fixed host-written message naming the cause. Count it in the existing host-made-turn streak so it cannot loop.
- **Effort:** M. **Verified in code.** Related: #1817 and #1811 (open-ended only), #1826 (missions only).

### 2. Only a 429 is retried, and only for about a minute (monomind)
- **Today:** `agent exec` retries a rate limit at most 3 times with waits capped at 30 s each. Overloaded (529), 5xx and network errors have no class of their own: they end the turn as `runner-error`. No layer above retries them. A limit that resets in an hour fails the turn, and the reset time is not passed up.
- **Evidence:** monomind `packages/@monomind/cli/src/orgrt/agent-exec-retry.ts:38-40` and `:122-141`; `agent-error-classify.ts:104-135` (no transient class); a search of `orgrt/agent-exec*`, `provider-limit*` and `claude*` for overloaded, 529, 503 and ECONNRESET found nothing. mono-agent: `internal/monomind/types.go:400-411` (no transient code).
- **Change:** in monomind, add a `transient` class (overloaded, 5xx, connection reset) with the same resume-safe retry, and put `retry_after_ms` or the reset time in the fatal `rate-limited` error. In mono-agent, the host re-queues the continuation of finding 1 for after that time.
- **Effort:** M in monomind, S in mono-agent on top of finding 1. **Verified in code** for the files named; the other runner files were not all read. **Belongs to monomind.**

### 3. A mission child that fails for any reason is "no_finish", and the cause is dropped
- **Today:** one turn is one attempt. A child whose turn hit a rate limit, the time limit or the step limit ends as `no_finish` exactly like one that gave up. The lead's task comment says "its session ended without finishing the task and left no report". If the failed turn wrote any prose, that prose is handed back as the task's report. The next attempt is a new session that starts over, and there are 3 attempts.
- **Evidence:** `internal/coderhost/missionchild.go:156-168` (reason picked without reading the turn's status); `internal/dynorg/mission_child.go:301-311`; `internal/cli/chat/chat_mission_children.go:195-235` (the report is the last prose of the last turn, whatever its status); `internal/coderhost/missionchild_store.go:52` (`MaxChildAttempts = 3`).
- **Change:** read the last turn's status and code when the row ends, store them on the end event and put them in the lead's comment. For a transient code, queue a continuation in the same child conversation instead of ending the row, and do not count an attempt. Do not treat the prose of a failed turn as a hand-back.
- **Effort:** M. **Verified in code.** Related: #1823, #1825.

### 4. A turn cut at the step limit is recorded as completed
- **Today:** `max_turns` and `tool_round_cap` give status `completed` with the limit only in the reason text. The check-in then reports `child_finished` and "last turn completed", so a master treats half-done work as done.
- **Evidence:** `internal/ai/chatevents/normalize.go:42-48`; `internal/coderhost/checkin.go:234-249` and `:276-284`.
- **Change:** carry a host-set flag (for example `cut: max_turns`) beside the status, show it in the digest and in `session_status`, and make it a trigger of the continuation in finding 1.
- **Effort:** S. **Verified in code.**
- **Also, inferred:** `ComputeTurnStatus` has no case for stop reasons `timeout` and `cancelled`. If a runner reports one without an error event, the turn reads as completed. `internal/agentroster/classify.go:78-83` handles that case, which suggests it can happen.

### 5. A master cannot see why a child failed, or that its own message was dropped
- **Today:** `session_status`, `session_list` and the check-in digest give the last turn's status word only. A queued message that failed to launch, expired, or was refused ends as a failed command that no tool or digest shows to the master that sent it.
- **Evidence:** `internal/coderhost/children_control.go:93-108` (no reason, no command list); `internal/coderhost/checkin.go:276-288`; `internal/coderhost/host.go:535-554` (the reason is only written to the command row); `expiredMarker` is read only in `store.go` and `parked_deliver.go`.
- **Change:** add `lastTurnCode` (the host's code such as `rate-limited`, `timeout`, `budget`, never agent text) to the status and the digest, and add the master's own failed commands since its last turn (`commandId`, host reason) to the digest.
- **Effort:** S. **Verified in code.**

### 6. A master's message to a busy child expires after 15 minutes
- **Today:** any queued send with an issuer is dropped after `MaxCheckinAge` (15 min). A child turn may run 60 min by default. So a direction sent to a child that is mid-turn is usually lost, silently (finding 5).
- **Evidence:** `internal/coderhost/store.go:66-70` and `:361-364` (`issuer != ''` uses the check-in age); `internal/cli/chat/coder.go:101-102` (defaults: 200 steps, 60 m).
- **Change:** give master sends the 6 h `MaxSendAge` that a person's message has, or let a newer send from the same master replace an older one instead of timing out.
- **Effort:** S. **Verified in code.** Related: #1815 covers only first messages waiting for capacity in open-ended runs.

### 7. A host restart costs the running turn its tools, or the turn itself
- **Today:** a running turn that the new host adopts keeps working with its session and task tokens revoked, so its host tools (mission, master, hand-back) refuse for the rest of the turn. A mission child in that state cannot hand its task back and ends as `no_finish`. A turn that cannot be adopted is stopped. In neither case is anything queued to pick the work up again.
- **Evidence:** `internal/coderhost/recover_v2.go:75-105` and `:124-172`; `internal/coderhost/host.go:140-154`.
- **Change:** after an adopted turn ends, or after recovery stops a turn, queue the continuation turn of finding 1 with the cause "the host restarted"; it starts with fresh tokens. Make the refused tool calls say "the host restarted; your tools return in your next turn".
- **Effort:** S on top of finding 1. Code path **verified**; what the agent sees from a revoked token is **inferred** (the tool error text was not traced).

### 8. A slow start fails the message for good
- **Today:** the host waits a fixed 20 s for the turn process to report admission. If it is late, or the process exits first, the send fails and is not tried again, although nothing was spent.
- **Evidence:** `internal/cli/chat/coder_host_exec.go:562`, `:627-635`; `internal/coderhost/host.go:426-449` (a failed launch ends the command).
- **Change:** when the process never reached admission, retry the launch once after a short wait, and make the wait a setting next to `--startup-timeout`.
- **Effort:** S. Code **verified**; that 20 s is exceeded on a busy machine is **inferred**.

### 9. An in-turn worker gets no retry for a timeout or a plain runner error
- **Today:** a worker moves to its next model only for auth, quota, rate limit, missing model or missing binary. A timeout or a generic runner error fails the worker at once. The lead must start it again, and each start counts toward the 12 starts a task may have.
- **Evidence:** `internal/dynorg/conductor_run.go:155-177` and `:218-224`; `internal/dynorg/mission_startrules.go:20-22`.
- **Change:** on a runner error with a bound runtime session, resume that session once on the same model before failing; treat a timeout with no output as unusable so the next model is tried.
- **Effort:** S-M. **Verified in code.** Related: #1825.

### 10. A full context is only compacted for claude, and only after a clean turn
- **Today:** compaction runs for a claude session after a successful turn whose cost is known. If the turn failed after the context warning, or the cap leaves no room, or the runtime is not claude, the only result is a notice "Consider a new conversation", which an agent cannot act on. The next turn resumes the same oversized session.
- **Evidence:** `internal/cli/chat/chat_coder_journal.go:314-316`, `:330-375`.
- **Change:** run the compaction before the next turn when the last one ended with the warning uncompacted; for other runtimes, start a new runtime session seeded with a host-made summary of the journal.
- **Effort:** M. **Verified in code.**

### 11. A conversation whose runtime session is gone cannot recover
- **Today:** every turn resumes the stored runtime session id. No handling was found for a runtime that no longer has that session (transcript removed, another machine, another runtime home), so each later turn would fail the same way.
- **Evidence:** `internal/cli/chat/chat_run.go:138`; a search of `internal/` for a resume-not-found fallback found none (the one place that clears the id is `internal/ai/chat_access.go:131`, not read in full). monomind has such a fallback for org sessions only: `orgrt/session.ts:113`, `:494`.
- **Change:** on a resume-not-found error, clear the binding and run the turn again in a new runtime session with a short summary of the journal.
- **Effort:** M. **Inferred** (the failing path was not reproduced or fully traced through `agent exec`).

### 12. Already filed, still a main cause of failed turns in long chats
- #1744: claude's cost for a resumed session is cumulative, so once a conversation's total passes the per-message cap every later turn fails with "spend cap exceeded". The runner half **belongs to monomind**. Not re-checked here beyond seeing `internal/coderhost/budget_resume_cumulative_test.go` in the snapshot.

## Blocked by a deliberate limit

- Tokens of an adopted turn are revoked on host restart (`recover_v2.go:75-80`); finding 7 works with that.
- Masters read host records only, never a child's text (`internal/mcp/session_tools.go:104`); finding 5 adds host codes, not text.
- After `CheckinLimit` host-made turns in a row a session waits for a person (`host.go:777-783`); findings 1 and 7 count inside it.
- `--timeout`, `--max-turns` and `--startup-timeout` are operator-only (`internal/cli/chat/coder_set.go:23`), so an agent cannot give a long job more time.

## What I did not check

- Nothing was built or run, so every finding is from reading; no failure was reproduced.
- The app (`wails-app/`) and the extension: how failed turns and held sessions are shown to a person.
- Workflow engine runs (`internal/workflow`), `aitask` supervision, the OpenAI-compatible API runner and org runs (`monomind org`).
- monomind beyond `agent-exec-retry.ts`, `agent-error-classify.ts` and searches of `orgrt/`: the per-runtime runners, the start-up watchdog and the claude SDK path.
- PR #1841 and the issues indexed in #1838 were excluded as asked; I read #1770 and #1744 and the titles of the other open issues, not their bodies.
- Windows and macOS process handling (`procbind`, job objects), and the pursuit loop's wake-up retries.
- Whether the closed issues named in #1770 (start-up watchdog, restart leaving several agents, stop during start-up) are fully fixed: I saw the fixes in code (`coder_startup_timeout.go`, `recover_v2.go`, `chat_journal.go:406-412`) but did not test them.
