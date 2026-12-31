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

## Missions

A mission chat has no desktop unless you choose its apps: **Desktop apps** in
the chat header, before the first message (`desktop_apps` in `coder sessions
settings set --patch`). Afterwards apps can only be removed. At each turn the
helper binds the turn's process and everything under it to that list and to one
desktop lease: its workers share it, other missions and agents get `busy` until
the mission's processes end. A process that detaches from its parent leaves the
binding, and so does everything if the helper restarts mid-turn; the rules file
and your dialogs still apply then.

## Full grant for an open-ended run

```bash
monoagentcli --profile <p> doomsday run "goal" --budget 5 --desktop
  # optional: --desktop-secret NAME [--desktop-secret-uses 10] --desktop-password-app 1Password
```

`doomsday start` takes the same flags; the app's start form does not offer it
yet. Before anything is made the command checks the helper, the driver hash,
the macOS permission, the stop switch, the screen lock, the coder host and the
named vault entries. Then the helper shows one dialog that states what you
accept; you type `full access to this Mac`. There are no approvals afterwards:
actions are recorded.

The boss of that run has the grant. It may lend it to one child session at a
time (`desktop lend`), never more than it has. Vault entries you named are
typed by the helper into password fields; models never see them. At a CAPTCHA,
2FA prompt or ban the run records it, skips the item and goes on. The Mac is
kept from sleeping while the grant lasts.

It ends with `desktop stop`, `doomsday stop`, the run's finish, a used-up
budget, or the helper or coder host quitting. The run ending by itself is
noticed within 15 seconds; a grant that is not renewed lapses in 2 minutes. A
grant cannot be given again to a run that lost it.

Who holds it is decided from the kernel's process tree: the helper believes
only the coder host named in the grant about which processes are turns. Nothing
an agent can send creates or widens a grant. Same-user limits: an agent with a
shell that already has macOS Accessibility through your terminal could click
the dialog itself; a user-writable (`--dev`) helper can be replaced; the
record and stop files are the user's. Vault entries are not limited to hosts
on the desktop, unlike `vault.use`.

## Stopping

`monoagentcli desktop stop`, the **Stop** button in the app's status bar, or
quit the helper. `desktop resume` asks on screen. Actions wait while you use the
keyboard or pointer and are refused on a locked screen.

**Esc twice** (within 0.6 s) stops desktop control while agents are using it (a
lease is held, or something was done in the last two minutes). It reads only
whether Esc is held on the physical keyboard. It needs the helper to be allowed
to read the keyboard: `monoagentcli desktop status` says
`stop key (Esc twice): on` or why it is off. If off, add the helper under System
Settings > Privacy & Security > Input Monitoring and restart it. Try it once
before relying on it.

## Limits of this version

- The client checks that the process on the socket runs the installed helper.
  This does not stop a process that opens the socket and then turns itself into
  the helper.
- The record is a SHA-256 chain in a user-writable file: it shows edits, not a
  rewrite of the whole file.
- Browser web content is always refused here, including on sites set to full
  access.
- Risk words are English only.
