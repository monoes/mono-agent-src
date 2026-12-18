# `/v1` on monomind `agent serve`

Protocol: monomind `doc/agent-serve-protocol.md` (capability `agent-serve`, unreleased, monomind local main `7f212d57b`).
Scope: the OpenAI-compatible `/v1` API only. Desktop chat, coder mode, workflows and orgs keep `agent exec`.

## Design: single-use pre-booted servers

The gateway keeps up to two `agent serve --max-concurrent 1 --max-warm 0` processes that have booted and
printed `ready` but have run nothing. A turn takes one, sends one `turn` frame, and on `done` closes its
stdin. The process exits and `Exec` returns, as with `agent exec`. A replacement is started in the background.
It is `agent exec` with the Node boot moved ahead of the request.

## Security comparison (written before building)

A long-lived shared `agent serve`, compared with `agent exec`:

| Property | exec | shared serve | verdict |
|---|---|---|---|
| monomind's own env and `TMPDIR` | per turn (the turn's folder) | fixed at server start; frame `env` reaches the agent only | weaker: hermes, cline and kimicode copy prompts to monomind's temp folder |
| hard stop of one turn | kill its process group | cancel frame only; killing the group kills every turn | weaker |
| teardown when the turn's slot is freed | monomind has exited | `done` while the server lives; a cancelled CLI may still be alive | weaker |
| state carried between turns (profiles, keys, conversations) | none | module state, caches, one process heap | weaker |
| binary and environment pinning | checked per turn | as at server start | weaker unless restarted |
| claude CLI reuse | none | only with `conversation` + `--resume` | **of no use to `/v1`**, see below |

`/v1` cannot use a kept claude CLI: a plain chat request never resumes a session, and a leg of a
conversation with tools ends in a cancel, which kills the CLI (protocol §4).

So a shared server buys `/v1` nothing that single-use pre-booted servers do not, and the single-use form
removes every "weaker" row:

| Property | single-use pre-booted serve |
|---|---|
| Tokens | No `/v1` turn carries a token. A spare holds no turn's prompt, env or credential. |
| Permissions / access | Same argument list as exec, sent as the frame's `args`. Spares are not tied to an access level and never run two. |
| Sandbox | Same plan and flags, `RequireSandbox` still refuses before anything starts. Linux agent box (`Box`) stays on exec. |
| Profile isolation | Same slot folder as `--cwd`, same per-turn prompt files. A process runs one turn of one profile. |
| Temp folder | The agent gets the turn's `TMPDIR` through frame `env`. monomind's own is a private per-process folder outside every turn's writable area, removed after it exits. |
| Account gate | `Exec` asks first, unchanged. Spares are started only while it passes and are discarded when it fails or the signed-in account changes. |
| Spend accounting | Same event loop and `TurnResult`. Serve also needs `agent-exec-turn-cost`, so a resumed turn's cost is its own. |
| Binary pinning | Same `bin`, `CheckOutside`, `PinEnvIn`. A spare is used only if the binary file is unchanged and the turn's environment (apart from per-turn keys) equals the one it started with; max age 5 minutes. |
| Concurrency slots | The limiter is untouched. `Exec` returns after the process exited. |
| Cancel | `cancel` frame and EOF; no signal to the server unless it does not exit within the grace period (the hung-process path exec has too). |
| Missing `done` / silent exit | The turn fails. Once the turn frame was written it is never run again. |
| CLAUDE.md, settings, MCP config | `/v1` turns load none, and a spare has run no turn, so nothing stale is kept. No CLI exists to send `close` to. |

Not shipped, because it cannot be kept as strict:

- **Claude CLI reuse** (`conversation`): no use for `/v1` as above; the frame never names a conversation.
- **Non-claude runtimes** on serve: their runners' use of monomind's own environment under serve is unverified
  (`--env` is refused, temp copies). They stay on exec.
- **Windows**: its job-object teardown under serve is unverified. It stays on exec.

One difference that remains: serve turns do not join the agent mesh, so an API turn no longer gets the mesh
preamble and unread mail in its prompt. That is stricter.

## Measured

`monoagentcli httpapi` (`-tags devaccount`) serving `/v1`, monomind `7f212d57b` built from source, the SDK's
bundled claude CLI, a local stub of the Anthropic API (no model calls), throwaway HOME, macOS, load 2-4.
Model `claude/haiku`, requests 1.5 s apart, two interleaved rounds, the first request of each process dropped.
Median milliseconds (min-max), n=20:

| arm | stream: first text | stream: total | non-stream: total |
|---|---|---|---|
| exec (today) | 452 (444-454) | 462 (453-464) | 461 (445-509) |
| exec, agent mesh off (benchmark-only patch) | 447 (445-464) | 458 (455-474) | 458 (454-514) |
| pre-booted serve | 183 (144-186) | 194 (155-197) | 195 (191-213) |

The saving, about 260 ms a turn, is the process boot and load; the mesh is not what makes the difference here.

Cost: two idle Node processes of about 135 MB each, gone 5 minutes after the last turn, and one boot per turn in
the background (exec pays that boot inside the request).

Four requests at once: two ran on spares (about 240 ms), two found none and ran as exec (about 1.8 s; exec with
the mesh takes about 1.8 s for all four).

Checked against the real protocol, through `/v1`: plain and streamed turns, a tool-call leg (same `tool_calls` as
exec), a client disconnect (claude gone at once; about 5 s with exec), four parallel turns, and no monomind
process left after the server stops.

## Found along the way

`/v1` turns on `agent exec` **join the agent mesh today**: the caller's prompt is prefixed with mesh
instructions, and with unread mesh mail where there is some, which is text from other agents on this machine
in the prompt of an API key holder's turn; claude then also makes a session-title request (the stub saw two
model requests per turn, and the reported cost was double the served turn's). Served turns do neither. Exec
turns (the fallback) still do. Setting `MONOMIND_MESH_AUTOJOIN=0` in the turn's environment would stop it; this
change does not do that.

## Not verified

- Real model turns, and so real spend figures.
- The installed (non-bundled) claude CLI, a signed-in account (the measurement used a development build), real
  account switching and logout between processes.
- Linux and Windows at run time (both vet; serve is off on Windows).
- Resumed tool legs (`--resume`) on serve against real claude.
- Memory and process behaviour over hours, and behaviour under heavy load.
