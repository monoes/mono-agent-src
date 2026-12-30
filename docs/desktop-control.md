# Desktop control (macOS)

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
- Browser web content is always refused here, including on sites set to full
  access.
- Risk words are English only.
