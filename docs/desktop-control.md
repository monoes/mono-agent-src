# Desktop control (macOS; Linux and Windows untested)

Agents can read and operate native apps when the browser tools, nodes and APIs
technically cannot do a job. The build spec is
`docs/mastermind/plans/2026-12-30-desktop-control.md`; what agents are told is
`monoagentcli ref desktop`.

## Parts

- **Helper app** (`cmd/monoagent-desktop-helper`): the only process with the
  macOS permissions. It decides everything and serves
  `~/.monoagent/desktop/helper.sock`. It is started with `open`, never by
  running its binary.
- **Driver**: agent-desktop 1.4.1 (Apache-2.0, vercel-labs), downloaded by
  setup, pinned by SHA-256 and checked before every spawn.
- **Clients**: `monoagentcli desktop`, the `desktop_*` MCP tools, the app.

## Install

From a source checkout (the helper is built from source):

```bash
monoagentcli desktop setup --allow TextEdit,Notes   # prints the sudo commands
```

Run the printed commands yourself. The result is root-owned:
`/Applications/MonoAgent Desktop Helper.app` and the rules file
`/Library/Application Support/MonoAgent/desktop/rules.json`.

To try it without sudo:

```bash
monoagentcli desktop setup --dev --allow TextEdit
monoagentcli desktop doctor
```

The development helper is writable by your own processes, so it protects much
less. Its rules are `~/.monoagent/desktop/rules.dev.json`.

Then grant both permissions to the helper in System Settings: Screen Recording,
and the control pane ("System & App Protection Override" on macOS 27.3+).
Rebuilding the helper drops both grants.

## Permission model

- An app can be used when the admin rules file lists it, or after you click
  Allow in the dialog `desktop request` shows. The latter lasts until stop or
  the helper quits and is held only in the helper's memory.
- Steps that send, delete, buy, upload, confirm or are unknown show a second,
  one-time dialog bound to that exact target. These approvals are dialogs from
  the helper, not Human in Loop rows: a row in your own database could be
  written by any process of yours.

## Stopping

`monoagentcli desktop stop`, or quit the helper. `desktop resume` asks on
screen. Actions wait while you use the keyboard or pointer and are refused on a
locked screen. There is no global stop key yet: an Esc-twice hook needs an
event tap, which this cgo-free helper does not have.

## Limits of this version

- No check that the process answering the socket is the installed helper.
- The record is a SHA-256 chain in a user-writable file: it shows edits, not a
  rewrite of the whole file.
- Risk words are English only.

## Web page content in browsers

Browser page content is refused unless all of this holds:

- every kind of agent has Full access (or no approvals) in the browser
  permissions, because the helper cannot tell which kind is calling;
- no block rule covers the host, with or without a leading `www.`;
- the window has exactly one web area and exactly one address field the helper
  recognises (English names), which is not focused and shows a plain web host.

Agents cannot type in the address field, every click in a page is asked (or
pre-approved by a grant), frames stay closed and browser screenshots stay
refused. Chromium browsers expose page content only when started with
`--force-renderer-accessibility` or with accessibility otherwise enabled.

What this does not guarantee: the site is what the address field *shows*. Text
typed there and not submitted, by you or by another program, can differ from
the page on screen. The address field names have not been checked against real
accessibility trees of each browser; an unknown name keeps the page closed. A
process of your own user that can write the database can change the
permissions. A link you approve goes where it goes: the next page is closed if
its site is blocked, but the request was made.

## Saved replays

`monoagentcli desktop replay save <name>` (or `desktop_replay_save`) turns the
calling session's performed actions into
`~/.monoagent/desktop/replays/<name>.json`; `replay run` runs it. The helper
keeps the run log in memory only (the last 200 actions per session). The log
holds typed text, and a session name is a label rather than a credential, so
another process of your user that knows it can read that session's log.

- Refused at save: uncertain delivery, a failed expectation, an element only
  its position told apart, keys typed one by one.
- Typed values are inputs. `--keep-text` stores those that do not look
  sensitive; that check is a heuristic, so read the file.
- At run: elements are matched by role, name, description and path in the
  app's front window. Zero or several matches, an incomplete read, a refusal,
  an uncertain delivery or a missing expected result stop the run.
- Level 2 steps are asked on screen again, also under an open-ended grant. So
  is a step that was level 2 when recorded.

## Linux and Windows (never run)

The code compiles for both and nothing more has been checked. The driver files
are pinned from the v1.4.1 release.

| | Linux | Windows |
|---|---|---|
| Helper install | `/usr/lib/monoagent-desktop` (root) or `--dev` | `--dev` only |
| Standing rules | `/etc/monoagent/desktop/rules.json` | none: every app is asked |
| Caller check | `SO_PEERCRED` | peer PID and user SID |
| Dialogs | `zenity` (without it every answer is no) | message box; no typed phrase |
| Idle and lock | GNOME idle monitor, logind | `GetLastInputInfo`, input desktop |

Approval dialogs there are weaker than on macOS: on X11 and on Windows another
process of the same user can click them. Protected apps are recognised by
process name, and those names are unverified.
