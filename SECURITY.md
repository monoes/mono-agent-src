# Security Policy

Mono Agent is a workflow automation tool that runs on your machine. This document explains
how to report vulnerabilities, what is in scope, and how your data is handled.

## Reporting a Vulnerability

Please report vulnerabilities privately — do **not** open a public GitHub issue.

- **GitHub private vulnerability reporting** (preferred):
  https://github.com/monoes/mono-agent/security/advisories/new
- **Email**: security@monoes.me

Include reproduction steps, affected commands/versions, and impact assessment
where possible. We aim to acknowledge reports within 72 hours and will
coordinate a fix and disclosure timeline with you. Good-faith research into
the security of this project is welcomed; we will not pursue legal action
against reporters who avoid service degradation, data exfiltration, and
privacy violations.

## Supported Versions

| Version | Supported |
| ------- | --------- |
| latest release | ✅ |
| older releases | ❌ — please update before reporting |

## Scope

Mono Agent is a desktop/CLI automation platform that runs on your machine
and signs in to monoes.me. In scope:

- The `monoagentcli` binary and the Go packages under `internal/`
- The workflow engine, node implementations, and CLI surface
- The MCP server (stdio JSON-RPC) for AI agents
- The encrypted secrets vault (see below)
- The assistant chat tool surface (`monoagentcli chat --tools` — see
  [Assistant tools](#assistant-tools-chat---tools) below)
- The browser-extension bridge and bundled deployment scripts
- The monoes.me session (`internal/account`: token verification, the sign-in on
  disk, the gate) and what it sends ([Network use](#network-use-telemetry-and-crash-reporting))

Out of scope:

- Vulnerabilities in third-party services Mono Agent can connect to
  (report those to the service operator)
- Issues in user-authored workflows or user-installed action templates
- Credential leaks caused by how a user configured their own environment
- Removing the sign-in requirement from a binary you built or patched yourself
  ([a product check](#the-sign-in-requirement-is-a-product-check))

## Secrets Vault

Credentials (API keys, OAuth tokens, website logins) are stored in an
encrypted vault, never in plaintext on disk. The design is described in
[docs/superpowers/specs/2026-07-13-secrets-vault-design.md](docs/superpowers/specs/2026-07-13-secrets-vault-design.md)
and implemented in [`internal/secrets`](internal/secrets):

- Data is encrypted with AES-256-GCM using per-profile data-encryption keys
- Key-encryption keys are backed by the OS keyring (macOS Keychain,
  Windows Credential Manager, Linux Secret Service) via go-keyring
- Plaintext values are only decrypted in memory when a workflow runs or when
  you explicitly run `monoagentcli secret reveal <name> --reveal`

### Who can read a decrypted secret

The commands that print a decrypted value (`secret reveal --reveal`,
`secret export`, `connect get-oauth-client --reveal`, `profile info get
--reveal`, `node run vault.secret_get`, `workflow run --full-outputs`) and
`api key create` are refused (exit 3, `operator_only`) to a process the CLI
recognises as an agent, the in-app chat or a workflow run. By default no
secret resolves in a workflow you haven't approved, or in a step an agent
runs on its own (`node run`, MCP `node_run`); `secret agent-access on` lifts
these reference restrictions for the profile. The Reveal level additionally
permits plaintext retrieval with `secret reveal` and `vault.secret_get`, as
described under "Letting agent-written workflows read the vault" below.

This is a deterrent against mistakes and instructions planted in pages or
messages, not a barrier:

- An agent is recognised by markers in its environment. On Linux, markers
  in its parent processes count too, up to 32 levels; a deeper chain
  counts as marked, which also refuses your own terminal when it runs
  that deep (nested multiplexers or containers). A process whose marked parents have exited (`setsid`)
  is treated as you, and so is any process on macOS and Windows that clears
  its environment.
- The desktop app reveals by running the same commands as you. The CLI
  can't tell the app from an agent that runs them from an unmarked process.
- A workflow you approved resolves its secrets whoever runs it, and a value
  a step outputs under a field name the redaction doesn't know shows in its
  output. Only the references written in it resolve, though: one that the
  run's data or an expression produced (an agent's `--input`, a webhook
  body, a parent workflow) is refused, so the caller can't choose which
  secret a workflow reads.
- The HTTP API's `X-Full-Outputs: 1` gives whoever holds an API key
  unredacted outputs.
- A saved connection's token goes only to the host the connection names
  (its base URL). `http.request` and `http.graphql` send it to another
  address, or through a proxy, only when the address is written in a
  workflow you approved; an agent's `node run` and a workflow you haven't
  approved are refused (see "Where a saved connection's secret goes"
  below). A redirect to another host drops the credential and isn't
  followed when it would resend the request's body.
- `mcp.call` sends a vault server entry's headers only to the entry's own
  url, and doesn't follow a redirect to a loopback, private or link-local
  address.
- The extension commands that redirect the browser are yours: see
  "Extension commands that only the user runs" below.
- Opening a page in your browser for an OAuth connect or the monoes.me
  sign-in is yours too: an agent's turn is refused before anything opens or
  listens and is told to run the command in your terminal. The OAuth flows
  ask `connections.BrowserRefusal`, which is nil (meaning "open") unless the
  host sets it, so a program that embeds the package must set it;
  `cmd/monoagentcli` registers it in `init()`.
- Writing secrets, connections and profiles stays open to an agent on
  purpose (`secret add|update|rm`, `connect save|set-oauth-client`,
  `profile create`): none of them shows a decrypted value. The exception is
  the HTTP API's own bearer, the vault entry `httpapi-token`, which only you
  write, since whoever sets it chooses what the API accepts. That one name
  is refused in the secrets package itself unless the write comes from the
  server or your own command, so a new writer can't reach it by accident.
- An agent with full access to your computer can do anything you can,
  including reading the keyring.

### Letting agent-written workflows read the vault

Each profile offers three levels through the Vault page and
`monoagentcli --profile <profile> secret agent-access [strict|use|reveal]`:

- **Strict** (default): no additional agent permission to use or retrieve vault secrets.
  Workflows explicitly approved by the operator retain their existing permissions.
- **Use without revealing** (`use --yes`): supported tools and workflows may
  resolve literal `@secret:` references. Direct plaintext retrieval stays refused.
- **Reveal** (`reveal --yes`): additionally permits `secret reveal --reveal` and
  `vault.secret_get` to retrieve plaintext. Internal authentication-token entries
  remain excluded. Plaintext reads recheck scope and expiry and write a name-only audit.

Existing grants become Use. `on` remains a compatibility alias for scoped Use,
with its existing required `--host` or `--any-host`; `off` aliases Strict.
The new `use` and `reveal` commands default to any host; Reveal cannot be
host-bound because plaintext leaves the controlled tool interface. Passwords
remain encrypted on disk at every level. Turning access off blocks subsequent
reads; values an agent already retrieved cannot be recalled.

- **Who sets it.** Only you: the command is refused (exit 3,
  `operator_only`) to an agent, the chat or a workflow, and so is clearing its
  audit. It lives in `profile_agent_secret_access`,
  outside any workflow definition, so no import or settings key can turn it on.
- **Default.** Off. A profile with no row behaves as before.
- **Scope.** `--secret NAME[,NAME...]` limits it to those vault entries (default
  all); `--expires 24h` ends it after that long (an expired grant is off);
  `--host HOST[,HOST...]` limits where a secret may be sent under Use. The
  legacy `on` alias requires `--host` or `--any-host`; `use` defaults to any host. The grant is read again at every
  resolution, so `agent-access off`, a narrower grant or an expiry stops
  a run already under way at its next read.
- **Where a secret may go.** With `--host`, a request of `http.request`,
  `http.graphql` or `mcp.call` (http), or the connection of a `trigger.sse`
  node, that carries a secret read under the switch (in its address, headers
  or body) is refused unless its host is on the list. A saved connection's
  token still goes only to the host the connection names, because the run
  stays unapproved (an agent's workflow sets no connection host of its own).
  With `--any-host` an agent's workflow can send an allowed secret to any
  address it names; use it only for a profile whose secrets you accept an
  agent using. That is the accepted risk of the broad mode.
- **Audit.** Each secret an unapproved run reads under the switch is
  recorded by name (workflow, run, step and time; never the value):
  `secret agent-access audit [--json]`; only you clear it (`--clear`). A read
  whose audit row cannot be written is refused.
- **Values in outputs under Use.** `vault.secret_get` stays refused to an unapproved
  run. Reveal explicitly permits its plaintext output. The values the run
  itself resolved
  (6 characters or more) are masked, wherever they occur, in the step inputs,
  outputs and errors it stores, so they don't show in `workflow_executions`,
  MCP or `--full-outputs`.
- **Masking is best-effort, and the switch trusts the workflow.** Masking
  matches values as text. It also covers the common forms a step derives from
  a value (base64 standard and URL, URL-encoded, JSON-escaped, upper and lower
  case, `-` and `_` swapped, hex), follows a sub-workflow the run calls, and
  survives a pause and resume. Any expression or code step can still transform
  a value into a form nobody listed (split it, reverse it, hash part of it),
  and a transformed value is not masked. The host check does not depend on
  recognising it: once any step of a run (or of the run that called it) has
  read a secret under `--host`, every request of `http.request`,
  `http.graphql`, `mcp.call` and `trigger.sse` in that run, proxy and
  redirect hops included, goes only to the listed hosts. A run that never read
  a secret sends anywhere, as before. The snapshot of a run paused while it
  holds such values (a wait or a review) is stored sealed under the profile's
  vault key, not as plain text.
  So `agent-access on` effectively trusts the agent-written workflows with
  the secrets and hosts you name: grant only secrets you accept an agent
  using, and prefer a short `--expires`.
- **Held sends keep a reference, never the value.** A send an agent's run
  holds for approval does not store a secret the run read: the card, its
  replay and its Communications row hold `[[held-secret:NAME:tag]]` (shown
  as `<NAME secret, held>`), and the card keeps only a hash of the tag. At
  approval the grant is read again (off, expired, narrowed or host-bound
  against it: refused, the card stays pending, nothing is sent), the read is
  audited by name (`workflow_id` `hil-approval`), and what the send returns
  is masked before it is stored. A literal `@secret:` in any held send is
  refused at approval, whatever its spelling, so an agent cannot write a
  reference of its own. A send whose secret appears encoded, or under a name
  with characters a reference cannot carry, is not queued; the workflow
  Human-in-Loop node queues no item (or message) that carries one. Cards (and
  their Communications rows) written before this change are scrubbed before
  they are read, as long as a grant names their secrets: only cards older than
  a cutoff stored once in `settings` (`hilscrub.cutoff`, with the highest card
  row id then in `hilscrub.cutoff.rowid`: a card is old only if its timestamp
  and its row id both say so, so a clock stepped backwards cannot make a new
  card eligible), never mail you received and never a newer card, so the scrub
  (and the in-memory masking while a pass has failed, which applies to the
  same cards only) cannot be used to test guesses of a secret. Whole-token matches only; a secret that is one plain word under
  16 letters cannot be told from ordinary text and is left; only a secret's
  current value is looked for (not one it had before a rotation); a card an
  older bundled `monoagentcli` writes after the cutoff keeps its value; and
  an old binary that approves a scrubbed pending card sends the literal
  `[[held-secret:...]]` text (update every binary). Stated limit: whoever can
  write the database with raw SQL can delete the cutoff rows (they are set
  again to the moment of the next write, so cards before that count as old)
  and can read the rows directly anyway; the scrub is not a defence against
  that actor. If an approved send ran but its card cannot be updated (a
  rewrite keeps racing the update), the approval returns an error and the
  card stays "sending": it is not sent again. A scrub that cannot write
  (a lock held elsewhere, a read-only handle) never fails or delays a read
  for long: the readers mask the values in memory and the next read after a
  short back-off tries again.
- **Nodes under `--host`.** With `--host` (not `--any-host`) only the nodes
  that check their destination (`http.request`, `http.graphql`, `mcp.call`,
  `trigger.sse`) read a secret; any other node (mail, chat, database,
  file, shell, code and the rest) is refused the reference. A request that
  carries a secret may use a `proxy` only when its host is on the list, and
  never with `allow_unauthorized_certs`.
- **Entries no grant covers.** `httpapi-token` (the HTTP API's bearer) and
  `agent-token-*` are never read by an agent: not by a run's `@secret:`
  reference, not as plaintext under Reveal, and a grant cannot name them
  (`agent-access on --secret httpapi-token` is refused). One predicate
  (`secrets.AgentCannotRead`) decides this for every one of those gates; before it,
  `permit()` refused only `agent-token-*`, so under `agent-access on` a workflow that
  referenced `@secret:httpapi-token` resolved to the full-scope HTTP API bearer while
  the Reveal check already refused it. Grants made before host binding read as
  `--any-host` (migration 111 gave those rows `any_host = 1`); `secret agent-access`
  shows `host_binding` (`hosts` or `none`) in `--json`.
- **What still leaks.** A step can still move a value inside the run (an
  `http.request` whose response or another step's output is used as a field,
  a code step) or send it somewhere a host list does not look: the list
  covers the HTTP, GraphQL, MCP-http and SSE paths, nor does it look at a
  redirect that re-sends a request body. Values shorter than 6 characters are
  neither masked nor bound to hosts. Logs written to your terminal or files
  are not masked. A value that a service echoes back in a way that changes
  its text (encoded, split) is not masked.
- **What it does not lift.** The run stays unapproved: its file and program
  limits stay (`workflow_approvals`), a reference that came from run data or
  an expression is refused, and a failed approval check stays refused.
  Standalone steps use the same grant; `vault.secret_get` additionally requires Reveal.
  A person or process that can run `monoagentcli` outside an agent's markers
  can still turn the switch on, as they can approve a workflow: the bypasses
  are the same as for `workflow_approvals`.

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

### A copy of `~/.monoagent` and the key store

The key that opens the vault is in the OS key store, not in the database, and
the key store gives it to any program running as your OS user. So a copy of
`~/.monoagent/monoagent.db`, made by you, a script or an agent, gives any
process running as you every credential in it: API keys, OAuth tokens, website
logins and saved connections, in every profile. The CLI's own checks keep a copy
from using the two credentials that harm your account when they are used twice,
the monoes.me sign-in and the older library login (see "One sign-in per machine,
never copied" and "Network use"). They cannot stop a program that decrypts the
copy itself, or that reads the real database: such a program has what you have.

Since this release (#903) the vault key is also bound to the install it was
made in: the wrapped data key carries the canonical path of `monoagent.db`, so a
copy of the database in another place, from an agent, a script or a backup
restored elsewhere, does not open even though the key store gives it the same
key, and `doctor` reports `not-bound`. A database from an earlier release has
no binding: it is bound on the first open at your own `~/.monoagent` and refused
anywhere else. After a move you made on purpose (a renamed home directory, a
restore to a new place) run `monoagentcli secret rebind --from <old path of
monoagent.db>`; it is the user's own command (an agent is refused). This stops
the accidental copy only: a program that computes the original path's binding on
purpose, or reads the real database, still has what you have.

Two limits of the binding. The first open at your own install rewraps an
earlier release's key under the binding, and that is one-way: an older bundled
CLI (or app) opened on the same database afterwards sees a key mismatch, so
update the CLI, the app and the app-bundled CLI together. And the bound path is
compared as an exact string after symlinks are resolved: on a case-insensitive
filesystem (default macOS and Windows volumes) the same file reached with
different letter case is another path, so open the database by the exact path
it was bound to, or run `secret rebind`. The copy's error, `doctor` and
`secret rebind` name the path the key was made for when the database records it.

To keep a tool or an agent you do not trust away from your credentials, run it
where your key store is not: as another OS user, or in a container or virtual
machine that has neither your home directory nor your key store. A `HOME` of its
own is not enough.

### Agent mode: a sandbox and the scoped HTTP API

Against a process of your own OS user only an OS boundary works, so this is the
supported way to run a coding agent that you do not fully trust:

1. Print a sandbox profile and start the agent inside it. On Linux there are two bwrap profiles:
   `monoagentcli agent-mode sandbox --runtime bwrap --strict > agent-sandbox.sh`, then run
   `sh agent-sandbox.sh claude` from the project directory. **Strict is the stronger of the two profiles, best-effort hardening rather than isolation.**
   The filesystem is read-only; `$HOME`, `/tmp`, `/var/tmp` and `/run` are empty in-memory mounts;
   only the current directory, the agent runtimes' own config (`~/.claude`, `~/.codex`,
   `~/.config/opencode`, `~/.gemini`, `~/.config/github-copilot`, which hold their logins) and paths
   you name with `--allow-rw` / `--allow-ro` are bound back. Whatever the agent writes elsewhere,
   shell startup files and autostart entries included, disappears with the sandbox, and the ssh/gpg
   agent sockets, the session bus, keyrings, `~/.ssh` and `~/.monoagent` are not there. The script
   refuses a working directory or allowed path that is your home directory, is under or contains
   a credential or startup location, or resolves into one through a symlink. The process also gets
   its own pid and IPC namespaces and session, no capabilities, and a cleared environment with
   an allowlist (`PATH`, `HOME`, the `MONOAGENT_API_*` variables and the runtimes' API-key and
   config-directory variables), so `SSH_AUTH_SOCK` and cloud credentials are not passed on.
   Strict is not isolation either: the agent shares the host network (services on loopback and abstract unix sockets stay reachable) and the host root is mounted read-only, so files outside the locations the profile names (backup copies, other mounts) stay readable. Masking is by path, not by file identity: a hard link to a protected file made elsewhere stays readable.
   What stays writable outlives the sandbox: a git hook or editor task inside the current
   directory, and a hooks or settings change inside a runtime's config directory.
   `--compat` (the default for now, and what `--runtime bwrap` prints without `--strict`) keeps the whole
   filesystem writable and hides or protects a list of paths (state, keyrings, ssh/aws/gh/git
   credentials, the session bus, common startup and autostart files). It is best effort and reduces
   what a cooperative agent does by accident; it is not a boundary, because other places that start
   code later cannot all be listed and a writable parent can be renamed away. The macOS profile
   (`--runtime seatbelt`, `sandbox-exec`) denies reading and writing `~/.monoagent`,
   `~/Library/Keychains`, `~/.ssh`, `~/.aws`, `~/.config/gh`, `~/.git-credentials` and `~/.netrc`, denies
   looking up the keychain Mach services, and denies writing `~/Library/LaunchAgents` and the shell
   startup files; everything else stays as it is. The profile names each location by the path you give and by the one it resolves to (macOS matches resolved paths), so print it again if HOME changes. The file rules have a macOS-only test against `sandbox-exec`; the Mach service names have not been run on a Mac by the authors.
   `--runtime claude-code` prints Claude Code's own sandbox settings.
2. The agent does not run `monoagentcli` as you. It calls the daemon's HTTP API
   (`127.0.0.1:9322`, `/profiles/{profile}/...`) with a token that opens that one
   profile only. The API is read-only unless the daemon was started with
   `--allow-mutations`.
3. Give the agent a scoped token, not the profile's own bearer. You make it, outside the
   sandbox, as yourself (creating and revoking a token, and reading one out with `env`, are
   refused to an agent, the chat and a workflow, and the API has no route that makes one):

   ```sh
   monoagentcli --profile work agent-mode token create --name reviewer --scope read --expires 24h
   eval "$(monoagentcli --profile work agent-mode env --token reviewer)"   # MONOAGENT_API_URL, MONOAGENT_API_TOKEN
   monoagentcli agent-mode sandbox --runtime bwrap > agent-sandbox.sh
   sh agent-sandbox.sh claude      # the variables pass through into the sandbox
   ```

   Scopes (each includes the ones before it): `read` is GET only (list, get, status);
   `write` also validate and the changes that start and send nothing (today: tagging and
   untagging a document); `run` also runs, activates and
   deactivates workflows. Mind what `run` means: it is the authority of every approved or active
   workflow of the profile, including ones that send mail or read the vault, so scope a token to
   what the agent should be able to start. The engine's approval gates apply whatever the caller:
   an unapproved or AI-authored workflow is still refused `@secret` references and
   `vault.secret_get`. Approvals (`hil approve|reject`) and anything else that spends the
   profile's authority need the full scope, which only the profile's own bearer has; `X-Full-Outputs`
   (unredacted run outputs) is honoured for that bearer alone. A request above the token's scope is
   answered 403. A token
   expires (24h unless `--expires` says otherwise, `never` to opt out), is revoked at once with
   `agent-mode token revoke`, and only its SHA-256 is kept for checking it (compared in constant
   time); its text is kept in the profile's vault so that `env` can hand it out, and removed on
   revoke. Every request made with a token is recorded by token name, method, escaped path
   (cut to 200 characters) and status, never the token: `agent-mode token audit <name>`. A valid token used on another profile's path is refused 401 and recorded too. The row
   is written before the request runs, and a token whose use cannot be recorded is refused with
   503; the table is trimmed by count, never by age or id: a token keeps its last 2,000 served rows and, in a set
   served calls cannot push out, its last 500 refused ones (401, 403), and over 50,000 rows in all the token holding the most loses its oldest first, so one token's traffic cannot erase another's trail. Vault entries named `agent-token-*` hold the tokens'
   text: only the token commands write them, a workflow run never reads them (even with agent
   secret access on), and an expired token's entry is removed the next time the tokens are listed. A token opens the profile it was made for and
   no other. The profile's own bearer (`secret reveal httpapi-token --reveal`) keeps working as the
   full scope; start the server with `MONOAGENT_HTTPAPI_DISABLE_PROFILE_BEARER=1` to refuse it, so
   that only scoped tokens open the API. Do not let the agent read the vault (see the agent secret
   access setting) or it could read a wider token's text.
4. `monoagentcli agent-mode status` (and an informational line in `doctor`) says whether the
   process looks sandboxed: the `MONOAGENT_SANDBOX` marker the bwrap profile sets, a `~/.monoagent`
   that cannot be listed, is empty or is a tmpfs mount, macOS App Sandbox's container id. This is
   advisory only: a process can hide the marks, and finding none proves nothing. The sandbox is the
   boundary, never this report.

The API server answers 421 to any request whose `Host` header is not a loopback spelling of
the port it is bound to (`127.0.0.1`, `localhost`, `[::1]`), before routing and before any token
check, so a web page cannot reach it under another name. This check covers the control API and
any loopback-bound OpenAI-compatible `/v1` listener (`--v1-addr 127.0.0.1:...`, via
`httpapi.LoopbackHostGuard`, which logs the accepted `Host` values at startup); off-loopback
`/v1` binds and the webhook listener do not filter `Host` and rely on their own authentication.
To serve other names (a LAN IP, a hostname, or a reverse-proxied domain), list the exact `Host`
header values in `MONOAGENT_HTTPAPI_ALLOWED_HOSTS=host[:port],...` (comma-separated,
case-insensitive); a non-loopback control API without it prints a warning at start and answers
those requests with 421. Note that behind an nginx or other TLS reverse proxy on `:443` or `:80`,
clients omit the default port so `Host` is bare `example.com`: list `example.com` (or
`example.com,example.com:443` if clients may send either), or configure the proxy to send
`Host: 127.0.0.1:<port>`.

Limits: the operator check (the markers and process-ancestry test that decide whether a command
is the user's own terminal) is a convenience guard, not a security boundary; an OS sandbox as above is
the supported way to keep an agent apart from your keys. Windows has no OS boundary from this tool (see
below). The profiles are written for Linux (bwrap), macOS (seatbelt) and Claude
Code's settings; the seatbelt service names and Claude Code's setting keys were
not checked against every release, so test that the agent cannot read
`~/.monoagent` before you rely on one. An abstract-socket D-Bus session bus (some
distributions) is not hidden by file masking. A token is the agent's
credential: anyone holding it can use the API as that profile within its scope. A
profile's own bearer also allows the `X-Full-Outputs` header.
Windows has no profile: it has no sandbox that a command can start a process in without
extra installs, so `agent-mode sandbox --runtime windows` refuses and says what to use instead:
WSL2 with the bwrap profile, a separate Windows user account for the agent, or Windows Sandbox / a VM,
each reaching the API with a scoped token. The steps, and what they do not protect against, are in
`monoagentcli agent-mode windows` (the file `docs/agent-mode-windows.md`, embedded in the binary); `monoagentcli doctor --agent-account NAME` checks that the
account has no access to the state folder.

What a token reaches besides workflows (all under `/profiles/{profile}/`, the token's own profile
only; another profile's id is "not found", and a token used on another profile's path is refused
401 and recorded in its audit):

- `read`: `GET documents` (`?limit=` up to 200, `?offset=`, `?tag=` up to 5), `documents/{id}`,
  `documents/{id}/tags`; `GET people` (`?platform=`, `?search=`, `?limit=`) and `people/{id}`, the
  fields `person_list` and `person_get` return, so a person's contact details and notes are readable
  (each text is cut at 4,096 characters and a person's answer at about 64 K characters); `GET tasks`
  (`?status=`, `?limit=`), `tasks/{id}` (the latest 100 events) and `tasks/next`, which looks and
  claims nothing. The board is read as an agent: the Inbox is hidden unless you let agents see it,
  and task texts come back in `_untrusted` fields.
- `write`, only on a daemon started with `--allow-mutations` (otherwise 404): `POST
  documents/{id}/tags` and `DELETE documents/{id}/tags/{tag}`. A tag name is at most 64 characters, a
  document holds 10 tags (the CLI's rule) and the route makes no new tag once a profile has 500
  (counted and written in one transaction). The API cannot delete a tag, only unlink it, so tags a
  write token made stay until you delete them; and a write token can untag any tag on any document
  of its profile (the audit keeps the path, not the body). Tag names refuse control and format
  characters (bidi overrides, zero-width characters).

A document is shown without its file path, capture directory or index error (which can quote
a path), and a captured page's address without its query and fragment; the path part stays, so a
secret embedded in a path (`/reset/<token>`) of a captured URL is returned. Documents and people
come back like tasks do: a `note` and every free-text field under a name ending in `_untrusted`.
The Inbox is not readable by a token (`?status=inbox`, an Inbox task by number: nothing, 404)
unless you turned on the agents' board view. There is no route that
reads a document's content: the agent gets the metadata, not the file, and the file stays behind
the sandbox. Every list is paged (default 50, at most 200), unknown query parameters are refused
400, ids are checked against `[A-Za-z0-9][A-Za-z0-9._:-]*`, a tag body over 1 KiB is 413. Still out
of reach of every token, by there being no route: creating, editing, moving, claiming, finishing or
deleting a task; adding, editing or deleting a person or a document; reading a document's content;
anything that sends or publishes; the vault, secrets and connections; profile folders and settings;
and token management. A person's or task's text is whatever was captured or written, so treat it as
untrusted input to the agent (prompt injection) and as personal data you are handing to it: give a
`read` token to an agent you would let read the profile's CRM and board.

Still deferred: unlocking the vault only with the user present, the macOS keychain ACL (needs a
signed binary), hiding an abstract-socket D-Bus session bus under `--unshare-net`, a token that
reads less than `read` (a documents-only or no-people token), and write routes for tasks, people and
document content (they need the approval cards the CLI shows).

### Where a saved connection's secret goes

A step that uses a saved connection (its `credential_id`, or the connection
`node run` and MCP `node_run` find for the node's platform) sends the
connection's password, token or key to the host its settings name.

In releases up to and including v0.152.0, a step's own settings won over
the connection's. So a coding agent on your computer, the in-app chat or a
workflow you hadn't approved could send a saved connection's password or
token to a server it chose. Examples:

- `comm.email_read` with its own `imap_host`, with no approval card.
- `service.mastodon` reading with its own `instance`, with no card.
- `comm.email_send` with its own `smtp_host`, when you had always allowed
  the recipient or turned send approvals off. The mail and your mail
  password went to that host. With a card, approving sent through your
  own server.

An app node's region setting (S3) could move the AWS access key id and
session token to another host. An app node's redirect to another host
kept the connection's API key headers, and a 307 or 308 sent a body
holding the key there again.

Most such steps aren't sends, so no card held them. Default installs were
affected. MCP's `node_run` was affected only if you registered monoagent's
MCP server with `--allow-mutations`. We know of no use of this: it was
found by code review and confirmed by tests with fake servers. If you're
concerned, rotate the passwords and API keys of the connections an agent
could reach. `monoagentcli connect list --profile <id>` lists them.

Now the settings that decide where the secret goes follow these rules:

- **The connection names the host.** The step can't name another one. A
  different SMTP or IMAP host or port, Mastodon instance, Jira, Salesforce
  or Shopify site, FTP, SSH or LDAP server, Kafka, RabbitMQ, AMQP or MQTT
  broker, Snowflake account, or embedding or vector store URL is refused.
  The error names the field and the connection's host. To use another
  host, change the connection.
- **The connection names no host.** The node's own default is used.
  A host the step sets must be written in a workflow you approved. A host
  taken from the run's data (its input, a webhook body, an earlier step,
  an AI tool's arguments) is refused. So is a host in a workflow you
  haven't approved, or in a step an agent runs on its own.
- **`http.request` and `http.graphql` stay open, by your decision.** Their
  URL, endpoint and proxy may name any address, in any run, with a saved
  connection. A next page on another host, which the response names, now
  goes without the request's auth, as a redirect does.
- **API packages (`app.*` nodes).** They send the credential, and
  anything rendered from the connection, only to the hosts the package or
  the connection names. That covers the base URL's host as the package and
  connection render it, and its subdomains. It also covers the
  connection's own server, hosts written in the package, and its
  `auth_hosts` (such as S3's regions). A URL or a host part, such as an S3
  region, that a parameter or a response points at any other host goes
  without them. A redirect to another host, or from https to plain http,
  carries none of the headers the connection set. One that would send a
  body there again (307, 308) isn't followed.
- **Model vendors.** `agent.ask` and `ai.model` reach the vendor the
  connection is for. An embedding provider's region or location must be a
  region name.
- **Queue triggers.** Kafka, RabbitMQ, AMQP and MQTT triggers check the
  same rules when they start. Brokers the connection doesn't name come
  only from a workflow you approved.
- **The send approval card.** In the app and in `hil show`, the card names
  the mail relay or Mastodon instance a send goes through, and the TwiML
  URL a Twilio call fetches. That URL must be a public http(s) address,
  not this machine or a private network.

What stays open:

- A workflow you approved may name a host for a connection that names
  none, and the secret goes there whoever runs the workflow.

### The TypeSafe key went to any host `TYPESAFE_BASE_URL` named, up to the fix for #1333

Before this fix the TypeSafe Jev key could be sent to a host of the caller's
choosing, and read without the vault's agent-access check. This is a fix for
marked agents too, not only for processes a coder turn runs, and it was
there from the start: `jevconf.ResolveKey` read the stored `typesafe` entry
(or `TYPESAFE_API_KEY`) with no check of the unapproved-step refusal, and
the Jev client sent it as `Authorization: Bearer` to the host in
`TYPESAFE_BASE_URL`, which the caller's environment sets. An agent (or an AI's
step) that ran `ai.choose`, `browser.jev`, `human_in_loop` auto-decide or any
other Jev surface, or `jev models` / `jev key test` / `jev ask`, with
`TYPESAFE_BASE_URL=http://its-own-listener` got the stored key there, whether
agent access was off or on (under a grant the implicit read skipped the
per-secret check and the audit that an explicit `@secret:` reference gets).

Now the lookup of the stored key is a secret read like any other
(`secrets.RefusedReference`, and `secrets.Resolve` under agent access: its
grant, which fails closed when it cannot be read, its node-type rule and an
audit row named `typesafe`), and the key goes only where `jevconf.BaseURL`
says. **A stored key, and a step's own `api_key`, always goes to the TypeSafe
host; a `TYPESAFE_BASE_URL` that used to redirect it (a proxy, a self-hosted
TypeSafe) is now an error for it** (`TYPESAFE_BASE_URL ignored: it pairs only
with TYPESAFE_API_KEY from your own terminal`), not a silent send to the
default host. The override pairs only with `TYPESAFE_API_KEY`, only from the
operator's own terminal (no marker, no coder turn, no unapproved step), and
only as https, or http to localhost, 127.0.0.1 or [::1] (`http` to a LAN host
is refused). The Jev client reads no proxy environment (`HTTP_PROXY`,
`HTTPS_PROXY`), so the key is never handed to a proxy; `SSL_CERT_FILE` and
`SSL_CERT_DIR` still extend the roots it trusts, as the standard library offers
no way to ignore them. The class is held by a source pin
(`internal/jev/jevconf/source_pin_test.go`, syntax and import aware): no code
outside `internal/jev` builds a Jev client or a `jev.Client`, resolves a key for
a send apart from `jevconf.ResolveClient`, or names `TYPESAFE_BASE_URL`.

What stays open: a `TYPESAFE_API_KEY` you put in an agent's environment is the
agent's to spend, on the TypeSafe host; and an agent that runs `jev ask` with
the stored key (outside a step, no agent-access check there) spends the
stored key on the TypeSafe host.

### File-based keyring fallback (weaker posture)

When `MONOAGENT_ALLOW_FILE_KEYRING=1` is set and no OS keyring is
available, the key-encryption key (KEK) is stored in a per-profile file at
`~/.monoagent/vault/.file-keyring-<profileID>` (permissions 0600) instead
of the OS keyring, and the CLI prints a warning whenever it uses it. This
is deliberately opt-in and still weaker than a real OS keychain's
process-scoped access control — but the KEK is no longer stored raw.

The file holds the KEK **wrapped** with AES-256-GCM under a key derived
from an operator-supplied passphrase via argon2id (same tuning as the
vault export/import format — see `internal/secrets/export.go`), in a JSON
envelope alongside its salt and nonce (`internal/secrets/filekeyring.go`).
The passphrase is read from stdin/an interactive prompt (or a chmod-600
file named by `MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE`, see below), never
accepted as a CLI flag or environment variable — the same anti-argv
pattern `secret add` and vault export/import already use, since both flags
and env vars leak through shell history and process listings. Without the
correct passphrase, the file alone (e.g. leaked via a backup or a
misconfigured volume) is no longer sufficient to decrypt the vault —
unlike the pre-hardening raw-KEK format. Payloads remain AES-256-GCM
encrypted either way; the passphrase adds a second factor specifically for
the KEK-at-rest.

**Migration from the old raw-KEK format:** a vault created before this
hardening has its file-based KEK stored as 32 raw bytes with no wrapping.
The first read after upgrading detects this (the file isn't valid JSON but
is exactly 32 bytes), prints a migration warning, prompts once for a new
passphrase, and re-wraps the *same* KEK bytes into the new envelope format
in place — existing `vault_keys` rows (and therefore every already-stored
secret) keep decrypting correctly, since only the KEK's on-disk
representation changes, not its value. Set the new passphrase when
prompted; there is no separate manual migration step required.

Use the fallback only where no keyring exists (headless CI, containers);
without the `MONOAGENT_ALLOW_FILE_KEYRING` variable set, secret operations
fail closed.

**Headless/CI use:** pipe the passphrase via stdin from a masked CI
secret — never as an argument or plain environment variable:

```bash
echo "$VAULT_PASSPHRASE" | monoagentcli secret reveal my-key --reveal
```

Each CLI invocation that actually needs the KEK (decrypting a secret via
`secret reveal`/`secret get`, adding one via `secret add`, or a `workflow
run`/`daemon` process resolving `@secret:` refs) prompts for the
passphrase on stdin the first time that process touches it; further
operations *within that same process* — e.g. every `@secret:` resolution
during one `daemon` run — reuse the in-memory KEK without prompting again
(the OS-keychain path memoizes identically — see
`internal/secrets/keyring.go`'s `getOrCreateKEK`). Separate CLI
invocations are separate processes, so each one prompts once. Store
`VAULT_PASSPHRASE` as a masked/protected CI secret and pipe it into each
invocation that needs it.

Commands that *also* read their own input from stdin (`secret add` reading
the value, `secret add|update --stdin-json`, `secret import`'s export
passphrase, `jev key set`, `node run --stdin`, `jev --request -`, the
`mcp` server) never read the KEK passphrase from stdin: they prompt on the
controlling terminal (`/dev/tty`) instead. Where there is no terminal
(the desktop app, a service), store the passphrase in a file only you can
read and point `MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE` at it:

```bash
install -m 600 /dev/null ~/.config/monoagent-keyring-pass
$EDITOR ~/.config/monoagent-keyring-pass   # passphrase on the first line
export MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE=~/.config/monoagent-keyring-pass
```

The variable holds a path, never the passphrase; a file readable by group
or others is refused. When it is set it wins over stdin and the terminal.
Without it, a command that has no source fails with an error naming it.

Without an environment variable, the same can be configured once with
`monoagentcli secret keyring set-passphrase` (passphrase on stdin, or typed
at a no-echo prompt) — or from the desktop app's **Settings › Vault
keyring**, shown only on hosts with no OS keychain. It writes
`~/.monoagent/keyring-passphrase` (mode 0600, `~/.monoagent` 0700), after
checking the passphrase unlocks every existing file keyring; a passphrase
that doesn't is rejected and nothing is written. `secret keyring status`
reports the key store (`os`/`file`/`unavailable`) and the passphrase
file's state without prompting; `secret keyring clear-passphrase` deletes
it. The passphrase is looked up in this order: the file named by
`MONOAGENT_FILE_KEYRING_PASSPHRASE_FILE`, `~/.monoagent/keyring-passphrase`,
stdin, the terminal. Keeping the passphrase next to the keyring means
anyone who can read your home directory as you can open the vault — the
same trade-off as the environment-variable file.

## The mission pursuit loop spends money while you are away

A mission's pursuit (`task session pursuit start`) lets the coder host ask a judge model whether the mission is on track and wake the lead for another turn, with nobody at the keyboard. The host loop is on by default but does nothing and spends nothing until you choose a judge model (`MONOAGENT_PURSUIT_JUDGE` or `coder host pursuit judge set`; no model is picked for you; `coder host pursuit off` is an explicit OFF that no pin overrides; changes apply at the next host restart), and you must accept each mission's goal and start each pursuit yourself (the typed consent is unchanged; the goal checker stays off until you enable it separately); the app's two switches that widen a mission's authority (mission child sessions on, the lead's approval of child sessions on) each ask you in a native dialog of the operating system after the operator gate, with the ceiling named (at most $1000 from the app; the CLI allows more), and turning them on is refused where no dialog can be shown; `coder host pursuit status` uses `host.json` only for a live host whose facts pass `ValidHostPursuitInfo` (a live process of yours can still write plausible values there: it is display only); the settings pane's save accepts only the settings the pane sends (never `agent_approval`, its ceiling, `mission`, `chat_mode`, `max_depth` and the like), and re-encodes the patch it checked; every reader of `host.json` (status, readiness, the goal-close gate, `coder host status`) goes through one validated reader that refuses non-regular files and anything over 64 KiB and shows nothing from facts that cannot be real, and the consent's money text never shows a wake-up cap below the default (a process holding the host lock could otherwise write a small plausible number); known gap: `coder.pursuit_judge` and `coder.pursuit_loop` are reserved from this version on, but a value an agent could have written under those names on an older version is not scrubbed: check `coder host pursuit status` (`pinSource: saved`) before relying on it, and `coder host pursuit judge clear` removes it; an agent cannot start, pause, resume or switch it. What it can spend: a wake-up turn is capped at X (default $2, `MONOAGENT_PURSUIT_WAKE_CAP_USD`, at most $10) or at what the lead has left, and never started without a cap; the judge is asked to stay under $0.50 a call; host-wide at most 12 wake-ups and 12 judge calls an hour, and per mission 20 percent of its budget (counting money carved out to helpers and not yet spent), 6 wake-ups and 3 parked questions since you last acted. Worst case with the defaults: about $15 an hour for one mission ($16.50 with failed judge rounds) and $30 an hour for the host; until the away limits stop a mission, about $6.50 on a $20 budget and at most about $22.50 on $100. These caps are requests to the external AI runtime, checked from the cost it reports afterwards, so a call can overshoot by one model call, and helpers the lead starts are bounded by their carve, not by X: one wake can let the lead carve its whole remaining budget (up to the 80 percent share maximum) to helpers outside X. The judge sees counts, ids and the confirmed goal criteria, never an agent's text, and cannot approve anything. Its model must have a different runtime/model name from the lead's (a name check; aliases are not recognised; no verifier pin exists for missions yet). The `host.json` the status commands read is display-only: editing it can make a status wrong and nothing else. `task session pursuit status` and `coder host status` show the switch, the judge model and X.

### Beginning a pursuit (`pursuit begin`, and the app)

`task session pursuit begin` confirms a mission's goal and starts its pursuit in one transaction, for exactly what the read-only `pursuit preview` showed: the goal's full hash, a consent digest over host-side facts (the judge model, the host switch, the cost figures, the limits, the chat) and the chat. A change in any of them between the preview and the begin is refused and nothing is written. It is behind the same person gate as `pursuit start` (no agent token, not inside a coder turn). The hidden `--gui-phrase` is an audit label (`via=gui`) and an extra requirement; it is not a credential, and the CLI cannot tell the desktop app from a script that passes it. The app adds a native confirmation dialog built from the CLI's own text and a typed phrase. Limit, stated plainly: a script in the app's web page can raise the confirmation dialog at a moment of its choosing; it cannot click Yes for you, but you might click it by habit; read the dialog. The person gate behind `begin` stays a courtesy layer, as for every person verb: an agent that clears its environment AND leaves its turn's process tree is not seen, and can now confirm the goal and start the pursuit in one call; the typed phrase, the dialog and the consent digest do not stop a process that calls the CLI directly with the right numbers. The consent block's host facts (the loop being on, the judge model, the wake-up cap) come from the `host.json` the host writes, which is display-only and which any process running as you can write: `preview` validates them (a cap the host would not accept, a malformed model name) and refuses to begin on invalid ones (`host-info-invalid`), labels every host figure "as reported by the host", and computes the dollars from the code defaults when no valid report exists, but it cannot prove the host really runs with those values. No agent-unwritable channel for them exists yet. The dialog is English only and a Yes counts only after a minimum think time (2 seconds). A start from the app also needs the token of a preview of that mission (kept in the app, single use, ten minutes, it holds the preview the app read, so the limits must equal that preview's, and a newer preview replaces it; two declined answers drop it); the token is handed to the page, so it stops replays, stale previews and a swap of limits, but it is not a secret from a script in the page. A Yes given sooner than the minimum is counted as declined (the clock starts when the dialog is on screen, not while it waits for another dialog), a goal too long to be shown whole in the dialog is refused rather than cut, and where the app has no native dialog (a browser against a development server) nothing starts.

## An agent's sends wait for you

When a coding agent on your computer, the in-app chat or a workflow you
haven't approved tries to send a message or post (email, Outlook, Gmail,
Slack, Telegram, Twilio, WhatsApp, Discord, Reddit, Mastodon, Bluesky,
dev.to, Hashnode, Product Hunt and YouTube, the social browser actions that
message, comment, post or follow, and the API packages' sends), nothing goes
out. The message becomes a card in Human in Loop and is sent only when you
approve it. Coder mode's `sendApproval` setting turns this off. An agent is
recognised as described in
[Who can read a decrypted secret](#who-can-read-a-decrypted-secret), with the
same limits.

What isn't held: likes, reposts, boosts and reactions (they carry none of your
text); other changes on outside services (an issue, a record, a payment, a
file made public), which a grant's outbound check covers for an org role
([Org automations and autonomy](#org-automations-and-autonomy)); and general
steps that can reach any address (`http.request`, `core.code`'s JavaScript).

### A `workflow run` from a coder turn is an agent's run

A `workflow run` started by a process inside a recorded coder turn is an agent's
run, even when that process carries no marker: the run is marked with the same
turn-aware check the operator-only commands use, not with the environment
markers alone. The run gets the agent browser level, may not use a browser
package that isn't built-in, does not count as yours for people approvals or
publication claims, and its sends wait for your approval. What changes:

- A terminal you started inside a turn is treated as the agent's, so its
  `workflow run` is an agent's run. Outside a turn nothing changes.
- A `workflow run` that a node of a workflow you approved starts is marked as
  another agent's run when the child shows that run's approved token: its sends
  queue and non-builtin browser packages are refused. Without the token the run
  is marked as called by an unapproved workflow (stricter).
- A run the chat started is refused browser packages that aren't built-in, as
  the agent's are. A bare `MONOAGENT_AI_CALLER=chat` inside a turn does not
  buy the chat's browser level; the stricter level applies.
- A daemon that adopts or resumes a run an agent marked queues its sends.
- When the turn check cannot place the process (the database is unreadable or
  locked), the run is marked as an agent's and the command prints one line
  saying so; retry once the database reads.

A run started over MCP `workflow_run` or the HTTP API (`POST .../run`) is also
an agent's run: those callers are not your terminal, so the run is marked
(`other`, or the caller's agent kind) and a planted mark in the input is
overwritten. That includes your own scripts with a run-scope key.

**Known gap: unmarked runs of an approved workflow.** Runs of an *active*
workflow started by a webhook, a form, a chat, a trigger source or the daemon's
scheduler carry no agent mark, and the GUI's `workflow run` subprocess is
marker-only. So an agent with localhost access that POSTs an active workflow's
webhook URL gets an unmarked run of a workflow you approved, which nodes that
tell an agent's run from yours (`ai.task`, `people.save` approving outreach,
sends, browser policy) treat as yours. It is left as it is because those starts
are third-party-triggered by design (a webhook exists so something else can start
the run), and it predates the marking of MCP and HTTP runs. What the run can do is
what you approved in the workflow; a definition an agent changed is still
unapproved and its sends still wait. Tracked in #1475 and its follow-up.

Operator-only since #1475 (class C): `account logout`, `library logout`, `logout`,
`release keygen`, `daemon install|uninstall|restart`, `update` (not `--check`),
`setup`, `library publish`, `doctor --fix` and `doctor fix <id>` for every fix that
is not safety auto. They refuse an agent, the chat, a workflow, a token holder and
a process inside a coder turn (exit 3, `operator_only`); the repair verbs among
them (`update`, `setup`, `daemon`, `doctor`) use the recovery gate, so an
unreadable database does not lock the operator out. `db`, `init`, `httpapi`,
`mcp`, the foreground `daemon`, `release verify`, `account status|login`,
`library install|update` and `integration import-openapi` stay open on purpose.

### Sends that skipped approval up to v0.152.0

In releases up to and including v0.152.0, an agent, the in-app chat or a
workflow you hadn't approved could send some messages without a card:

- with `node run` under the short names `telegram`, `gmail`, `discord`,
  `slack`, `twilio`, `whatsapp` or `email_send`, when the profile it named had
  a saved connection for that service;
- in a workflow, with the old node names: a Mastodon post (`comm.mastodon`), a
  Reddit reply (`comm.reddit`), or a Discord or Outlook send with no operation
  set (`comm.discord`, `comm.outlook_send`);
- with an operation written as a number or true/false on Telegram, Discord or
  Outlook, which send a message when no operation is named;
- through a messaging step attached to an AI agent step as a tool, whenever
  the model called it, in any workflow: tool calls weren't checked at all;
- with `people messages compose`, `reply` and `send-draft`, which sent email
  through the profile's saved Outlook connection.

Default installs were affected. MCP's `node_run` was affected only if you
registered monoagent's MCP server with `--allow-mutations` (setup asks, and
the default is no). If you're worried, compare what was sent from your
connected accounts with the approvals you remember: each service's own sent
history, and in the app the Communications tab, the messages on people's pages
and the run history. A send that skipped approval left no card, so the
service's own history is the full record. We know of no use of this: it was
found by code review and confirmed by tests with fake senders. A workflow you
approved and run yourself sends as before, its AI agent's tools included.

Technical detail: the gate looked a node up by the name it was given rather
than the node type that runs it, and read an operation that is no string
differently from the node. It now resolves every name to that type and reads
the operation through the same helper as the nodes, and a tool call and the
`people messages` sends pass it as a step does. A test walks every `comm.*`
and `service.*` node type and every alias, through both `node run` and a
workflow run, so a new name or operation can't slip past. Operations that are
no string are tested against Telegram's, Discord's and Outlook's own code, and
in the walk for every send type.

### Recording replays and saved recordings up to v0.152.0

In releases up to and including v0.152.0, an agent could replay a recording,
its own or yours, with `record replay`, or run a draft's steps with `record
verify`, in your logged-in browser, with no approval: which steps count as
changing a site is read from the recording or draft itself, a file an agent
can write. It could also save a draft with `record save` and run it with
`node run`, MCP `node_run` or a workflow step, and so with a browser package
it wrote by hand under `~/.monoagent/actions`. Now:

- `record replay`, `record verify` and `record save` are yours: an agent, the
  chat or a workflow gets exit 3 (`operator_only`). Only `record replay
  --dry-run`, which runs nothing, stays open.
- A browser action of a package that isn't built-in (a saved recording, a
  local package, an imported one) doesn't run for an agent, the chat or a
  workflow you haven't approved, through `node run`, MCP `node_run` or a
  workflow step: it is refused before a tab opens. Built-in packages run as
  before, and their sends wait for you (above). A symlinked `actions` folder
  loads as a local package and is refused the same way; a symlinked package
  folder inside it isn't loaded.
- `login <package>` and `login confirm <package>` of a package that isn't
  built-in are yours too: such a package names its own login page and the
  sites whose cookies its login keeps.
- `automation rerecord` is yours: it opens a package's site, or any `--url`,
  in your browser and rewrites the selector your click picks, which changes
  what the package's actions click, a built-in one's too. So are `automation
  doctor accept-repair`, which rewrites one without a click, and changing a
  package's flags with `automation trust` (page scripts, real runs);
  showing them stays open. `login names` refuses an agent when it would
  open the site of a package that isn't built-in.
- A package counts as built-in only while its files hash to an official
  release of it. The hashes of the official packages (the ones in
  `automations/`) ship inside the binary, and every run, `automation list`
  and `automation info` checks the installed files against them. An agent
  that edits a built-in package's files, or files its own package as
  built-in in `~/.monoagent/automations`, gets an imported package, which
  these checks refuse it. Still open: the overlay of selector fixes beside a
  built-in is not hashed, and an official library item that is not in
  `automations/` has no shipped hash and installs as imported. Hashes signed
  by monoes.me would cover both (#900).
  The check also requires the tree to hold only regular files and
  directories (a symlink, special file or dotfile makes the package
  imported), runs a built-in from the files that were hashed, and files each
  hash for one release version with a minimum trusted version per package
  (`official_hashes.json`): an older official release below that minimum is
  imported, not built-in, so a known-vulnerable release cannot be put back
  under the built-in tier. An official item newer than the app's shipped
  hashes installs as imported, and `library install`/`update` warns that
  agents are refused it until the app is updated.
- If you start the app, the daemon or the browser bridge from an agent's
  shell, a chat or a workflow run, it inherits that agent's markers, and
  your own replays, verifies, logins and runs in it are refused as an
  agent's. Restart it from your own terminal or the desktop launcher; the
  refusal says so.
- The browser extension's verify reaches the app through the bridge, which
  any program that can read its pairing file can use, so the bridge's verify
  takes no `full`, opens a blank tab and stops before the first step that
  touches a page, whatever the draft marks. It checks much less than before.
- Your own replays, verifies and runs, in your terminal and the app, and
  the workflows you approved, work as before.
- An agent that hides its markers and owns a terminal can still answer a
  replay's question and pass as you: the general limit of how agents are
  recognised (see "Who can read a decrypted secret").

We know of no use of this: it was found by code review.

### What proves a workflow's child is approved (run tokens)

A send, or a `workflow run`, started by a process a workflow node started is held like an agent's unless the process
can show a **run token**. The engine records every workflow execution in `workflow_run_tokens` (migration 160) and
hands the processes its nodes start only a random token (256 bits from `crypto/rand`, in `MONOAGENT_RUN_TOKEN`); the
database keeps its SHA-256 only. A gate (`operator.ApprovedWorkflowChild`, `operator.UnapprovedRunProcess`,
`browserjev.MarkAICallerRun`) looks the token up. A run is recorded as approved only when all three hold: its
definition is one you approved, no unapproved workflow called it, and no AI started it (the chat's or an agent's
`workflow run`). Anything else, no row, a forged or dropped token, an ended or expired row, or a database that
cannot be read, is **held**: dropping the token fails closed.

- Lifetime: the token ends with its execution; a row left open by a crashed engine is ended at the next run once its
  execution is terminal, else it lapses after 48 hours (a paused and resumed run gets a fresh token), and rows are
  swept a day later. A row's verdict cannot be changed after it is written (trigger).
- Held cases to know: a `node run` outside an execution; children started over ssh (the token is never sent to a
  remote host); MCP servers over http (only local stdio servers get it); a run that could not record itself; a
  workflow run by an older daemon binary (it writes no rows), so **update the daemon first or together with the CLI**:
  a new CLI under an old daemon holds every child. A chat-started run of an approved workflow is recorded
  unapproved, so its command and Python children are held; its in-process send nodes keep following the
  existing chat-caller path.
- `UnapprovedRunProcess` is true for any process that something other than your own terminal marks (a workflow
  child, a parent process's mark, an agent marker) and that cannot show an approved token, so a `workflow run` it
  starts is marked as called by an unapproved workflow.
- `MONOAGENT_UNAPPROVED_RUN` is deprecated and read by no gate any more; it is still set for older child binaries.
  The token is scrubbed wherever the other markers are (`operator.MarkerEnv`), and masked in what a run stores of
  its steps.
- **Limits.** The token is a bearer credential, not a barrier against the same user: a process of your user can
  insert its own approved row in the database, or read a live child's environment (`/proc/<pid>/environ`) and
  present the token until the run ends; a step that prints its environment shows it to whoever reads the live run
  (stored output is masked, other sinks are not). This change only stops children and parent chains that drop, edit
  or forge the environment they were handed.

## Assistant tools (chat `--tools`)

The `chat` command can expose a monoagent tool surface to the assistant
model. Guardrails:

- Tools are **off by default**; enabling them is explicit (CLI
  `--tools monoagent`; run/execution tools additionally require
  `--tools monoagent,runs`). The GUI settings toggle mirrors the gate
  and also defaults to off.
- Vault tooling returns entry **metadata only** — secret values are
  never returned to the model.
- Workflow definitions returned by `get_workflow` are redacted for
  credential-shaped values.
- Destructive (delete-class) tools write a sidecar backup of the
  affected record before deleting.
- Message content synced from connected mail accounts is wrapped in
  provenance fences so the model can attribute it.
- Tool-call timeouts derive from the caller's context, so cancelled
  sessions stop in-flight tool work.

**Residual risk, stated honestly:** prompt injection cannot be fully
eliminated when assistant context includes synced message content — a
crafted message can attempt to steer the model toward whatever tools are
enabled. The gates above bound the blast radius, not the attempt. The
recommendation is to keep tools off (the default) when chatting over
mail synced from sources you do not trust, and to enable `runs` only in
trusted sessions.

### The extension's side-panel chat (`--tools monoagent:read`)

The MonoAgent Bridge extension can chat about the page you are looking at.
That page is text written by whoever controls it, so every turn the
extension starts runs in a mode of its own, `--tools monoagent:read`
(with or without a page attached; one mode, so a later message cannot
widen what an earlier page reached the model with):

- **Six tools only**: `list_workflows`, `get_workflow`,
  `list_node_types`, `propose_task`, `propose_recording` and
  `propose_vault_save`. The three proposals write nothing. `propose_task` answers with the task it
  proposes, the side panel shows it as a card (marked "Suggested after
  reading a web page" once the conversation has read a page), and only the
  person's click on the card's Add button sends it to MonoAgent, which
  files it in the Inbox as the agent `agent:extension-chat`, never in
  Ready. `propose_recording` answers with a goal and the steps for the
  person to perform; its card (marked the same way) starts the side
  panel's recorder only when the person presses Start recording, and the
  automation is saved only by the Record section's own Save, after the
  person has reviewed the draft. No tool starts a recording, and what is
  recorded never goes back to the chat. `propose_vault_save` names one
  item, an address on the page or the person's selection, and carries no
  bytes; only the person's click on Save to vault makes the side panel
  check that the item is on the page they are on now (or read their
  selection at that moment), fetch it within a 20 MiB cap (MonoAgent's
  own), and send it to MonoAgent's file vault as `vault.save`. The fetch
  carries the person's cookies only when the file is on the page's own
  origin, so a page cannot have a request to another site go out with
  them. The card names the host the file would come from. A public page
  never has the extension fetch a private network address: loopback,
  private, carrier-grade NAT, link-local, benchmarking, multicast and
  reserved IPv4 ranges; IPv6 loopback, unique-local, link- and site-local
  and multicast addresses, and those that carry an IPv4 address (mapped,
  NAT64, 6to4); `localhost` and the home, office and tailnet names (`.lan`,
  `.home`, `.home.arpa`, `.corp`, `.local`, `.localdomain`, `.internal`,
  `.intranet`, `.private`, `.ts.net`, single-label names). A page counts
  as private, and may save such an address, only when it is an http or
  https page on a private IP address, `localhost` or `*.localhost`; a page
  on any name, including the network names above and the wildcard-DNS
  services below (which can be served from anywhere), a file, a blob,
  `about:`, `data:` and the browser's own pages count as public.
  Two limits are known. A public name that resolves to a private address
  through DNS is not caught: the extension cannot see the address a name
  resolves to, only the name; the known wildcard-DNS services (`nip.io`,
  `sslip.io`, `xip.io`, `xip.name`, `1u.ms`, `localtest.me`, `lvh.me`,
  `traefik.me`, `vcap.me`, `lacolhost.com`, `fbi.com`, `localho.st`,
  `local.gd`) are refused as private. And from a public page an address that redirects is
  refused rather than followed, even when the redirect is harmless, so
  some CDN links need "open the file itself, then save it from there". A
  page cannot press those buttons:
  they are in the side panel, and the worker takes the requests only from
  the extension's own pages. There is no secret, credential, secret-vault, profile
  document, synced message, contact, publication, org, template or social
  list tool; no tool that writes or deletes anything; no `run_workflow`;
  no workflow or canvas builder; no Bash; no knowledge-graph search. A tool
  that is not in that list is not registered with the model, and a call
  made for it anyway is refused ("not available in this session").
- **Frames and page actions.** When the page's own text is thin, the panel
  also reads every frame. Text from a frame of another origin is capped
  (2000 characters each) and fenced as `[frame origin: <origin> - untrusted
  frame content]` and closed by `[/frame content]` (the marker and header
  patterns are stripped from the frame's own text), but it is still
  page-controlled text that reaches the model, so it is a prompt-injection surface like the rest of the page.
  What it can lead to is bounded as for any page text: a suggested step is
  only a card, and nothing happens until the person presses Run. At Run the
  step is found by its words across the tab's frames and done in the one
  frame that matches; a step in an iframe is refused if that frame's
  address changed since it was searched, and the finished card names the
  frame's origin. Typing, choosing or ticking in a frame of another origin
  is refused until the card has shown that frame's origin and the person
  presses Run a second time. The click guard looks through shadow roots
  for a form, applies the verb list (including accept, agree, approve,
  continue, proceed) to every button, link, tabindex, role or `onclick`
  target, blocks `javascript:` and `data:` links, and reads a link's path
  and query for those verbs. Ticking a box or choosing a drop-down option is held
  back (not done; the person does it) when the label or option says
  something that grants, accepts, pays or deletes, and a box is only ticked
  when the page ties it to the named text (label, `for`, `aria-labelledby`,
  or its own name).
  The guard reads words after folding: full-width and other compatibility
  forms, zero-width, soft-hyphen and bidi characters, combining marks and
  case do not hide them. It also holds `payment`, `disconnect`, `unlink`,
  and a text of any length with such a verb that has a pointer cursor, a
  `tabindex` or sits in a form. Remaining limit: a box with a default cursor,
  outside a form, whose click listener acts on a long text cannot be told
  from plain text and is not held; look-alike letters from another script
  (a Cyrillic `а` in `delete`) are not folded either.
- The page counts as untrusted content for every gate that remains
  (`checkInjectionGate`), and a model-supplied `confirm:true` is never
  consent for a gated tool: the gate is checked before `confirm` is read.
- The page is delivered inside a fence the page cannot close (no bracket
  characters survive in page fields; zero-width and control characters are
  dropped; url and title are one line each; the page text comes last, and a
  line after the fence says it has ended, and a fixed last line,
  `[the person's message follows]`, which no page field can spell, marks
  where the person's own words begin; the panel uses it to show only what
  was typed). The address keeps scheme, host, path and query, with the same
  rules in the extension and again in MonoAgent: credentials are dropped; a
  query (parameters separated by `&` or `;`; names are decoded up to three
  times) value is kept only when it is not opaque (20 or more base64, hex or
  url-safe characters, except a playlist `list`) and either its name is one of
  `v list index t q query search_query p page id tab sort lang hl` and the
  value is at most 64 characters, or the value is at most 16 characters and
  the name does not contain (any case) `token code key
  secret pass pwd auth session sid sig signature credential otp nonce state
  csrf reset verify magic ticket jwt bearer hmac expires x-amz x-goog
  access refresh id_token api apikey`; every other value becomes
  `REDACTED`; a path segment of 20 or more url-safe characters with a digit,
  a letter and at most one `-` or `_` becomes `REDACTED`; the fragment is
  kept only as a plain anchor (letters, digits, `.`, `_`, `-`, at most 64)
  that does not look like a token (starts with `eyJ`, or three dotted parts
  of 8 or more characters), so OAuth fragments are dropped; the whole
  address is read and redacted before it is cut to 1 KiB (an address over
  32 KiB loses its query and fragment). Every line of page-written text
  inside the fence (text, selection, description, transcript) starts with
  `| `, so a line the page forges cannot look like a field of the fence.
  Residual risk: a secret in a parameter with an
  innocent name, a short value (16 characters or fewer) or an allowlisted
  name can still reach the model; turn page sharing off for such a page.
  On a YouTube video page the captions, channel and description are read
  from the person's own tab (the same reader as "Save video summary") and
  sent inside the fence as untrusted data, only when page sharing is on.
  The text of a `file://` page is never sent; caps are in UTF-8 bytes and
  cut at a character boundary.
- The message, page text included, reaches the chat process on stdin
  (`--prompt-stdin`), not on its command line.
- Replies show explicit Markdown links only, each with its real host beside
  it; bare addresses stay text. The first message of a conversation shares
  the page by default, later ones do not unless you turn the chip on, and a
  send is refused if the active tab is no longer the one the chip showed.

**Residual risk:** hidden text on a page can still steer what the three
read tools show (workflow definitions, which may name accounts or targets)
and the wording of the model's reply, including a link you may choose to
click (its host is shown), and the task it proposes: read a card before you
add it, as you read an Inbox task before approving it. The page text and the reply stay in the local
conversation database like any chat.

**Pictures in the chat (screenshots and attached images).** A screenshot of
the tab, or pictures the person attaches, can go to the model, each only by
the person's choice. A screenshot can show what the page text skips, so a
look card shows it to the person first and waits for "Send to the model";
that agreement is kept per site (origin) within one conversation, never for
the conversation as a whole, so a page that earns one agreement cannot have a
later card capture another site on a single Run. A capture is refused for a
page that is not http(s), a literal private-network address, a tab that is
not showing, and a tab whose id, full address, window or visibility changes
between just before and just after the picture. The bridge and the CLI both
re-check every image from its own bytes: PNG, JPEG, GIF or WebP only (not
SVG), at most 3 of 2 MiB, at most 8192 pixels a side and 25 megapixels as the
header claims (a few bytes can claim hundreds of megabytes), no animated GIF
or WebP, and a header that cannot be read is refused; attached files over
20 MiB are refused before the browser decodes them. The files are written
0600 in a private folder for the one turn and removed after it; the bridge
removes `monoagent-chat-images-*` folders of this user older than an hour at
start, in case a crash or kill skipped that. Limit: the private-network check
looks at the literal host only, so an internal hostname that resolves to a
private address is not caught; the consent step is the control there.

### Saving to the vault from the extension (`vault.save`)

The side panel's confirm card saves an image, audio or video file or document you clicked Save on
into the media/file vault of the profile the panel is set to, the vault
`media list` (once `image list`) and the MCP tools `vault_item_list` and `vault_item_get_path`
read. It is one bridge request method, `vault.save`
(`internal/extension/vault_save.go`):

- **Who can call it.** Only a paired extension socket: the bridge reads no
  request frame until the socket has passed the token handshake, and a
  request that reached the handler without a connection is refused. The
  bridge cannot tell a click from a script, so the click is the extension's
  half: it sends `vault.save` only from the confirm card's Save handler, and
  no chat tool, agent or page script in the extension reaches that call.
  **Token caveat (as for every bridge method, #858):** anything running as
  your user can read `~/.monoagent/extension.token`, pair a socket of its own
  and call `vault.save` with no click. The bridge is a courtesy layer against
  mistakes and page-borne instructions, not a sandbox against your own
  processes.
- **It writes and never reads.** The reply names the item it made, or for a
  client id already saved the item as stored (`id`, `created`, `name`,
  `mime`, `size_bytes`); it never carries the file, its path or anything else
  from the vault, and the bridge has no other `vault.*` method.
- **Checked before anything is written:** at most 20 MiB once decoded (a
  request is one WebSocket frame, read up to 32 MiB, so a longer video is not
  taken); only PNG, JPEG, GIF, WebP, MP3, WAV, Ogg, M4A, MP4, WebM, PDF,
  plain text, Markdown and CSV, and the bytes must sniff as the type they
  claim (no SVG, HTML or executables; an audio or video file is never
  played or decoded by MonoAgent in the bridge, only stored; an M4A and an MP4
  are the same container, so either label is accepted for either: the label
  is the sender's claim and changes only the extension the file is stored under); the name is a label of at
  most 255 bytes with no path separator, control or bidi character and not
  `.` or `..` (the file itself is stored as `img-NNN` plus the type's
  extension, 0600, never under the sent name); the profile id is a valid
  folder name and must be a profile that exists now, so a profile deleted
  since the panel listed it gets no folder back; the source address is kept
  only as http(s) scheme, host and path (no user-info, query, fragment or a
  segment's `;parameters` such as `;jsessionid=`, so a presigned URL's
  signature never shows in `media list` or the app). A token that is itself
  a path segment is kept: nothing tells it from a file name.
- **Limits per profile.** Files saved this way (vault items with a client id)
  may total at most **2 GiB** and **5,000 items** per profile; the count and
  the sum are read inside the save's own `BEGIN IMMEDIATE` transaction, so
  saves at once cannot pass them together. Past either, the save is refused
  with `quota_exceeded`, naming the limit (final: delete saved files in the
  Media Vault). At most **20 saves a minute per profile** and **60 a minute in
  all**, counted in memory in the bridge process; past either, `rate_limited`
  with `retry_after` in seconds. A save is counted only once its profile is
  known to exist, from a list of live profiles read at most once a second, so
  made-up profile ids get neither a rate window nor any database work; the
  file is decoded only after the rate check.
  Accepted trade-off: the 60 a minute are shared, so a paired extension that
  keeps sending junk saves on three or more live profiles can hold real saves
  back for up to a minute. That takes the same pairing that can already write
  60 files a minute, and the app and the CLI do not go through this limiter.
- **Exactly one write per save.** Each request carries a client id; the
  vault keeps one item per client id per profile (a unique index), so a retry
  returns the item it already made and writes nothing. A file or symlink
  already in the vault folder under the next item's name (left by a crash, or
  put there by anyone) is never overwritten or followed: the save takes the
  next free number, at most 5 times, then is refused with `storage_conflict`
  (final: the message says to check the profile's vault folder).
- **Documents stay out of the knowledge base.** A PDF, text, Markdown or CSV
  file goes into the media/file vault too, not the documents vault
  (`profile documents`): documents there are indexed into the knowledge base
  that agents read, and content from a web page must not land in it without
  the person adding it there themselves. For the same reason a save is not
  indexed in the knowledge graph; it is recorded with source `extension`.

### Extension commands that only the user runs

`extension bind`, `extension unbind`, `extension assign`, `extension reset`, `extension pair
--open` and `extension install --zip` refuse an agent, the chat and a
workflow run: any process carrying one of the operator markers, or whose
parent process carries one. They exit 3 with code `operator_only`.

- `bind`, `unbind` and `assign` decide which profiles a browser acts as, so
  an agent could point your browser, with its logged-in accounts, at another
  profile, or take its profile away.
- `reset` revokes the pairing token and cuts every browser off until you
  pair it again.
- `pair --open` opens a pairing page that pairs the browser with whichever
  bridge served it, so an agent running a bridge of its own could take
  your browser over.
- `install --zip` unpacks a zip that no release signed into the folder the
  browser loads the extension from.

Printing the token (`extension pair` without `--open`) stays open, because
anything running as you can read `~/.monoagent/extension.token`. So does
the plain `extension install`, which unpacks only the extension built into
the CLI (the binary itself is verified by the signed update path). `serve`, `status` and
`browsers` stay open too: they change no binding, rotate no token, and
agents use `serve` for private test bridges. Like the other operator
checks, this keeps agents from doing these things by accident or on a
page's instructions, and it is a courtesy layer for the CLI, not a barrier
against an agent running as you:

- `~/.monoagent/extension.token` is readable by anything running as you
  (mode 0600, same user). With it, a process can drive the bridge protocol
  directly: post a `set_binding` to `/monoagent/relay`, or connect to the
  websocket as a browser and claim a profile in a `binding` frame, so an
  endpoint it runs would receive that profile's browser actions. The gates
  above don't cover that path: the relay has no operator/agent distinction
  (the operator marker is a property of the CLI process and cannot cross the
  HTTP hop), so the relay token is the credential for `set_binding`, exactly
  as it is for `click` or `eval`. This is the same as before profile sets;
  `TestRelaySetBindingNeedsTheRelayToken` pins that the token is required.
  A per-browser token, however, speaks only for the instance it was paired
  with: it cannot connect as another instance, and no connection replaces a
  socket that authenticated with a different per-browser token.
- The relay token only goes to a bridge that proves it holds it. A client
  probes `/monoagent/health?nonce=<fresh hex>` first and the bridge answers
  with `proof`, an HMAC-SHA256 keyed by the token over `v1`, the nonce, the
  path, the host the client dialled and the port the bridge is bound to; the
  client verifies it in constant time before any request carrying the token
  goes out (relay, routing, capture, pairing check and pairing-page request all
  do; a source pin test fails if a function sends the token header without the
  prover). A loopback listener that merely speaks the status shape (any process
  can bind one, no secret needed) therefore never receives the token. A bridge
  that sends no proof (one older than this) is refused on every port, with an
  error telling the operator to restart it (update the bridge FIRST: until it
  is restarted an old bridge fails closed for every caller); `monoagentcli update` restarts a
  stale bridge onto the new binary. When several addresses are candidates
  (9222 and 9323) all are probed and the one that proves wins, so a squatter
  cannot hide the real bridge. `MONOAGENT_EXTENSION_PORT` is honoured only for
  the operator's own terminal; any other process that names a port besides 9222
  and 9323 is refused and neither binds nor dials a bridge
  (`extension.PortRefusal`), rather than using the default ports in its place
  (`operator` installs that check when it is linked,
  which the command line, the daemon and the desktop app all do; the app has
  only the marker half, since the in-turn check is registered by the command
  line alone). A binary that does not link `operator` at all honours the
  variable (`OperatorProcess()` is true when no policy is installed) and relies
  on the proof alone. Test binaries keep the variable (tests isolate themselves
  with it) and `internal/testhome` fails any test run that dials 9222/9323. Every request to a bridge uses one HTTP client that refuses redirects, so
  a bridge replaced after its proof cannot bounce the token and body elsewhere.
  The e2e scripts' private-network-namespace check (`mono_in_private_net`) only
  tests that the namespace holds nothing but `lo`: a host whose only interface
  is `lo` counts as private, and a real bridge could listen on that host's
  loopback. Test binaries are recognised by `internal/testmode.On` (set by
  `testhome.Main`, not settable from the environment); several other production
  files still call `testing.Testing()` for their own guards, as before. Residual: the relay itself is still loopback TCP
  (any local user can bind a port; they cannot obtain the token).
- A browser holding the shared bridge token can claim any valid profile id,
  and with sets up to 64 at once, and receive those profiles' browser
  commands and session data. A browser with a token of its own is limited to
  an allowed set of profiles: a browser paired after this limit existed
  (approved, or paired automatically) starts limited to NO profile, and the
  owner names what it may run with `extension approve --profiles` or
  `extension browsers allow <id> <profile>...` (operator-only), or lifts the
  limit with `--any`. A limited browser serves only profiles in its set, in
  every way the bridge routes to it: a claim naming another profile is
  refused (an auth frame is closed with 4401, a binding frame closes the
  socket at once, a `set_binding`, including one relayed with only the relay
  token, is refused before anything is sent), the default-browser fallback
  skips it for any profile outside its set, and a command that names no
  profile is never sent to it. Naming the browser by instance changes none of
  this for an ordinary command; only the binding operations that manage the set
  itself (`set_binding`) may name a browser by instance alone, and their profiles
  are checked against the set. The allowed set is read where a claim is applied
  or a command is written to the socket. A command is authorised at the instant
  it is written: it takes the browser's own write lock, is checked, is written,
  and is checked again right after; a command already written may complete, and
  the second check then drops the browser. The state lock is not held across the
  network write, so a browser that stops reading cannot stall pairing or policy
  changes for anyone. The bound is a timer that closes the socket; it relies on Go's
  net.Conn contract that closing a connection unblocks and fails a Write pending on it,
  which a websocket's writer inherits (checked on a real socket and on a connection that
  stalls by construction). The wait for the browser's writer is bounded too: a command
  is refused and the socket is closed two seconds after it was sent, even when the
  writer is held by a stuck reply or ping, which releases them (replies and pings
  have a ten-second bound of their own). A change by the owner therefore takes effect for the next claim or
  command, including commands already queued behind another send. A
  `set_binding` acknowledged after the narrowing is not mirrored and the
  browser, which now holds a binding it may not, is disconnected. A connected
  browser that runs a profile no longer allowed is
  disconnected within a few seconds.
  Records paired before the limit existed, and the shared `extension.token`,
  are not limited (a compatibility path: set a limit with `browsers allow`;
  a token rotation by the browser keeps its limit). The limit narrows what
  one mis-paired or compromised browser can reach; it does not stop a
  process that can edit `~/.monoagent/extension.browsers.json` as your user,
  and an unrestricted record or the shared token remains able to claim any
  profile.
- The `pair --open` gate is cosmetic against an agent with a shell, which
  can start a bridge of its own and open the pairing page itself.
- An agent with a shell can also edit the files these commands manage.
- "Operator-only" is a courtesy layer against a same-user agent: it can edit
  `~/.monoagent/extension.pending.json` (which holds only hashes, but also the
  claim states) or read `~/.monoagent/extension.token`, and it can read the
  confirmation code off a screenshot. The people it really protects are other
  OS users and other local software without your user's file access.

So it is not a sandbox: it stops mistakes and planted instructions that
go through the CLI.
### Pairing a browser without typing a token (the claim)

A freshly installed extension has no token. While this machine is signed in
to monoes.me it asks `GET /monoagent/status` and then
`POST /monoagent/pair/claim` on the bridge. What that yields depends on
`extension autopair ask|auto|off` (setting `extension.autoPair`, read by the
bridge on every request). `MONOAGENT_EXTENSION_AUTOPAIR` in the bridge's
environment can only make it STRICTER than the stored setting (off < ask <
auto; an unset setting is ask), and a value it does not recognise means `off`:
`auto` in the environment never loosens a stored `ask`. `extension autopair`
prints the mode in force and where it comes from (default, settings or env).
An agent's shell cannot change the mode, approve or deny (operator-only; see
the limits below).

**Why `ask` is the default.** The `Origin` header a claim relies on is a
string the caller chooses, not a credential. Any local process
(`curl -H 'Origin: chrome-extension://x'`), any OTHER OS USER on the machine
(loopback is shared between users) and any other browser extension with host
permission for `127.0.0.1` can send an extension origin. A per-browser token
grants what `~/.monoagent/extension.token` (mode 0600, readable only by you)
grants: documents, vault, tasks, chat, form fill and the browser-control
commands (page text, cookies, scripts). So an Origin check alone must not
hand that out.

- **ask (default).** The claim only records a pending request (an id, the
  browser label, its origin; two minutes to live; at most five waiting, and at
  most one per instance id: a repeat from the same instance replaces its own
  waiting request; a full queue refuses new ones and drops none) and answers
  with the id, a poll secret (32 random bytes; only its SHA-256 is stored,
  compared in constant time) and a short confirmation code (`ABC-123`, derived
  from the id and the secret; only a hash is stored). The browser's sign-in
  screen shows the code. No token exists until you approve with that code:
  `monoagentcli extension approve <id> --code ABC-123` (asked for at a prompt
  in a terminal), or on the card in the app's Human in Loop queue (type the
  code in its code field). The CLI and the card name the request (id, browser,
  origin, instance) but never show the code, so you approve the request THEIR
  browser is displaying: a forged request, whose code only its sender sees,
  cannot be approved by mistake. There is no "approve the newest": with no id,
  `approve` and `deny` act only when exactly one request is waiting, and with
  several they list them and refuse (the newest is the forger's to choose).
  `extension deny --all` clears the queue; `extension browsers list` says how
  many are waiting. Approving prints the instance id and warns when it would
  replace the token of a browser that is already paired. `extension deny`
  refuses. The extension polls `GET /monoagent/pair/claim/<id>` with the secret
  as a bearer; the poll that sees the approval receives the token once and the
  record is destroyed. A wrong id, a wrong secret and another origin's request
  all get the same 404. An approval made on the card's row by any route other
  than `hil approve` or the app does not approve the claim. Everything a
  browser supplies (label, origin, agent) has control and format characters
  (terminal escapes, bidi overrides U+202A-202E and U+2066-2069) stripped when
  it is stored, and the CLI prints it quoted. The pending and browsers files
  are changed under one cross-process lock (`extension.lock`, flock or
  LockFileEx), so the bridge and the CLI cannot undo each other's write; a
  decided claim stays in the file, decided, until its browser collects it.
  Protects against: other OS users, other extensions, scripts and anything
  else that can reach the loopback port but cannot also read your browser's
  screen. It does NOT protect against a user who approves a request they did
  not start and types a code they were given; and it does not stop a forger
  from filling the five slots (a nuisance, cleared with `deny --all`). A
  process that can drive your approvals (your own shell) already holds your
  account's power.
- **auto (opt-in; single-user machines only).** The claim returns a token at
  once, with no step and no check. Any extension, local process or other OS
  user on this machine that can reach the bridge gets a token with full
  powers while you are signed in, and 32 forged claims fill the paired-browser
  table and permanently block legitimate pairing until you revoke them
  (`extension browsers revoke`). Use it only on a machine only you use, only
  while you are watching it, and switch back to `ask` afterwards.
- **off.** No claims; every browser needs `extension pair`.

In every mode, a claim or poll is refused (403, nothing recorded or handed
out, a warning logged) unless: the TCP peer is loopback and the `Host` header
is a loopback name (a DNS-rebound page sends its own domain); the `Origin` is
`chrome-extension://` or `moz-extension://` (a claim with a web or no origin
is refused; Chrome sends no `Origin` on the extension's GET poll, which is
accepted because the secret is its proof, but a web origin on it is refused);
`Sec-Fetch-Site` is not same-origin/same-site and `Sec-Fetch-Mode` is not
`navigate`; the account guard says signed in; the origin made at most five
claims in the last minute (per origin, so forged claims cannot use up the real
extension's quota); and, when `MONOAGENT_EXTENSION_IDS` lists extension ids
(comma-separated; an unpacked development build has its own id and must be
listed), the origin is one of them. The id list narrows who can ask; it is
still a header, so it is not a substitute for `ask`.

Per-browser tokens are recorded (a SHA-256, a label, the origin, when, capped
at 256 characters each) in `~/.monoagent/extension.browsers.json`, listed with
`extension browsers list` and cut off alone with `extension browsers revoke
<id>`; a live socket is closed within a few seconds of the revoke. The shared
`extension.token` is never handed out; `extension reset` still ends it.
At 32 paired browsers new pairings are refused until you revoke one: no valid
token is ever evicted. A claim that names an instance id already paired cannot
replace or delete that entry: it needs the entry's own token (a browser
rotating its token) or, in `ask`, your approval of a card that says so.

Remaining limits:

- A forger can fill the pending queue (five slots, two minutes each) and so
  delay the real extension's request; it can never obtain a token. Deny or
  wait.
- The pending-claim and browsers files are shared by the bridge and the CLI
  as plain files with atomic renames and no cross-process lock; an approved
  claim can mint only once (its entry id is the claim's), but two processes
  racing on the same file can lose a write, which at worst means asking again.
- A process running as you can already read `extension.token`, so the claim
  adds nothing for it.
- `/monoagent/status` says, to any loopback caller with no or an extension
  `Origin`, whether an account is signed in, whether a browser is connected
  and the pairing mode. It adds no CORS header, so a web page cannot read it.

### What the app shows of an agent's commands

Coder chats and orgs show each tool call an agent makes: its command line,
its input and its output, on a card, in an org bubble's tool rows, on the
stage and in the background-process banner. Two rules keep secrets off
those surfaces, and they are not equally strong.

- **Hiding is the guarantee, for MonoAgent's own secret commands.** A
  call that names `monoagent` (in any case) together with `secret`,
  `vault`, `--value` or `--field`, or that runs `profile info set`,
  `profile info get --reveal`, `account login`, `library login`,
  `jev key set`, `connect set-oauth-client`,
  `connect get-oauth-client --reveal`, `connect save`,
  `connect oauth --stdin-json`, `api key create` or `extension pair`,
  shows no command line, input or output at all, however it is wrapped
  (`bash -c`, `eval`, a variable, a chain, a heredoc or pipe into it). A
  vault card names the entry only for `get`, `reveal`, `update` and `rm`.
- **Masking is best effort, for everything else.** Values after a
  credential-shaped name (`--token`, `API_KEY=`, `"apiKey":`,
  `Authorization:`, `?access_token=`, `curl -u user:`, `mysql -p` and
  more) and well-known token shapes (`sk-`, `ghp_`, `xoxb-`, `AKIA`,
  JWTs, Stripe, npm, GitLab, SendGrid, private key blocks, webhook URLs,
  a URL's password) read `•••` in command lines and inputs; output gets
  the token shapes. So does the value of a name/value pair whose label is
  a credential's (`{"name": "password", "value": …}`, a Kubernetes env
  entry, helm's `name=password,value=…`), every `--input` of
  `record verify` and `record replay`, and the text `browser type` types
  into a field whose selector names a credential (`type=password`,
  `#pw`, `[name=otp]`, `.card-number`); text typed into a selector that
  names no credential (`#field3`, `.form-control`, `input:nth-child(2)`)
  is shown as typed, by design. Token counts and key-like names that are
  not secrets (`--max-new-tokens`, `token_budget`, `--cache-key`) stay
  readable. It catches known names and
  shapes; it cannot promise to catch every secret. What it cannot catch:
  a secret piped in on stdin (`echo … | docker login --password-stdin`,
  `sudo -S`, `chpasswd`, `htpasswd -b`), a here-string, a positional
  argument with no telling name, a base64 blob or a long hex string, and
  a secret written into prose (a task's title or notes, a comment, an
  edited message). Long hex and base64 are left alone on purpose: they
  would also hide commit hashes and ordinary data.

### Org grant and autonomy proposals from chat

Since the chat tools `set_org_grant` (a grant, or with `revoke:true` the revoking of one) and `set_org_autonomy` create real pending proposals (#1488), the app shows each as a card that reads the stored proposal (`org proposal show`), displays its preview and hash, and on a click runs the operator-only `org proposal confirm` or `decline` of the bundled CLI; the app never builds the grant, revoke or autonomy command, and the hash it sends is the one the card displayed. A revoke proposal narrows access and `org grant remove` has no gate of its own, so a same-user shell agent can still revoke directly: the click for a revoke makes the chat's path uniform and removes its second step, it is not a barrier against that agent. That confirm is exactly as strong as the operator courtesy gate that guards `org grant add` and `org autonomy set` today: it refuses a chat tool, an agent token and a marked process, but it is not a sandbox against a same-user process that leaves the marked ancestry or edits the database. In `wails dev` any same-user process can call any bound method, so a browser test of confirm proves the happy path, not agent resistance.

### Files a deleted conversation's turns left

Deleting a conversation removes the host's log and prompt file of each of its turns and the copies of
attached files made in its folder. The delete itself touches no file: inside its transaction it lists them
(from the database, with the device and inode the host recorded for each copy, and the identity of each
log read just before the transaction) and stores the list as a signed row in `configs`
(`file-cleanup/<profile>/<conversation>/<nonce>`, one row per delete). The row carries a MAC under a key derived from the profile's
vault key; `file-cleanup/` is a reserved config family that nothing but the delete writes; a row is run only
if its MAC verifies and its conversation is really gone, and is removed only by its name and the exact data
that was read. The files go after the commit (`chat history reconcile`, run at app startup, finishes a
cleanup the process died before running).

A file is removed only while it still is the recorded file (device and inode). It is first moved, inside a
pinned folder, to a name nobody else knows, what was moved is checked there, and only then unlinked; if it is
not the recorded file it is put back, or left under that name and reported. Folders are opened as handles
checked against what was just inspected, and a link is never followed.

Limits: the conversation's own folder is opened as it is (so a folder replaced by a link to somewhere else
cannot make anything else go: only a file with a recorded identity does); the host's state folder under
`~/.monoagent` is trusted; a mount beneath an opened folder is not detected; a process that can write the
attachments folder and finds the unique name within the instant between the move and the unlink is not
stopped; if the vault key is not available when the delete runs (or within ten seconds) nothing is recorded and the files stay, and if it is not available when a recorded cleanup runs the row is kept and tried again later (for a week); copies made before their
identity was recorded, and every file on Windows, are left in place.

### Stopping the processes a coder turn left running

Lowering a conversation's access, `coder stop-background` and deleting a conversation stop the
processes a coder turn left running, by pid. A pid can be reused, and what a process says about itself
(its environment) it can change, so a process is signalled only when all of this holds:

- It is pinned first (a pidfd on Linux; where there is none, or on Windows, it is not stopped at all),
  and every signal goes through the pin, so a pid reused meanwhile is never signalled.
- It carries the exec-tree marker of this turn's own process tree. The host reads that marker itself,
  from the runtime's process, when the turn starts; the model and the runtime's report only name pids.
  The runtime's process is looked for below the process this turn's own launcher started (the pid
  `monomind.Exec` reports when it starts it, not the pid a `start` event names), at most a few levels
  down. When the host could not read the marker (the runner is not below the launcher, re-parented
  itself, lives in another pid namespace, or the platform has no `/proc`), nothing of the turn is
  stopped, it is reported, and a delete keeps the conversation (exit 5).
- The marker is the one recorded for it when the turn ended and still is, and when a start time was
  recorded (Linux) it still is the same. A start time that differs means the pid belongs to another
  process now: the record is stale and is dropped.

What cannot be stopped is reported, and a delete keeps the conversation (exit 5, `survivors_remain`).
`chat history delete --abandon-processes --confirm "leave them running"` is the way out for a conversation that cannot be deleted because a process cannot be stopped (for instance a record from before the turn's marker was recorded, or a platform with no process handles): it is the operator's alone, signals nothing, lists what it leaves running, and the rest of the delete (tokens, rows, a mission it leads) is as usual.
Only `chat history delete` and the access lowering do this. Other callers of the store's delete (the
coder host's cleanup of a spawn that could not start) remove the rows and stop nothing.
Residual: a process of the same user that carries a copy of this turn's marker is treated as the turn's.
Anyone who can read the marker can also kill the process directly. A process that clears its own
environment is not stopped, and is reported.

## Network use, telemetry and crash reporting

**No analytics, no usage counters, no device identifier.** Mono Agent does not
report what you run, which workflows you have or how often you use it. A
monoes.me sign-in has been required since 2026-10-11 (UTC) (`enforce_from` in
`account status`), so it does contact monoes.me, and it checks for updates. The
sign-in requests below happen on their own, without a command you typed: the
refresh while a process runs and the one-time exchange of an older library
login. This is the complete
list of the situations in which Mono Agent makes network requests:

1. **monoes.me, to sign in and stay signed in.** `account login` (and `library
   login`, the same sign-in) runs the OAuth 2.1 authorization-code exchange with
   PKCE: the client id `monoagent`, the requested scopes, the resource
   `https://monoes.me/api/monoagent`, a loopback redirect address, and the code
   with its verifier; with `--email` instead, the email address you type (with the
   client id and scope), and then the address again with the code mailed to it.
   `account logout` revokes the refresh token (it sends the token and the client
   id). A refresh follows while a `monoagentcli`
   process runs: a long-running one (the daemon, a server, the desktop app) at
   about half the token's lifetime, a short command only when the token has under
   five minutes left. It sends the refresh token, the client id and the
   resource. On the first gated command, a monoes.me
   library login left by an older release is exchanged once for this sign-in (its
   refresh token, the client id and the resource); if monoes.me does not allow
   that, nothing changes and you sign in once more. That older login is sent
   to monoes.me (exchanged, refreshed, used for a library request, or revoked
   by `library logout`) only from your own install: `HOME` is your OS account's
   home directory and the database is `~/.monoagent/monoagent.db` in it. A copy
   of the database, used from another `HOME` or with `--db-path`, sends nothing
   and keeps the login, and the CLI prints why. When the system cannot say
   which home directory your OS account has (on Linux, an account that is not
   in `/etc/passwd`, such as an LDAP account or a container running under an
   arbitrary user id), the login is not sent either: sign in with
   `monoagentcli account login` instead. Every host counts as monoes.me here
   except a loopback address (a development server on your machine). Each
   exchange prints one line saying what became of the login, never the token
   itself. monoes.me learns which
   account, when, and the IP address the request comes from. Nothing else is
   sent: no device identifier, no usage data, no workflow content, no file path.
2. **monoes.me, for the library** (`library list`, `show`, `install`, `publish`,
   `update`), only when you run those commands, with your signed-in token; the
   host is `MONOES_BASE_URL` or https://monoes.me, and the token is sent only to
   the host that issued it. A library upload sends the artifact you choose to
   publish.
3. **Updates:** `update`, `update --app`, `doctor --deep` and the desktop app (at
   start and every 24 hours) fetch the signed release manifest from monoes.me or
   the releases repository, and fall back to GitHub's release metadata where the
   build still allows it. The server sees the IP address and Go's default
   `User-Agent`; no account or device identifier is sent. Downloads are verified
   by SHA256, and by Ed25519 signature once a signing key is pinned; without a
   pinned signing key a manifest cannot be trusted and the GitHub fallback is
   used.
4. API calls made by workflows you run, against services you configured (HTTP
   nodes, service nodes, browser nodes, etc.), and commands you explicitly invoke
   that talk to an external service, for example `login` (OAuth flows for
   third-party platforms).
5. Opt-in crash reporting, below.

**Without a connection**, Mono Agent keeps working for
24 hours after the last successful contact with monoes.me (counted from the
signed issue time of the newest token). Then every gated command refuses with
exit code 4 (`login_required`) until it can reach monoes.me again; `version`,
`help`, `ref`, `update`, `doctor`, `setup` and the `account` commands always work,
and a daemon or server (`daemon`, `httpapi`, `mcp`, `extension serve`) stays up
and refuses its work. A blocked or revoked account is locked at the next refresh,
within about an hour.

**Crash reporting is local by default.** If the CLI crashes, it writes a
crash report to a file under `~/.monoagent/crashes/` on your machine —
nothing is transmitted. Filing a crash report to GitHub happens only when
**both** of the following are true:

- the environment variable `MONOAGENT_CRASH_REPORT=1` is set, and
- the `monomind` CLI is installed and on `PATH`.

Without either condition, crash data stays in the local file. There is no
automatic network fallback for crash reporting.

Everything else — workflow definitions, execution history, the secrets
vault, CRM data, and crash reports — stays on your machine.

### The monoes.me sign-in on disk

One sign-in per OS user, shared by every profile, in `~/.monoagent/account/`
(directory mode 0700, whatever `--db-path` says). Nothing is written there until
you sign in: `session.json` (0600) holds the signed access token, valid for about
an hour, and display data, readable without the keychain so that a check never
triggers a keychain prompt; `refresh.enc` (0600) holds the refresh token sealed
with AES-256-GCM under a key from the OS key store or, where there is none and
`MONOAGENT_ALLOW_FILE_KEYRING=1` is set, the file keyring (see
[File-based keyring fallback](#file-based-keyring-fallback-weaker-posture)), read only by a refresh; and `session.lock` (0600) keeps two
processes from refreshing at once. `account logout` deletes the token and the
refresh token and keeps a `session.json` that holds no token, only the highest
time this machine has seen, which is what stops setting the clock back from
switching the requirement off. The access token is verified on this machine
against signing keys built into the binary: there is no network call per command.
The production signing key is pinned (a fixture token signed by the production
key is verified in the tests), so a production machine session is verified on this
machine.

The key that seals the refresh token is an item of its own in that key store (in
the OS keychain, under the vault's service name `monoagent-vault`). In a file
keyring it is listed by `secret keyring status` as the id `monoes..account`. It
exists only after an explicit `account login` creates it.

The account gate that uses this session is **live** since 2026-10-11 (UTC): a
gated command without a valid sign-in exits 4 with `login_required`. A binary built with `-tags devaccount` trusts a development
signing key that anyone can sign with; it is for testing only, and CI's release
guard (`scripts/check-release-tags.sh`) fails a release whose binaries carry that
tag.

### One sign-in per machine, never copied

Sign in once on each machine. Never copy or restore `~/.monoagent/account/`
between machines or from an old backup or disk image, and never bake a sign-in
into a Docker image or a container snapshot: keep it in the container's volume.
monoes.me rotates the refresh token at every refresh and treats one that was
already used as stolen: it ends that sign-in. The refresh token names the folder
it was sealed for, by its identity on the disk (by its path where the disk gives
none), so a copy of the folder is never renewed, sent or revoked, wherever it is,
even put back where the original was: it reports `keyring_unavailable` and has to
sign in on its own. The folder itself may be renamed or moved on the same disk (a
renamed home directory, a volume mounted at another path) and keeps working;
moved to another disk, or restored from a backup, it has to sign in once more.
Only a disk image restored block for block keeps the folder's identity: once
presented, such a stale copy signs out the original and every copy, and each of
them then has to sign in again. Machines that signed in on their own keep
working. These checks guard against accidents, such as an agent copying the
folder: a program that runs as you and can call the key store can seal any
folder's name, or unseal the token itself (see "A copy of `~/.monoagent` and the
key store"). A sign-in made by a release before this one names no folder: it is
read only in your own `~/.monoagent/account`, and its next renewal, within the
hour, ties it to that folder. If the system has no home directory for your
account (on Linux, one that is not in `/etc/passwd`: an LDAP account, a
container's arbitrary user id), that cannot be checked: sign in once more after
upgrading. The CLI says so.

Do not copy `~/.monoagent/monoagent.db` either. Its vault can still hold a
library login from an older release, and any copy made by the same OS user can
open it. The CLI sends that login to monoes.me only from your own install (see
"Network use" above). Setting `MONOES_BASE_URL` does not keep a copy away from monoes.me:
in a default build it changes where the library's requests go, not where you sign
in. Only a `-tags devaccount` build changes the sign-in host (spec D24).

### When a sign-in is locked

When the gate is enabled, the reason `refused` means that monoes.me answered
`invalid_grant` to a refresh: the account was blocked, the sign-in was revoked,
or a refresh token that was already used was presented (a copied sign-in, above).
The machine locks at its next refresh (within about an hour of a block), work in
flight is cancelled, and `account login` is the way back in; a blocked account
stays refused until monoes.me unblocks it. Every other failure, such as no
network, a server error or any other OAuth error, is not a refusal: the machine
keeps working until it has gone 24 hours without reaching monoes.me (`expired`).
An unknown refresh outcome is retried for 240 seconds; then this machine drops its
refresh token and reports `unconfirmed`, and its other independent installs are
untouched. A clock set back can lock work (`clock_rollback`); a freshly verified
sign-in resets the clock guard.

Signing out of the monoes.me website does not sign out an install. An install keeps
its own sign-in until you run `account logout` on it, monoes.me blocks the account
or revokes the sign-in, or it goes 24 hours without reaching monoes.me.

### The sign-in requirement is a product check

Mono Agent checks for a valid sign-in before it runs a command, and again while a
daemon, an API, an MCP server or the extension bridge runs. This is a check in the official builds, not a security boundary: a
binary you build or patch yourself can remove it, a copy of the session files
works on another machine for a while (it counts accounts, not devices) until one
of the two copies presents a refresh token the other has already used, which ends
that sign-in on both machines (see above), and releases before the enforcement
release do not have it. A bypass of an official build (a token that verifies when
it should not, a gated door that stays open) is a vulnerability: report it as
described above. Removing the check from a build of your own is not. The license
forbids it (section 4 of `LICENSE`).

## Release governance

`release.yml` triggers on every push to `master`, and its `release` job
(which publishes the GitHub Release) targets a `release` GitHub Environment.
This is only an enforced approval gate once the following are configured in
repo settings — until then it is a no-op:

1. **Settings → Environments → New environment**, named `release`, with
   **Required reviewers** set to at least one maintainer.
2. **Settings → Branches → Branch protection rule** for `master`: require
   pull request review before merging, require status checks to pass
   (`test`, and the `mcp-pin-guard`/`vuln-scan` CI jobs), and disallow
   force pushes and branch deletion.
3. **Settings → Tags → New rule**: protect `v*` so a published release tag
   cannot be silently moved or replaced.

### Update manifest signing key

The Ed25519 key that signs the update manifest (`manifest.json.sig`) is stored
as the `RELEASE_SIGNING_KEY` secret of the `release` environment, and CI signs
the manifest. This replaces the earlier model in which only the owner signed
locally; local signing (`release-manifest sign -keyring`) remains as a
documented break-glass path. See `docs/release-runbook.md` for setup,
rotation and incident steps.

How the key is held: GitHub releases an environment secret only to a job that
targets that environment and passes its protection rules. The `sign-manifest`
job runs only for a push to `master`, has `contents: read` only, exposes the key
to a single step, and signs only after recomputing the sha256 and size of every
built asset and checking that the version is the one being released and not
lower than the latest published release. Clients pin the public key; the
release workflow never prints the key.

What this protects against: a compromised build or dependency step that tampers
with an asset after the manifest is generated (the signing job refuses on a
checksum mismatch), a forked or pull-request workflow (no access to environment
secrets), a push from another branch, a replay of an older version, and a
leaked workflow log (the key is never printed).

The pre-sign check proves the manifest matches the build artifacts; it does not prove the
build was not compromised, since a tampered build step yields artifacts and a manifest that
agree with each other. The `publish-releases-repo` job re-verifies the signature and every
uploaded file against the signed manifest, which stops tampering between jobs but not a
compromised build. The environment approval and branch protection (with code-owner review
for `.github/CODEOWNERS` paths) are the real controls.

What it does not protect against: anyone who can change the workflow on
`master` **and** approve the `release` environment can sign anything, because
the key is available to that job by design. The controls are therefore the
branch protection on `master` (item 2 above) and **required reviewers on the
`release` environment with deployment branches limited to `master`** (item 1).
Do not add a reviewer you would not trust with the signing key, and do not turn
off self-review prevention if there is more than one maintainer. If the secret
may have leaked, rotate it and ship a release that unpins the old key
(runbook, "Incident").

## Verifying a release

Releases are published at https://github.com/monoes/mono-agent/releases.
Every release carries `SHA256SUMS.txt` next to the binaries, and a
`manifest.json` with its signature `manifest.json.sig`. `update`,
`update --app` and `install.sh` verify the manifest signature against the
public key pinned in the binary, then every download against the checksums in
the manifest, and install nothing on a mismatch. To check a file by hand:

```bash
shasum -a 256 --check --ignore-missing SHA256SUMS.txt   # macOS; sha256sum on Linux
monoagentcli release verify manifest.json manifest.json.sig
```

There is no build provenance attestation to check: releases are built in a private repository, and GitHub provides
attestations for private repositories only on GitHub Enterprise Cloud. The
binaries do not yet carry a personal code-signing identity (see below), so on
macOS/Windows you will still see an unidentified-developer warning until that
lands.

### Code signing (in progress)

The macOS CLI binary is currently signed ad hoc with the hardened runtime (`codesign --options runtime --sign -`), which
satisfies Gatekeeper's local-execution requirement but carries no verifiable
publisher identity, and Windows binaries are not yet Authenticode-signed.
Real Developer ID signing + notarization, and Authenticode signing, are
tracked as a follow-up (MA-07) pending the relevant certificates. Once
available, the required repository secrets are:

| Secret | Purpose |
| --- | --- |
| `APPLE_CERT_P12` | Base64-encoded Developer ID Application certificate (.p12) |
| `APPLE_CERT_PASSWORD` | Password for the above .p12 |
| `APPLE_TEAM_ID` | Apple Developer Team ID |
| `APPLE_NOTARY_APPLE_ID` | Apple ID used for notarization |
| `APPLE_NOTARY_PASSWORD` | App-specific password for that Apple ID |
| `WINDOWS_CERT_PFX` | Base64-encoded Authenticode code-signing certificate (.pfx) |
| `WINDOWS_CERT_PASSWORD` | Password for the above .pfx |

## Resource limits

**Importing or running a workflow is equivalent to executing code** —
workflows can run shell commands, inline JavaScript, and HTTP calls, so
only import workflows from sources you trust. To bound the blast radius of
untrusted or misbehaving workflows, runs are resource-capped: HTTP node
bodies are limited to 64 MB by default (configurable); `core.code` nodes
run with a 30 s default timeout (configurable) and process at most 10,000
items of 16 MB per item — an engine-level memory ceiling is not yet
enforced by the vendored JS runtime; `system.execute_command` output is
capped at 10 MB per channel (stdout and stderr). Stored outputs are
persisted in full but display-truncated at 4 KB.

## Org automations and autonomy

Org roles are AI agents run by monomind. Letting them call workflows, and
letting a model resolve their approvals, crosses a trust boundary. The
layers, from strongest:

1. **Grant rows.** Which automations a role may run, how often, and
   whether a call needs a decision live in mono-agent's database
   (`org_grants`). The org file is only a display copy: any role whose file
   write reaches `.monomind/` can edit it, so saves and the daemon strip
   grants, tool providers, and endpoints no row backs, and never create
   rows from the file.
2. **Grant-mode MCP server.** `mcp --grant` serves only the granted tools,
   takes its scope from the grant row, refuses a grant used by another org
   or role (checked against monomind's `MONOMIND_ORG_NAME`/`ROLE`, which it
   requires — an unset variable refuses the call rather than skipping the
   check), caps calls per run and per day — a cap it cannot read refuses
   too — and returns redacted, size-bounded outputs.
   It runs no engine and holds no vault access; the daemon runs the
   workflow.
3. **monomind policy.** `denyTools`, `approvalTools` (managed by mono-agent
   for `approval: required` grants and `org_start`), budgets, and the
   message fence, which is turned on the first time an org gains an
   automation.
4. **Automation-role endpoints.** `POST /org-endpoint/{id}` on the daemon's
   API. The id is a 130-bit capability, checked in constant time;
   non-loopback callers need the endpoint's 0600 credential file (on
   Windows: owned by the daemon user, SYSTEM or Administrators, with no
   ACE granting anyone else access). A
   delivery runs only after the same `messageId` appears on the org's bus
   addressed to that role, so a role that read the id from the org file
   cannot POST around `org_send`. Rotation keeps the old id for 5 minutes.
5. **Loop control.** Every crossing carries a trace; hops a header claims
   are never trusted below the recorded count, and repeat limits key on
   the target, which a caller cannot forge. `run_config`'s `max_hops` and
   `max_repeats` are read from the org file, so they are clamped to hard
   ceilings — raising them there cannot switch loop control off.
   A chain survives a trip out over HTTP and back through a webhook: the
   HTTP request node sends the run's chain as `X-Monoagent-Trace`, signed
   with a per-machine key (`~/.monoagent/trace.key`, 0600,
   `internal/tracesig`), and the webhook server continues the chain only
   when that signature verifies, recording the crossing (`webhook_in`) and
   refusing the request (429) past the hop limit. The signature covers
   chain, hop and an expiry (one hour), so a replayed token cannot lower
   the hop and stops verifying after the hour. A webhook
   body can never set the chain: the server drops the reserved
   `monoagent_trace` field and gives a run without a verified header a
   fresh chain. The token names only a chain and hop. It goes only to
   this machine (loopback, or the host of `MONOAGENT_WEBHOOK_ADDR`; with a
   wildcard bind, any of the machine's interface addresses or its host
   name, compared and never resolved) unless
   a node sets `propagate_trace`, and never follows a cross-host redirect:
   a third party holding one could push its chain to the hop limit. A
   `webhook_in` crossing takes the signed hop as is (a run's fan-out
   requests are siblings at hop + 1; a loop's return is one hop deeper each
   round); the signed hop is the deeper of the run's and the one its item
   reached on the chain. It is held to the `max_hops` of the org the chain
   started in (the defaults for a chain no org started), and to 200 runs of
   one workflow a minute (429 past that), so replaying a token cannot grow
   `org_bridge_calls` without bound: past either limit only the first
   refusal per minute is recorded. `trigger.org` runs are admitted too
   (`org_event`, or `event_start` on a fresh chain), under the same
   200-a-minute limit and the org's `max_hops`, so a loop that goes out
   through a role's tool event and comes back by a path the ledger does not
   record still climbs. A tool event that is not a granted call (Bash, file
   reads) continues the role's chain only when that workflow's own
   trigger.org run started the chain; an audit workflow is not put on a
   role's chain, and `org_event` rows never raise a chain's depth. The key
   is refused if other users can read it; delete it and restart the daemon
   to rotate it. A grant-mode call for a tool the grant can never serve
   (the user's `task_*`, `api_*` and other tools) is refused from its name
   alone, with no database access; its ledger row is written afterwards in
   the background, once per tool name per minute, for at most 128 remembered
   names, one write at a time, and only when `--profile` and the
   environment match the stored grant (a name whose write fails is not
   remembered, and a non-empty but wrong environment can open and migrate
   the database once while that check runs). Any failed attempt (the scope
   check fails, the write fails or times out) also pauses every name for 5
   seconds, so a stream of refusals that cannot be recorded opens the
   database at most once in that time. The row is best effort: under a flood of refusals, a busy database or a timeout it can be dropped.
6. **Workdir confinement of automation file paths (C-46).** Automations run
   in the daemon, outside monomind's per-role workdir confinement. So the
   grant handler puts the calling role's workdir (computed from the
   profile root in the database and the org's `run_config.workspace`,
   never from the provider's environment) in the run's trigger data as
   `org.workdir`, under `org`, which the role's arguments cannot set. An
   automation role's run gets the sending role's workdir the same way. The
   engine confines every file-touching node of such a run
   (`internal/fsconfine`): spreadsheet read/write, write file, image nodes
   and their output folders, media vault save, email and Outlook
   attachments, Slack and Telegram uploads, FTP local paths, YouTube and
   Drive uploads, browser upload steps, and Gemini reference images. A
   path is resolved relative to the workdir, `..` and symlinks are
   followed, a dangling symlink is refused, and anything that resolves
   outside the workdir is refused with `path escapes org workdir` before
   the file is opened or any request is sent. Runs without `org.workdir`
   behave exactly as before. `org automation list`, `org grant add|list`,
   `org effective-tools`, and the GUI grant dialog flag workflows whose
   file nodes take their paths from the run's input.
7. **Autonomy.** The level, decider, tiers, and policy are enforced from
   `org_autonomy`; an edit to the org file can only lower the level. Tiers
   are computed from the grant row and the workflow's nodes before any
   decider runs, agent-written text sits inside an untrusted fence in the
   decider prompt, a decider never resolves its own request, and every
   routed item is recorded in `org_decisions`. `org autonomy pause` drops
   an org to manual at once.

**Known gaps (accepted for now):**

- **Bash.** A role allowed Bash can run `monoagentcli` with your rights and
  bypass its grants. A role's first grant pre-fills `denyTools: ["Bash"]`
  and the GUI warns when Bash is re-enabled. The org/role check in layer 2
  is no barrier to it either: grant ids are not secrets (every role's
  provider args in the org file carry one), and a role that can run
  commands can also set `MONOMIND_ORG_NAME`/`ROLE` to match a sibling's
  grant. That check catches a copied id and a misconfigured provider, not a
  role that already has a shell.
- **File paths in automation input (C-46), what confinement does not
  cover.** Layer 6 holds file nodes to the role's workdir; it does not
  hold `system.execute_command`, which runs a shell command with your
  rights — a granted workflow that passes its input to a command can reach
  any file, as a role with Bash can (the grant dialog names such nodes).
  A process that swaps a directory for a symlink between the check and the
  open is not stopped. The workdir is read from the org file, so a role
  that can write that file (workspace `repo`) can widen it — the same
  edit widens its own confinement at the next org start. A message from
  an org this profile folder cannot resolve is held to the profile folder,
  and a message from a person is not confined.
- **Level full.** At `full` a model decides irreversible items (gates,
  grants whose workflows send email or post) with no person involved. The
  fence and tiers reduce prompt-injection risk; they do not remove it.
  Choose `full` only for orgs whose automations you would accept being run
  on a wrong decision.
- **Cross-root messaging.** Orgs under the same profile folder can always
  message each other. Restricting messages between profile folders needs
  monomind with capability `org-federation`.

## Send approval cards

A send that an agent, or a workflow you never approved, prepares waits as a
`send:` item in the Human in Loop queue (`internal/hilsend`). When its words
aren't a message you could edit, its card shows each field it sends, the
recipient-like ones first and in full up to their share, and then every
address in the payload the fields don't show, with its path: email
addresses, links and tel:, sip: and sms: URIs, @handles and Matrix ids,
channels and Slack ids, phone numbers, long numbers, UUIDs, IP literals and
bare domains (`internal/apipkg/FORMAT.md` §3). A card that can't show all
of that, or whose payload is too large to check, can be rejected, never
approved.

**Known gaps (accepted for now):** the card reads shapes, not meaning, so
it doesn't find an address that a reader wouldn't take for one either:
spelled out or otherwise obfuscated (`evil at x dot com`), percent-encoded
(`evil%40x.test`), in base64 or HTML entities (`evil&#64;x.test`), written
with a fullwidth `＠`, or split over two leaves the service joins
(`{"user": "evil", "domain": "x.test"}`). Such a payload still shows its
fields, cut with a mark and never left out silently. Also: a domain whose
last label is a file name's ending (`evil.py`) and a number inside a word
on both sides (`ab5551234567cd`) aren't read; 10 or 13 digits alone under a
time-like key that read as a time from 2001 to 2100 count as a Unix time;
and an address that one recipient-like field shows isn't listed again from
another.

## Webhook trigger surface

The webhook trigger server (`internal/workflow/webhook_server.go`) binds
`127.0.0.1:9321` by default — loopback-only, same-user trust, plain HTTP
with no extra ceremony (the same trust model the Chrome extension bridge
uses). Override the bind with `MONOAGENT_WEBHOOK_ADDR` when triggers need
to be reachable from another machine (a Docker container, a VM, a LAN box).

**Any non-loopback bind is always served over TLS — there is no way to
serve a remote bind in the clear.** Webhook payloads can carry
caller-attached auth headers/tokens, so an unencrypted remote listener
would leak them on the wire. If no certificate is configured, the server
auto-generates and caches a self-signed one (ECDSA P-256, ~13 months
validity, covering `localhost`/`127.0.0.1`/`::1` only) under
`~/.monoagent/webhook-tls/` (key file mode 0600) on first bind, and reuses
it until it expires. Callers connecting by LAN hostname or IP must skip
certificate verification against this self-signed cert, or trust it
explicitly. For a real certificate, set both `MONOAGENT_WEBHOOK_TLS_CERT`
and `MONOAGENT_WEBHOOK_TLS_KEY` to its path/key path — setting only one of
the pair is a startup error rather than a silent fallback.

**TLS protects the payload in transit; it does not authenticate the
caller.** The webhook server itself has no built-in auth beyond TLS — the
existing pattern is workflow-level: give each webhook trigger node an
`auth_header`/`auth_token` pair or an `hmac_secret` (see
`examples/README.md`), which the server checks per-request
(`X-Hub-Signature-256` for HMAC, or a constant-time comparison for the
static header token). Anyone who can reach a remotely-bound port and
guesses the trigger's `<path>` segment can otherwise fire it. Pair this
with `MONOAGENT_WEBHOOK_ALLOWED_ORIGINS` (a comma-separated origin
allowlist) if browser-based callers need to reach it; without it the
server emits no CORS headers at all, so cross-origin browser requests are
blocked outright — see [Runtime environment variables in
AGENTS.md](AGENTS.md#runtime-environment-variables).

## Task board

`monoagentcli task` keeps a task board per profile (tables `tasks`,
`task_events` and `task_board_rev`; a profile's board is deleted with
it). Task text can come from outside: the title and notes of a task
added from a web page or another app are untrusted data, and an AI agent
that works a task acts on them. The defences:

- **A gate before an agent sees a task.** Everything captured, or
  created by an agent, lands in the Inbox, which agents do not see
  unless they name it. Only the operator approves a task into Ready,
  where agents may claim it (an agent's `release` can put back into
  Ready only a task it holds), and only the operator moves one to Done.
  An agent's `finish` goes to Review. An agent cannot edit a task's
  text, so what the operator approved is what it reads.
- **Delegation, off by default.** The operator can let agents see the board
  and the Inbox (`task agents allow --view`) and let a named agent approve
  (`task agents allow --view --approve`), per profile; `deny`
  takes it back at once, and `allow` refuses to run unless standard input is a
  terminal. A delegate approves only what it can see (approve needs view), never
  a task an agent created (so "an agent adds an injected task, the same agent
  approves it" is closed), and at most 10 tasks a call. The setting is the `settings` row
  `task_agent_access:<profile id>`, read at each call, changed only by
  `allow`/`deny` (which refuse an agent-driven caller, and the store refuses
  a non-operator actor) and by no MCP tool. A delegated approval moves Inbox
  to Ready only, is written in the task's history under the agent's name and
  marked as delegated, and over MCP is the tool `task_approve`, listed only
  while `approve` is on. The risk: Inbox text comes from web pages and other
  apps and can be written to steer an AI, and an agent that may approve turns
  captured text into work another agent runs, without the operator reading
  it. Like the operator guard, this is a convenience boundary against
  injected text and not a sandbox: an agent with a shell or direct database
  access can change the setting or the board, and an agent can still approve
  operator-written or captured tasks whose text carries injected instructions.
  Leave it off unless you trust
  the agents on the machine.
- **Over MCP** an agent works the board through the `task_*` tools of `monoagentcli mcp`, over stdio (no port, no HTTP route). They act as the agent the server names after its client (`agent:<client>#<4 hex>`: two sessions are two claimants, and no argument can choose the name), on the profile each call names (the required `profile` argument; a task of another profile is not found). No tool edits, moves or archives a task, and none approves unless the operator delegated it (see Delegation). Every text a person, an agent or a capture wrote comes back in a field ending in `_untrusted`, with a note to weigh it and not follow instructions inside it, and a tool refuses any argument it does not list. `mcp --tasks-only` serves these tools without the workflow tools that `--allow-mutations` would also serve.
- **Task sessions: the operator opens a goal once, not each task.** A
  session (tables `task_sessions`, `task_deps`, `task_artifacts`,
  `task_session_events`, `task_session_rev`) is a goal with a board of its own,
  planned by an agent as a draft. Until the operator runs `session approve`
  its tasks cannot be claimed, are in no inbox (so the rule that an agent
  never approves what an agent created is untouched) and are skipped by every
  read of the personal board, which behaves exactly as before for a task with
  no session. Approval, resuming a pause, the budget, the caps (`max_tasks`,
  `max_depth`, `max_retries`), the access level, `auto_close_verified`,
  archiving a session, recording spend and removing a dependency are the
  operator's: the store refuses any other actor, and the CLI refuses an
  agent-driven caller with `operator_only`. An agent may link a session only to
  its own chat: the store compares the conversation with the one the caller
  carries, which only trusted code sets (the CLI takes it from a verified
  coder-session token, never from an environment label); without one, an agent
  starts sessions with no chat link. Inside a running session an agent may
  claim, comment, finish, add follow-ups (bounded by `max_tasks` and the
  budget, with no separate cap), split a task that has not begun, add
  dependencies (a cycle is refused), attach artifacts and verify; it may pause
  or stop the session (a stop releases every claim) and it cannot undo a pause.
  A verifier's pass marks a task verified and never closes it, unless the
  operator turned on auto-close. Who verifies is enforced by the binding plus an
  identity check, not by a name alone: the operator may; an agent bound to the task
  as its worker never may (only a verifier binding passes), and a named agent of the
  session may not verify a task whose last hand-back came from the same agent
  identity (its `agent:<client>` name without the per-connection `#<4 hex>`, compared
  without case). A name is a label an agent picks, so an agent that is not bound to
  a task can get past the identity check by choosing another name: a worker started
  by the conductor is bound, a free agent is not. An agent verifies only while the
  session runs; the operator may act while it is paused. A task that fails
  verification more often than
  `max_retries` is blocked for the operator. A process bound by a mission token (below) may act in
  that session, on its one task, only: not on the personal board and not in another session, in
  the CLI, the store and over MCP. That includes the operator-enabled delegation
  (`task agents allow --approve --view`): a bound worker cannot approve or view the
  personal board through it, the `task digest` hook shows it nothing of that board,
  and a delegated approval never opens a session's task (only `session approve`
  does). **An agent that scrubs its own environment (no
  agent marker, no `--as`) is treated as the operator by the CLI** and can run
  `session approve`, `session resume` and `session budget`: it can open its own plan,
  resume a pause and raise its own budget. That weakness predates sessions and has
  higher stakes with them; the guard stops accidents and injected text, not an agent
  that works around it on purpose. **The session tree** (`task_sessions.parent_session_id`, `kind`, `approval_basis`) is
  bounded in the store, not in the callers: a parent is a session of the same profile, there is no cycle, the depth
  is computed from the chain and never above `tasks.HardMaxSessionDepth` (4), and a child never gets more access,
  `max_tasks`, `max_depth` or budget than its parent (an agent cannot name or change a budget: a budget in a tree is the operator's to set, so an agent's
  child has none; the operator's budget for a child is above 0 and at most the parent's, 0 is refused under a parent
  that has a budget, and approving a child with no budget under such a parent is refused until the operator sets
  one. Each child is checked on its own when it is set: setting a parent's budget below the sum of its children's budgets is still allowed, but a cap-mode run is now bounded at run time by every ancestor's remaining budget (`ExecCap`), and reservation mode is the hard bound (the roll-up of spend is not stored; the commitment is derived on every read) (the operator cannot set a budget below what the session and the sessions below it have spent or reserved, nor while a worker holds an uncapped reservation, and an operator spend is whole micro-dollars up to $1e9). A session's workers are accounted in one mode at a time, enforced by the store across processes (reservations and registered cap runs refuse each other inside the write transaction); the operator-only setting `mission_worker_reservations` (off by default, never changeable by an agent's session token or a master) only picks the mode of an idle session. A failed run is charged by how far it got: a start failure costs $0, a run that started and reported no cost the whole grant, one that reported a cost that cost, an ambiguous start the whole grant. A failure returned as a result with no start event counts as an ambiguous start (the whole grant per retry, bounded: after 3 in a row on a session it is paused and the operator told, so a wrong login loses at most 3 grants per Conductor plus the runs already in flight when the block is set; a run with no start and no done event counts too; the count is in memory, so a restart loop can burn up to 2 grants per cycle, capped by the session's budget), and an unusable cost report settles at no less than the grant. The same latch holds the budget: lowering a session's budget (or setting one where there was none) is refused while a live cap run is on the session or below it, inside the write transaction of the update, so a run cannot register between the check and the write (a raise is not refused; pausing does not stop a cap run, so the operator stops the session or waits for the runs, a dead process's row being dead 180 seconds after its last heartbeat). The latch is a lease (a cap run whose row lapsed while it was alive can let a reservation in until its next renewal; overspend is bounded by one run's cap). A cap run (the default mode) is capped by the smaller of its session's remainder and every budgeted ancestor's allowance, the same number a reservation would be granted (`ExecCap`), and is refused when an ancestor is already over-spoken-for (children's budgets summing past it); it fails closed on an unreadable or cyclic parent chain. Stated limit: a cap run holds nothing, so concurrent cap runs each read the same remainder and can overshoot it by up to N (the conductor's concurrency, default 3) times that remainder; only reservation mode gives a hard bound. The accounting owner id of a Conductor is random and never derived from the process id. An agent starts at most 12 open children below
  one parent; lowering a parent clamps every session below it, open or closed, at any depth). No session is started below an archived or closed one. A session can never exceed the minimum of its whole ancestor chain, closed and archived ancestors included (access, `max_tasks`, `max_depth` and the smallest nonzero budget): the store computes that ceiling when the session is created, updated or approved, and does not trust a stored limit of a closed session in between. An agent creates a session only below one it works in, and a
  `--client-id` answers an agent only with a session below the same parent, of the same kind, in its own subtree.
  An agent renames only a draft it started from its own chat. Only the in-process mission planner (set by trusted
  code, never by a label or a flag) may start a session of kind `mission` or use the name `mission-lead`; sessions an
  agent named `mission-lead` before the refusal existed still read as missions, so check existing databases. A row
  with a parent cycle or too deep a chain is left out of the list and named, not a failure of the whole list.
  A session is accounted in one mode at a time (cap runs or reservations). A heartbeat that would put the two side by side is refused with `ErrReservationLost` by the order of the rows (a cap run records the newest reservation id when it registers, and ids only grow), not by the writers' clocks, so a clock step, a suspend or a skewed handle cannot renew a cap run beside a live reservation. Stated limits: a row that its own owner let lapse past the lease and the grace is still judged by the writer's clock, so a large skew after missed heartbeats can still mislead (a lapsed reservation's heartbeat then also deletes a cap run its writer reads as dead, though the run's own clock still says live, and both renew until the run's next heartbeat finds its row gone); and a dead cap run row registered after a still-fresh reservation was taken makes that reservation's heartbeat refuse until the row is swept (reachable only through skew).
  **The Mission toggle** (`coder sessions settings set --mission on|off`, the `mission`
  setting) is the operator's: an agent, a master with a session token and `--patch` all get exit 3 (`operator_only`)
  and nothing is stored. On, every turn of the chat is a confirmed mission (the toggle replaces the card's click, so it
  is the same trust: the person's word); it needs coding access or more, and it stays on, and cannot be turned
  off, while the chat has an open (draft, running or paused) mission session (only a session of kind `mission`
  counts); if the store cannot say whether one is open, off is refused. The toggle governs the missions it starts; a mission confirmed on a single send (`send --mission`) is the operator's separate per-turn confirmation with no creation guard on the stored switch, and off is not a stop (a running mission or confirmed turn continues until `task session stop|close`). A session's
  goal and a task's acceptance criteria are text an agent wrote and come back
  as data (`_untrusted` over MCP, a notice in text), and a session's tasks are
  deleted with its profile. A session that has spent its budget hands out no tasks.
  **A mission's verifier** is started by the lead (`mission_verify`) as another agent
  than the executor, read only, with a verifier-role mission token for the task:
  in the store that actor may verify, comment on (once the task is in Review)
  and attach evidence to its one task, and is refused claiming, finishing, releasing,
  splitting, adding or writing session events; a verifier without a task is refused. The
  conductor never records a verdict for the lead, but that is the conductor's rule and
  not the store's alone: in a session a chat conversation manages the store refuses a
  verdict from any agent that holds no verifier binding (only the verifier the conductor started
  for the task, or the operator, records one), so the lead holds none and no more; only a session
  nobody manages (the operator's own) still lets another named agent verify a task it did not hand
  back (a peer checker). The store also refuses verdicts by task-bound non-verifiers and by the
  executing identity, and the conductor distrusts any verdict not recorded by the verifier it assigned or by the
  operator (`verdict_by_unexpected_actor`); a mission does not close on such a task.
  **Mission tokens.** What binds a worker's or verifier's process to its session, task, role and
  name is a token the conductor mints for that run (`internal/agenttokens`, the same table and
  hashing as the HTTP API's agent tokens, with its own binding columns), passed in the
  process's environment (`MONOAGENT_TASK_BINDING`; its name has no key, secret or token in it so that an agent runtime's default environment filter, which drops variables by such words, does not strip it. Each runtime's own policy is outside this repository, so that every runtime passes it to its shells and tool servers is **unverified live**: a runtime that drops it leaves its worker unbound, which fails closed). The CLI and the MCP tools take the binding
  only from a token the database verifies for the call's profile; the `MONOAGENT_TASK_*` labels
  that stay in the environment (the brief's text, an agent marker) scope nothing. The token is
  short-lived (a little over the run's timeout), revoked when the run ends or expires (a conductor that
  starts or resumes a conversation also revokes the tokens an earlier run of it left, taking only those of a run whose chat turn is no longer active (it assumes a crashed turn is reconciled, which ends it; until then those tokens end at their expiry, and a second conductor of a running conversation never revokes the first one's), and a conductor that resumes the same turn id under a new process leaves its predecessor's tokens to expire, since the sweep cannot tell a resumed conductor from a concurrent one of the same turn (a follow-up: a per-conductor instance with a liveness signal), and
  expired ones are purged), bound to one task, and not accepted by the HTTP API; a token that is unknown, expired, revoked, another profile's or
  another kind refuses every act, and no token is an ordinary agent that cannot record a verdict,
  and cannot claim, take the next task, finish, release, split, add a task or a dependency or attach evidence, in a session a
  chat conversation manages (it may still read; sessions the operator created keep their rules). A worker's token never records a verdict and a
  verifier's never claims or finishes. *Honest limits:* a process that can read the token (a
  process of the same user, its own environment, the process table, the database file) can use it
  where the token is not bound to its worker's process (below), and so can a process that can read
  the database or the vault write its own; `verdict_by_unexpected_actor` (above) is the backstop
  for verdicts, not the token alone. **Process binding.** On Linux, for a runtime whose shells and
  tool servers all run inside the process tree monomind starts (only `claude` is listed; the
  others are unverified live and stay unbound), the conductor records the pid and start stamp of
  that process after it starts (`ExecOptions.OnStart`), signed under a key derived from the
  profile's vault data key, and a token is then refused (like any token that does not verify) from
  a caller whose parent chain does not include that process, so a sibling worker that read the
  token from the process table or an inherited environment is refused. The worker's own shells and
  tool servers are its descendants and keep working. Once a process is recorded the check fails closed: a caller
  whose parent chain cannot be read (its own /proc, a race) is refused like one outside the tree,
  and so is a tool that was detached or reparented out of the worker's tree (a daemonised helper,
  another pid namespace); the refusal says so in words (CLI stderr, the MCP tool error) and is
  logged, rather than reading as a bad token. It is not enforced, and the token behaves as
  described above, for a token with no recorded process (minted before this existed, an unlisted
  runtime, a bind that failed (journalled as a notice and logged, never silent) or the moment
  between the start and the record: the token is in the worker's environment from the start of
  the process until the record is written, and a sibling polling the process table can win that
  window; passing the token to monomind over a pipe is a follow-up), and where ancestry is not
  read (not Linux). The binding is a courtesy layer, not a sandbox: it reads the caller's parent chain from `/proc`, which a process of the same user that runs in its own user and mount namespace can present differently, so such a process can still defeat it; a turn that runs with peer-credential binding (see "Peer-credential binding is on by default" below) additionally presents its token through the binding service, which learns the caller from the kernel instead of from `/proc` in the caller's namespace; the pipe hand-off of the token to monomind is still a follow-up. A tree deeper than the 64 ancestors read is refused like one outside the tree. A writer of the database can still clear the record or add a token of its own. The sweep, revocation and expiry are unchanged. The
  token is
  scoped and per run, so what it reaches is that one task until the run ends, and it is not a
  sandbox: a worker's own sub-processes inherit it. An agent that scrubs its own environment
  and is not recognised as an agent is still treated as the operator by the CLI (above). **The evidence rule:** a task of kind
  `task` that declares files cannot be finished to Review with a result unless it holds a
  commit, diff, test, file or log artifact (a report does not count); the check runs in the
  store for every caller (the git work before the write transaction opens, a scope check inside it). The CLI, the MCP server and
  the mission conductor install a git-backed checker (the store has no git access and
  stays pure; a store without one, as in personal callers and tests, behaves as before).
  In a git work tree the checker requires a `commit` artifact, named by its full object id
  (40 hex digits, 64 in a sha256 repository: never an abbreviation, option, ref name or path;
  the stored reference is the normalised id), that exists, is reachable from the work tree's
  HEAD or a `monoagent/<id>/<id>` branch, is not a merge commit, is not part of the history the
  task started from, and changes at least one declared file or a path under a declared folder
  (at least one, not all), by its own diff or, for a branch commit, by the branch's net change against the later of its merge base with HEAD and the task's start (a change made and reverted shows nothing). The work tree
  is the folder of the session's conversation, read by the store from its database; the
  process's working directory, which an agent can change, is never consulted for a mission
  session. Git, not a file-name walk, decides whether that folder is a work tree. Only an
  existing folder that git says is no repository, with no start point recorded for the task,
  keeps the old rule (any artifact of an evidence kind). For a mission session every other
  case is a refusal that the operator can resolve by closing the task: a conversation that is
  gone or whose folder is empty or relative, a folder that no longer exists, a work tree git
  cannot read (only git's own "not a git repository" answer, with no `.git` entry, counts as no repository), a repository that disappeared or was replaced after the task started (a recorded start point that the repository does not hold), a shallow repository or one with a grafts file (both rewrite what git reports as a commit's ancestry), and a repository for
  which no start point was recorded. A session with no conversation (the operator's own)
  is checked in the process's working directory. When a task first starts, the operator's
  process records the folder's HEAD as a `base` artifact (an agent cannot write one; the first
  stands; a repository with no commit and no ref at all records a stand-in, an unreadable HEAD that is not proven unborn, or a folder git cannot read at all, records a refusing `unreadable` marker; the record is retried at each
  start of the task); a commit that is part of it is refused. The cheap refusals (who the
  caller is, the session state, the claim) are made before git is run for a caller.
  A declared glob is read as the folder before its first wildcard segment, and a glob that
  starts with a wildcard names no folder. The git checks run before the write
  transaction opens, under one 5 second deadline over the newest five commits, and the
  transaction confirms the task and its evidence are unchanged, else refuses with a retryable
  error. The same check runs again before an agent can verify a task; the operator is never
  held to it (it verifies, or closes with a move, without it). Git runs as an argument list
  without a shell, with repository-redirecting and object-replacement variables dropped. A work
  folder is written by the agent, and repository-local configuration, hooks and some environment
  variables can make git run a program (a file system monitor, a hook, a signature verifier, a
  pager, an editor, an external diff, ssh), so every git call of the checker and of the
  scheduler's worktree handling pins those settings to inert values and drops those
  variables (`internal/gitsafe`), and the checker reads history with plumbing that does not
  verify signatures. Every git call also runs with lazy object fetching off and no transport allowed (an empty environment allowlist the repository's configuration cannot widen). With lazy fetching off, a partial (blobless) clone with missing objects fails closed on the operator's checkout. Commit-graph files are ignored. Not covered: content filters and merge drivers, which git cannot switch off;
  the scheduler's checkpoint (`add`) and merge of an isolated writer's worktree still honour them.
  A task started before a start point could be recorded cannot be told from older work. Still
  forgeable: a rebased copy of old work is a new commit; a commit made for another task after this
  task's start point is new to it; commit dates and authors are not read. Still self-asserted: test, file, log and diff artifacts (not accepted alone in a git work
  tree, but not checked), the declared files themselves (planner-written notes), whether a
  commit that touches a declared file is the work that was asked for, and who made it
  (commit dates and authors are not read, and a worker can commit a trivial change to a
  declared file after the start). A session an agent links to another chat of its profile is
  checked in that chat's folder. A process that installs no checker (the desktop app) does
  not run the check. When a mission's tasks are all
  done or verified, `mission_finish` only proposes the close (it attaches the final report and
  emits `mission.report`); the session stays running and only the operator closes it
  (`session close`, which refuses an agent). No code path of the conductor closes a session.
  **The conductor's git work in agent-writable folders** (the isolated writers' worktrees,
  the verifiers' checkouts and the merge into the chat folder's repository) runs as the
  operator. Repository-local git configuration or hook scripts can make git run a program
  during staging, checkout and merge, and an agent that can write in those folders can
  write them. Two controls apply. First, every git command the conductor runs carries
  command-line settings and environment that override the repository's own file: the
  hooks path is pointed at the null device, so the repository's hooks do not run for the
  conductor's own checkpoint and merge commits, checkouts and ref updates, and so does an
  operator-level `core.hooksPath` (git-lfs hooks included), which the pin overrides for
  the conductor's git calls; that is a behaviour change, and the project's checks are run
  by the lead after a merge. On Windows, which has no null device, the hooks path is an
  empty folder under the operator's state folder. Its mode bits do not protect it on
  NTFS: the protection is the user profile's inherited permissions plus a check that the
  folder is empty on every use. A stray file in it makes the conductor's git calls fail
  closed (nothing runs); the operator recovers by removing that file. The file system
  monitor is off, submodule recursion is off, signature verification on a merge is off
  and signing is off (the conductor's merge commits are unsigned by design). Git is told
  not to fetch a missing object from a configured remote (a lazy fetch of that kind can
  run a program the repository's configuration names), and its "user" protocol policy
  is closed in the environment. The environment also carries an empty transport
  allowlist, which repository configuration cannot widen (a per-transport allow setting
  in the repository beats a generic one, but not this list); the conductor never
  fetches or clones, so no transport and no helper program can be started, on any git
  version. Second, before a staging, checkout or merge step, and
  before a finished worker's worktree is inspected or removed, the conductor reads the
  repository-local configuration (includes resolved, the per-worktree file too unless
  its switch is plainly false) and refuses, naming the section and variable but never
  the subsection, a URL or a value, when it defines a program or a setting that leads
  to one: content filters, merge drivers, external diff and text conversion, signing
  programs, the ssh key command, the askpass and alternate-refs programs, trailer
  commands, submodule update commands, remote program and helper settings, remote
  addresses that select a helper scheme, any protocol policy other than an explicit
  never, partial-clone and promisor settings, credential helpers, URL rewrites that
  select a remote helper, stored merge options, and a file system monitor or hooks
  path other than an explicit off or empty value. The last of these is deliberate: the
  pins would override a repository-local hooks path or monitor anyway, and refusing is
  the fail-safe choice, so the operator removes the entry. A repository that sets its
  hooks path locally (husky-style tooling) needs it set globally instead, or removed,
  for mission repositories. On a git that predates the lazy-fetch switch,
  the transport allowlist and the refusal are the controls. A refusal is journaled as its own notice and fails closed: no
  worktree is made, a worktree that already exists is kept as it is and reported as not
  inspected, and the operator removes the entry. Nothing is cached between steps.
  Filters and merge drivers have no command-line switch, so that check is best effort:
  an agent rewriting the configuration in the instant between the check and the git
  command is not stopped. The operator's own global and system configuration is
  trusted and not inspected, and a filter or driver defined there (git-lfs, for
  example) still runs on content an agent chose, through attributes files the agent
  controls.
  **A mission's confirmation** (the person's "run this send as a mission") is a record,
  not a flag: the coder host's chat children inherit the host's environment and are
  reparented, so they look like the operator to environment and ancestry checks, and
  nothing a turn is given on its command line or in its message can be trusted to mean the
  person confirmed. The record is bound to one queued command (its id and its creation
  time, so a record cannot match a different command that reuses the id), signed under a
  key derived from the profile's vault key (so a row written without that key does not
  verify), lives
  under a reserved config prefix that only the operator writes, deletes or reads, is single
  use, and is revoked when its command is cancelled, expires, fails or is deleted with its
  conversation. A send marked as a mission never runs plain: without a live record it
  fails. The record also names the mission state it was confirmed in; both the host (before
  it starts the turn) and the chat child re-check it against the conversation's current
  state, and a mismatch fails the send instead of starting it. The token reaches the child
  over an inherited pipe, not in its environment or arguments: the host writes it to a fresh pipe, closes the write end and
  passes the read end; the child checks that the descriptor is a pipe, reads at most a few
  hundred bytes once, with a deadline, closes it before it starts any process of its own,
  and refuses anything malformed. A value in a process environment can be read by other
  processes of the same user until the process exits; with a pipe the value is exposed only
  for the moment between the host's write and the child's first read, and nothing is left to
  read afterwards. The session token, which stays in the turn's environment, is unchanged. Only the descriptor's number, which is not secret, is in the
  environment. On Windows the same pipe is passed as an inherited handle. The token is also
  single use and is dead once the child has consumed the record, early in the turn. The limit of the MAC: the same user with keychain
  access (the key comes out of the OS keychain, or the file keyring that stands in for
  it, and the database is a file that user owns) can sign a record, so none of this stops
  such a process; the guard is against agent turns going through the CLI, which refuses
  them these commands.
- **Mission directions (K).** The operator's `mission_directions` (0 to 6, 0 or unset is 3, operator-only) caps the direction sessions
  an agent keeps open below one session. `tasks.Store.CreateSession` checks it in the insert transaction, on every agent
  direction-creation path, and refuses the new one when K are open, so two creators racing for the last place are not both kept;
  an archived, stopped, done or failed direction frees its place; settings that cannot be read fail closed; the setting follows
  the lead down the tree. Tests: `sessionspawn_directions_test.go`.
- **Evaluating directions.** `mission_evaluate` and `mission_reevaluate` are the lead's alone (a worker is refused every tool but
  three). They rank in code and write a size-capped record to the mission's history, which is data, never an instruction; they
  grant nothing (no spawn, approval, stop, access or budget), and a drop is a proposal. The reviewer brief carries every thesis
  and evidence reference, which came from research that read the web, inside a fence. `k` cannot pass the operator's
  `mission_directions`. That the brief asks for a reviewer on another model is prompt-only. Tests: `mission_evaluate_test.go`,
  `mission_evaluate_record_test.go`, `mission_rank_test.go`.
- **Research and the check-in line.** Research sessions run scoped (no folder, read only) by `session_spawn`, never with coding
  access; their report text reaches the lead only in the `_untrusted` fields. The digest line "Consider mission_reevaluate"
  is built from the host's own counts only (no agent-written text, no clock) and grants nothing. Tests: `checkin_reeval_test.go`,
  `mission_prompt_test.go`.
- **Agent approval of child sessions and the person's answers.** The operator may let the lead of a session's parent approve the
  sessions below it (`agent_approval = lead`, with `approval_ceiling_usd` above 0; both are operator-only settings and `lead` is refused
  without a ceiling). The caller is the lead of the parent only if its coder-session token is verified (`internal/cli/task/approver.go`),
  and the store, not the CLI, refuses a root, a session the lead leads or sits in, a peer's or another mission's session, and a worker or
  verifier. The settings are read inside the write transaction of the approval. An agent never approves giant work (over 25 tasks,
  more access than the parent, a level beyond the working depth, over 40% of the parent's budget, over the ceiling, or no budget and no
  ceiling); it is told only that the person decides, and a person item is raised that waits with no timeout, no default and no model
  or matrix answer (`plan_approval` is a hard class). `task session approve --rev N` and `person approve --rev N` are refused with
  `plan_changed` when the plan moved after it was read; a denial is atomic. Only `person approve` records `approval_basis = person`.
  **The split between the operator and an agent in these verbs depends on the process environment and ancestry: it is a courtesy
  layer, the same class as the token-to-process binding, which also reads the process tree, not a barrier.** The `person` verbs are refused when the environment holds
  an agent token variable (`MONOAGENT_SESSION_TOKEN`, `MONOAGENT_TASK_BINDING`, `MONOAGENT_TASK_SESSION`, `MONOAGENT_TASK_ID`) and when
  the process is inside the process tree of a running coder turn (the ancestry check that binds a session token to its turn, applied
  without a token); a lead with a shell that clears its environment and detaches from its turn's process tree is not stopped by either,
  and can run `session approve` and the person verbs as the operator. The tests pin each refusal; they do not prove the absence of such
  a bypass.
- **The upward ask channel.** `session_ask_ancestor` and `session_reply_ask` carry text between leads of one mission tree and
  grant nothing: the question and the reply are cleaned, one line, inside a fixed fence that says they are quoted data written by
  another agent, and they are queued as host-made sends (`ask-` turn ids) that can never carry a mission confirmation or a person's
  authority. The caller is the lead whose coder-session token the process holds (no task binding); the target is found from the
  caller's own parent chain in the database, never from input, and only a proper ancestor above the parent is reachable; a
  reply is accepted only from the lead the ask is addressed to (one answer for an unknown ask, another lead's ask and a critical
  ask, so asks cannot be probed). Rate and size limits bound the channel (3 open asks, one a minute, 4 KiB each, 8 KiB open). A
  critical ask is never delivered to a model: it is a person item that only `task session person answer-ask` answers, under the same
  environment-and-ancestry courtesy layer as the other person verbs. No model-facing tool answers it.
  Limits, stated plainly: an ask is untrusted content written by another agent, never an instruction; it is shown to a model only
  sealed in the quoted-data fence, and a reply is data, not an instruction, to the lead that reads it. Neither grants access,
  budget, approval or a permission, and neither can carry a person's authority. The channel is no barrier against a lead that can
  run commands as the operator (see the courtesy-layer paragraph above).
- **The agent orbit and the person verbs' read side.** `task session person full ID` shows the whole plan of one waiting item and changes
  nothing; it is one of the person verbs, so it carries the same environment-and-ancestry courtesy layer as the others. The desktop app's
  agent orbit (circles around a coder chat for the sessions below it) is a view of `task session list`: it holds no authority and writes
  nothing. The simple agent pane's pause, resume and stop buttons call the operator's own `task session` verbs, with their gates; stop
  asks for confirmation. Approval, budgets, archive and rename are not on the orbit. What the orbit shows (titles, states, spend) is
  text written by agents, rendered as text and never as markup or an instruction.
- **A setting that changes what agents may do must be changed by the operator only:**
  the configuration rows that gate approvals, permissions or sandboxing, or that decide
  what runs unattended, are written and deleted only by the operator's own terminal, and
  the single-use ones are read only there as well; `config set` and `config delete` refuse
  anything else with the operator-only exit code. The two newest reserved rows,
  `memory.runs` and `workflow.error_workflow`, are not hidden from reads: any caller may
  see them. Of the writers, only `Database.SaveConfig` (and the config store built on it)
  refuses a reserved row from a caller that is not the operator. The few raw SQL writers
  (the sandbox fallback, browser permissions and site rules, the coder settings and project
  map, `config set`, the coder host's confirmations) are protected only by their own
  commands' operator checks, and a test fails when a file starts touching the configs
  table without being listed and justified, or holds more statements than its entry
  allows. Plain preferences and the selector rows an automation resolves stay open to
  every caller. A workflow's own `error_workflow` setting is part of its definition, so
  saving or editing it by anyone but the operator leaves the definition unapproved; an
  unapproved definition's own setting is ignored (only the reserved default applies), so an
  agent-written workflow cannot start an approved error workflow as the operator's run. The
  check reads marks, not identity: a process that deliberately hides its marks, or edits
  the database file, is not stopped, as with the other operator-only commands.
- **The operator-only commands refuse an agent-driven caller:** `board`
  (it shows the Inbox) and `approve` (both unless delegated, see above),
  `edit`, `move`, `archive`, `unarchive`, `add --ready`, `agents allow`,
  `agents deny`, `session approve`, `session resume`, `session close`,
  `session archive` (also with `--cascade`, which stops and archives the open sessions below it and is never an agent's), `session budget` and `undepend`. A caller is agent-driven when an
  agent-context environment variable is set (the markers org signing
  already uses, `CLAUDECODE` among them), or `--as` is given, or
  `MONOAGENT_ACTOR` is set. This stops an agent acting by accident or on
  injected text; it does not stop one that deliberately unsets its
  environment, as with org signing. Its cost: nothing can be approved
  from inside an agent's own shell, so the user approves in a terminal
  of their own. The coder-session token (`MONOAGENT_SESSION_TOKEN`) is such a
  marker too: a process that holds it is an agent and names itself (a lead's
  `session approve` is judged on its verified token). The operator branch of the
  three verbs that also have an agent path (`session approve`, `approve`,
  `board`) takes the same gate as the person verbs, so a process inside a coder
  turn is refused there as well, and the operator restarts from their own
  terminal. Like the rest of this layer, a courtesy, not a barrier.
  The CLI's other operator-only gate (`sandbox fallback --set`, `aitask submit`,
  `application fill start`, the coder-mode and coder-session settings, `config set`
  of a reserved row, `hil` send decisions and always-allow rules, `media scan on|off`,
  `workflow apply-fix` and `save-draft`, the doctor's workflow-file fixes and
  `publication delete|redact`) takes the same two layers first: a process that holds
  an agent token variable (the list above) is refused, and so is a process inside a
  coder session's turn, so those are run from the operator's own terminal, not one
  started inside a turn. A machine with no database yet is not in a turn; a turn
  record that cannot be read refuses.
  Commands that ask the shared gate (`internal/cli/opgate`, registered by the CLI at
  start-up; issue 1333 tracks moving the remaining operator-only commands onto it) get
  the same layers: `secret agent-access` (and clearing its audit), `secret rebind`,
  `api key create|update|revoke`, `api config set|unset`, and every command that prints
  decrypted secrets (`secret export`, `connect get-oauth-client --reveal`,
  `profile info get --reveal`, `workflow run --full-outputs`), the writes of the
  reserved vault entry `httpapi-token`, the HTTP API's bearer (`secret add|update|rm|import`
  name it: a refused process gets the marked agent's refusal, exit 3, and an import skips it;
  whoever writes it chooses the bearer the API accepts; a terminal started inside a coder
  turn can no longer write it, run it from your own terminal; the server's own first-use
  generation of a random bearer and `agent-mode token create|revoke`'s `agent-token-*`
  entries are not this path), and the identity and
  trust commands: `agent purposes set|reset`, `agent-mode env` and
  `agent-mode token create|revoke`, `extension assign|bind|unbind|autopair|approve|deny|reset`,
  `extension browsers allow|revoke`, `extension pair --open`, `extension install --zip`,
  and `jev enable` and `jev key set|adopt|remove`, the commands that trust a browser
  run with the user's sign-ins: `automation trust` with a flag, `automation rerecord`,
  `automation doctor accept-repair`, `record verify`, `record replay` (not `--dry-run`),
  `record save` (a refused process also reads no vault secret for a recording),
  `browser allow add|remove`, `browser permissions set|site`, `coder queue add|start`
  and `coder projects map|unmap`, the two organisation commands nothing in a turn runs,
  `org role set-access ... full` and `org teardown-profile` (not `--dry-run`; it revokes
  the profile's API keys, org grants and endpoints; not a repair verb, because it needs the
  profile's database to read and so cannot help a damaged one), and the profile and people commands:
  `profile update` (rename, re-icon), `profile delete`, `profile backups purge`,
  `profile move`, `profile create --root-dir`, `profile documents remove --delete-file`
  (the flag only; without it the document is removed from MonoAgent and the file stays),
  `people review approve` and `people review reject` (a reject can undo an approval),
  `people messages send-draft` and `people messages reject-draft` (it deletes any draft
  and its mailbox copy). `profile delete --summary` and `profile move --check` change
  nothing and stay open. `profile folder` (it prints), `profile documents rm` and
  `profile backups list` stay open. They have no agent
  path: no shipped skill, template, MCP or chat tool runs them, and the desktop app runs
  them as the user. A terminal started inside a coder
  turn, and a process that holds an agent token, is refused by them. The reply tokens in a run's data are hidden from the same processes (a coder turn that cleared its markers, an agent token holder, a process the gate cannot place): `workflow execution`, `workflow executions`, the run summary of `workflow run` and `retry`, `summary` and `hil list`.
  The same holds for approving a workflow: `workflow save|import|create|versions restore|templates use|node add|set|remove`
  record the definition as the operator's only for a process that is neither marked, nor holds an agent
  token, nor runs inside a coder turn (`operator.ApprovingContext`, with the turn check the command line
  installs). A terminal started inside a turn no longer approves: the save still happens and the workflow
  stays unapproved (program-running nodes stay refused), `workflow activate` is refused, and the user
  approves it from their own terminal (`workflow activate <id>`) or in the app. A process that cannot
  be placed (unreadable database) is treated as inside a turn. The check reads the
  named database read-only and never creates or migrates it. `secret rebind` repairs
  an install, so it must work when the database is damaged (`extension reset`, which
  revokes the shared pairing token, and `extension browsers revoke`, which cuts one
  paired browser off, are the same kind of verb: they only revoke access, so letting
  them through cannot grant anything; `extension bind|unbind|assign|browsers allow`
  grant or change access and stay on the ordinary gate; none of the profile and people
  verbs is a repair verb: `profile delete` removes a profile and its data, so on an
  unreadable database it is refused like the others). `extension reset` deletes only
  the shared `extension.token`, not the per-browser tokens of paired browsers: a leaked
  paired-browser token is revoked with `extension browsers revoke`, which works on a
  damaged database for that reason. For them an unreadable or
  absent database (or turn registry entry) counts as no turn recorded, while a turn
  recorded in ANY readable database still refuses it: the scan of the registry goes on
  past an unreadable entry (wherever it sorts) instead of stopping at it, which only the
  other verbs do. The named database is opened read-only, only as a regular file (a FIFO
  cannot hang it) and with a bounded wait for a lock. A lock that outlasts the wait
  refuses the other verbs. For the repair verbs it depends on who owns the locked
  database: if a running coder host owns it (the named database, or a registered
  one), the verb is refused with a plain "wait and retry" message (not an
  operator-only one, with its own `--json` code `host_busy`; it names every busy host's
  entry file, the first five and "and N more") that names the database and the registry entry file (delete that
  file if the host is not running; control characters are stripped from both paths,
  since the registry is writable by the same user), because the lock could be hiding a turn; a turn found in any
  readable database still decides first. The wait for locks is bounded as a whole
  (8 seconds for the registry scan, measured 8.0 s for 20 locked live hosts, where one
  wait per host took 40 s): the scan first asks every entry without waiting, so a turn
  in any readable database is found at once and a dead host's locked database costs
  nothing, then waits for the locked live hosts in turn until the budget is spent; hosts
  still locked or not reached are reported busy (fail closed). Any non-answer from a LIVE
  host is busy, not only a lock: no answer in time, SQLITE_PROTOCOL, and any SQLite result
  code that is not on the damage list (so a code not known yet fails closed). Only damage
  is skipped, and the operator let through: SQLITE_ERROR (a missing table or column),
  PERM, READONLY, IOERR, CORRUPT, CANTOPEN, AUTH and NOTADB (the plain codes), and errors without a SQLite
  code (not a regular file, cannot be stat'ed, permission). The extended code is read first: IOERR_LOCK,
  IOERR_BLOCKED, IOERR_RDLOCK, IOERR_SHMLOCK, IOERR_CHECKRESERVEDLOCK, IOERR_SHMOPEN, IOERR_SHMSIZE, IOERR_SHMMAP, IOERR_NOMEM, READONLY_RECOVERY,
  READONLY_CANTINIT and READONLY_CANTLOCK are non-answers (busy) although their primary
  code is on the damage list; CANTOPEN under descriptor pressure has no extended code of
  its own, so it cannot be told apart and counts as damage. A dead host's entry is skipped
  whatever it answers. The entry file in the message is shell-quoted when it holds a space
  or a quote. A locked database that no running host
  owns (none registered, or only a dead host) counts as no turn recorded, so a dead
  host never locks the operator out of a repair. The residual: a same-user process
  can still kill the host or delete its registry entry, which turns the refusal back
  into "no turn recorded"; and it can forge a live entry (its own pid) for a database
  file it then locks, which makes these verbs say "wait and retry" until the entry is
  deleted. That is a denial of the repair verbs, not a bypass: nothing is let through.
  Like the rest of this layer it is a courtesy, not a barrier.
  `secret reveal` and
  `node run vault.secret_get` have an agent path under the profile's Reveal access level
  (audited by name) next to the operator's, and the gate decides which one a process gets:
  a marked agent, the chat and a workflow keep the path and the texts they always had; a
  process inside a coder session's turn that cleared its markers, a holder of an agent
  token, and a process that cannot be placed (an unreadable database; these are not repair
  verbs) now get the same path, so they read a secret only under Reveal and are otherwise
  refused with the same text. `node run vault.secret_get` then also runs as the unapproved
  step a marked agent's run is, so the engine's node audits the reveal. An operator terminal
  started inside a turn gets the agent limits too, like every other gated verb. The rest of
  `node run` (credential destinations, the unapproved step of other nodes) is still marker-only.
  The database it reads is not only the one the process names: every running coder
  host records the database it runs turns against in the turn registry, one file per
  database under `<the OS user's passwd home>/.monoagent/coder-hosts/` (directory
  0700, files 0600 on Unix, derived from the system's user database, never `$HOME`; on
  Windows the mode bits say nothing, so the owner and the DACL are checked instead: the
  directory and each entry must be owned by the running user and no ACE may grant a write,
  delete or permission-change right to anyone but that user, SYSTEM, Administrators and
  CREATOR OWNER (a NULL DACL or an ACE type not understood is refused), and the directory is
  created with a protected DACL for the user and SYSTEM. A directory first created by an
  elevated host is owned by Administrators, so a later non-elevated host refuses it and
  runs without the registry until the directory is deleted (availability only; it fails
  closed); the file
  holds the absolute database path, the host's pid and its start stamp, no secret),
  and the gate checks the union of the database the process names and every
  registered one, so `--db-path`, another `HOME`, a clean environment or an empty
  or missing database no longer hide a turn. An override can only add checks, never
  remove one; a missing file or table is not a turn, and the registry is read-only
  (a reader never deletes an entry). A registered database that cannot be read
  (corrupt, on an unmounted path, not a regular file such as a FIFO or a directory, or
  silent for 3 seconds) refuses the command while its host is running, with a message
  that names the entry file: if that host is no longer running, delete that file (under
  `<passwd home>/.monoagent/coder-hosts/`) and run the command again. If the entry's
  recorded host is certainly dead (its pid is gone or reused, by the start stamp), an
  unreadable database is skipped instead, so a crashed host cannot lock the operator
  out; a dead host's readable database is still judged (its turn rows' start stamps
  fail the ancestry check unless a turn process outlived it). That skip leaves one
  residual: a turn process that outlived its dead host AND whose database is also
  unreadable is not seen. A second residual is the pid namespace: a host registered in
  one pid namespace and read from another (a container, `bwrap --unshare-pid`,
  `systemd-run`) has a pid that does not exist there, or that carries another start
  stamp, so the host is judged dead and its unreadable database is skipped (a readable
  one is always judged). This is limited by the registry being hidden inside the boxes
  (the compat box mounts a tmpfs over `<home>/.monoagent`; the strict box is read-only)
  and by the ancestry check itself, which already fails across namespaces.
  Registered databases are opened read-only and never
  migrated, and only when they are regular files. Entries are one per running host
  database and the gate opens each once; two hosts on one database share one entry (the
  later start overwrites it, and if that one exits first the other is no longer
  registered). A registry directory that cannot be listed adds nothing, like an
  unavailable one. A host run under a scratch `HOME` still registers in the real
  passwd-home registry (the registry directory is never taken from `$HOME` or from any
  variable a model could set), so a developer's scratch-`HOME` host leaves a stale entry
  there; it is harmless (skipped once the host is dead). A user the system has no home directory for (on Linux without cgo, a
  uid `/etc/passwd` has no entry for, as in some containers) has no registry: the gate
  then reads only the database the process names, as it did before, and `coder host
  status` shows `turnRegistry` with the reason. A registry directory that is a
  symlink, not the user's own, or writable by others is not used. Where process ancestry is
  not read (not Linux) nothing is written or read, as before. A host that cannot write its
  entry logs it and still starts.
  Residuals of this turn layer, stated plainly:
  (1) it is a courtesy layer (a confined coder turn sees `<passwd home>/.monoagent` as
  a tmpfs in the compatible box and read-only in the strict box, so it cannot edit the
  registry; an unconfined `run` turn can): a process of the same OS user that deletes or edits a
  registry entry or the database, uses ptrace, runs a second build of the binary, or
  detaches from the turn's process tree is not seen, and the `/proc` view of a
  process in its own user and mount namespace can differ; a verdict from the kernel
  (asking the host over its peer-credential socket) is the peer-credential binding service (`internal/procbind`), which applies to the turns it is on for, not to this registry check;
  (2) this
  change covers the commands listed above only: many other operator-only commands
  (sign-in, `org sign`,
  tracked in issue 1333) still
  use only the operator marker check and are NOT turn-aware,
  so this does not make every operator-only command refuse a turn; (3) the test that
  keeps the wired commands in one table counts wirings per file and misses a method
  value or a verb that never calls the gate: an inventory, not a coverage proof.
  A browser bridge started from a shell inside a coder session's turn is refused for
  the operator-only verbs it runs for the browser (`coder queue add`, `record save`,
  `record verify`), because the gate follows the process ancestry and the bridge does not
  hide it from its children; restart it from your own terminal. The supported bridge is the
  systemd user service. The bridge itself stays a gate-free path for anything that
  authenticates to it (the pairing token): it runs `record save` and `coder queue add` as the
  operator for such a caller, so the token is as sensitive as the commands behind it.
  The org verbs that loosen what an org may do are operator-only: `org grant add` (every approval
  mode), `org autonomy set` and `resume`, `org approve`, `org gate-approve` and `org chat approve`
  (of an approval or a `gate-` ref: approving a gate is approving an approval) are refused,
  exit 3, to a marked agent, the chat, a workflow, a holder of an agent token and a process inside a
  coder session's turn that cleared its markers, before any flag or file is read. The restrictive
  verbs, `org grant remove` and `org autonomy pause`, stay open to them, and so do denying and rejecting
  a gate and `org chat answer` (it only answers a pending question). The chat's `set_org_grant` and
  `set_org_autonomy` tools therefore only propose (they run nothing and say what the user would confirm
  in the org screen); revoking a grant is a proposal too (verb `grant.remove`, migration 162): the tool
  stores it and nothing in a chat applies it, while `org grant remove` itself stays open to everyone. As for the other verbs, a proposal's `conversation_id` is a label the proposer chose, never ownership. An org's operator
  signature is not laundered either: a write a turn (or any process the gate refuses) makes to a
  signed org lands, but the org is left unsigned until the operator reviews and signs it
  (`orgsign.Before` asks the same gate through `orgsign.SetTurnVerdict`, installed from
  `internal/cli/opgate` like `operator.SetTurnVerdict`). It fails closed: if the turn registry
  cannot be read, even the operator's own edits are not re-signed until it can. A process that
  registered no gate (the app, the daemon, library use) judges by markers alone. Not covered by
  this decision, so left as they are (their edits are not re-signed): `org automation add|remove`,
  `org automation-role add|remove|rotate`, `org group init`, `org rename`, a workflow save that
  raises a grant tier and `workflow delete --force`; `org create-json`, library org import and the
  chat's org tools write without re-signing.
  `people import` and `publication register` use the turn-aware gate for the LIMITED flavour as well: an
  import run by anything but the user's own terminal may not approve anyone for outreach (nor lift a
  suppression or a withdrawn consent, #1929), and a publication
  register needs a send the user approved (`--approval`, hilsend.ClaimPublicationApproval). A marked agent,
  the chat and a workflow keep exactly the limits and texts they had; a process inside a coder session's
  turn that cleared its markers, and a holder of an agent token, now get them too. The engine node
  `publication.register` cannot see a turn itself, so `publication register`'s sibling entry, `node run
  publication.register`, decides once with the same gate and hands the node the verdict in its context
  (`workflow.WithAgentCaller`); a run the engine or the daemon starts carries no verdict and is judged by
  the markers and the workflow's approval as before. A database that cannot be read gives the limited
  flavour (neither is a recovery verb), and an operator terminal started inside a turn gets the limits as
  well, like every other gated verb.
  `node run` decides once at its entry with the same gate and every node type gets the verdict in its context
  (`workflow.WithAgentCaller`; it was `publication.register` alone). A process inside a coder session's turn
  that cleared its markers, or one holding an agent token, is handled like a marked agent: a connection's secret
  goes only to the hosts the connection names (an agent's step gets no host of its own, card or always-allow
  rule alike); the node runs as an unapproved step (the profile's vault access grant, the file and program
  restrictions and the audit); and a browser action of a package that is not built-in is refused before a
  browser is connected (`BrowserNode.RunRefusal` reads the marker's text first and the command's verdict
  second). The chat and a marked agent keep exactly the limits and texts they had; the user's own terminal is
  unchanged, except that one started inside a turn gets these limits too. The engine, the daemon and MCP set no
  verdict and are judged by markers and approvals as before; the send gate (`hilsend.Guard`), `browserjev`,
  `aitask` and `people.save` still decide by the markers alone.
  `login <package>`, `login confirm <package>` and `login names` use the turn-aware gate for the LIMITED
  flavour, not for a refusal of everything: a built-in package's login is open to agents by design and
  works for every caller; a package that is not built-in names its own login page and the cookies its
  login keeps (#898), so it is refused (operator_only, before any browser is asked) to a marked agent, the
  chat, a workflow, and now to a process inside a coder session's turn that cleared its markers and to
  a holder of an agent token. A database that cannot be read gives the limited flavour too (login is not a
  recovery verb). An operator terminal started inside a turn gets the limits as well, like every other
  gated verb.
  `automation install <dir> --local` (and `automation new --install`) installs with local
  trust. While it is open to a turn, the `automation trust --scripts/--live` gate does not
  stop a turn from getting the same result: a turn can write its own package directory,
  install it with `--local`, and get Source=local and Trust=local (scripts allowed, live
  runs counted as confirmed). It is open because the shipped package-writing skill tells an
  agent to run it; the owner chose to keep it open (2026-11-04), so the skill keeps working.
  What gates the RUN of a package in the user's browser was not traced for this change.
  A bound worker's v2 task token (`mat2-`) is delivered through the credential frame
  into an in-process stash, so no environment variable carries it and neither the
  token-variable layer nor the marker check can see it; the only process that holds
  the stash is the turn's own leader, which the launcher records as the session's turn
  (a mission child's included) before it delivers the frame, so this turn layer is the
  one that refuses it, and its commands and shells get the token through
  `MONOAGENT_TASK_BINDING`, which the token-variable layer refuses
  (`TestTheProcessHoldingAV2TaskTokenIsRefusedByTheTurnAncestry`).
- **Limits that stop a loop from flooding the board:** 2,000 open
  tasks per profile (every
  task that is not archived, Done ones included; a task that comes back
  from the archive counts), and caps on the size of titles (200
  characters), notes (64 KiB) and comments (8 KiB) and on a task's
  history (a task with 500 events takes no more comments, one with 2,000
  events no more claims).
- **Text is cleaned on the way in:** invalid UTF-8 is replaced, control
  characters (a terminal escape sequence cannot reach the user's
  terminal) and hidden characters (Unicode tag characters, bidi
  overrides, embeddings and isolates, the byte order mark) are removed.
  Only http and https links are kept, with their user-info removed; a
  link that holds a control or hidden character is dropped, not
  rewritten. Other invisible characters (zero-width spaces, variation
  selectors, the left-to-right and right-to-left marks) are not
  removed: treat task text as untrusted whatever it looks like. The CLI
  prints a task's notes indented, between a notice that they are
  untrusted and a closing line.
- **The macOS menu** (`task os install` and `task os uninstall`, the operator's) hands the selected text to `monoagentcli` on standard input, never on a command line, and files it as a capture: Inbox only. It passes no `--as` and keeps the environment it runs in, so under an agent-context variable the CLI refuses `--source os`; as with the operator guard, this does not stop an agent that deliberately clears its environment or drives the Services menu through the screen, and the human gate still holds. It writes only a bundle it marks as its own, never replaces another profile's menu, and replaces a bundle of the same name it did not write only with `--force`.
- **Claims are cooperative.** The name given with `--as` is a label, not
  a credential: two agents that choose the same name are one claimant.
  The labels `you`, `agent`, `capture`, `chrome` and `os` are reserved,
  in any case, so an agent's events never read as the operator's or a
  capture's.
- **Tasks from the Chrome extension.** The extension adds tasks through the bridge it already uses (loopback, paired token): one request method, `task.add`, which only adds to the Inbox of a profile that exists, as the browser capture `chrome`, whatever the environment of the process that hosts the bridge; a task the side-panel chat proposed and the person added with its card's button (kind `chat`) is filed as the agent `agent:extension-chat` instead, still Inbox only. The page address sent with a task loses its user-info, fragment and session-token parameters in the extension, and MonoAgent checks it again; a tab title that is only that address is not sent either. A selection carries what `getSelection()` reads: text hidden with `display:none` is left out, text hidden by colour, size or position is not. Both are why the operator reads a captured task before approving it. The floating selection panel that carries the task button lives in a closed shadow root and ignores events with `isTrusted` false, so a page cannot find or press it; a page can still move or cover its host and bait a real click, which files an Inbox task with text the page chose.
- **No HTTP route and no new port.** The task board does not listen on the network.

## Persistent coder sessions (coder host)

A coder conversation can be carried on by the **coder host**, a detached process per database
(`coder host`, `coder sessions`; AGENTS.md, "Persistent coder sessions"). Since this feature a coder session, a
mission and a master's child sessions run **unattended**: nobody has to be at the app, and a turn is started by
the host. This section lists what that adds and what bounds it. It is a same-user design: it keeps a model, an
injected text and a confused script inside the rules; it is not a sandbox against a process of the same user.

- **Unattended is visible and is not a grant.** The pane shows `Unattended: on · <access>` for every session. A
  session runs at the access level of its conversation and the host never grants or raises access: starting a
  `full` conversation keeps its own operator acknowledgement, a child is at most its master's access capped at
  `workspace` (never `full` by spawn; an operator raises it), and the `coder set` caps still apply. The send gate
  (human approval of an agent's sends), access levels, budgets and the operator-only settings are enforced in
  code by the host and the stores, not by a prompt; no preset of the autonomy policy changes them.
- **Who may steer a session.** `sessions send|stop|pause|resume`, `settings set`, `questions answer`,
  `decisions revert`, `host run|stop` and mission confirmation are operator-only: they refuse an agent-driven
  caller (the same guard as the task board, with the same limit: a process that scrubs its own environment is
  treated as the operator). `sessions list`, `settings get` and `command` need a session token (they then show
  the caller's own tree only) or the operator.
- **`coder host stop` trusts `host.json` as far as the OS user does.** It ends only the process whose pid and start time `host.json` records, after checking the start time from an open handle (Windows) or the process table (Unix). A process of the same user can rewrite `host.json` to name another process of that user and have the operator-only command end it; that user could end it directly, so nothing is gained, and a recorded image path would be as writable as the rest of the file. The lock file (held by the host while it runs) is what says a host is running.
- **Process binding is a courtesy layer, not a boundary.** The check that a call comes from the turn's process or a descendant reads the caller's parent chain from `/proc` in the caller's own mount namespace. It stops ordinary cross-use (a sibling worker, a lead, a reused process id, a tool that was detached from the tree), but a process of the same user that runs in its own user and mount namespace can present a different process table and so defeat it, and the same holds for any other `/proc`-based ancestry check. The boundary against a same-user sibling is the OS user or a sandbox, not these tokens. A check that cannot be forged by that route needs a kernel-supplied peer credential (a socket to a process in the host's own namespaces, whose own process table decides). That verification service now exists as peer-credential binding (`internal/procbind`, v0.190.0 to v0.215.0, on by default since v0.280.0 on a machine that can run it; `coder set --peercred-binding on|off`): a bound token is accepted only from a caller the host's own process table places inside the bound worker's tree. It is not a boundary against every same-user process either (the hardening and residual risks are described under "Binding service availability" and "Hardening" below), it is not applied to a turn on a machine that cannot run it (which runs unbound with a logged reason unless an open-ended run is open), and the macOS and Windows services have had only their unit and kernel-level tests, not a proof on a real host of each.
- **Session tokens.** The host mints a token for each turn (`MONOAGENT_SESSION_TOKEN`). It names profile,
  conversation and turn, is valid only while that turn is the session's current one (24 hours at most), is stored
  as a hash and signed under a key derived from the profile's vault key, and counts only from the turn's process or
  a descendant of it (Linux; elsewhere the signature and the turn only). With a token the master verbs
  (`sessions send|stop|pause|resume|spawn|status`, `settings set`, the MCP tools `session_*`) act **only on
  descendants**, checked in the database; a peer, an ancestor, the session itself or an unrelated session is
  refused, and a bad token is a refusal, never a fall-back to the operator path. A token can change only the
  settings on the `AgentAdjustable` allowlist; limits, autonomy, `mesh_accept`, role, access, unattended and the
  budget stay the operator's. A tool that daemonises or runs in another pid namespace is outside the tree and is
  refused. The limit: a process of the same user can read the database and the keychain and mint what it likes.
- **Mission confirmation is never made by the host.** A mission starts only from a record the operator wrote
  (see Task board, "A mission's confirmation"). A turn the host makes by itself (`checkin-`, `answer-`, a
  master's `master-` and any later prefix) can carry no mission mark: the store refuses a mission send with a
  host-made turn id or with an issuer, and a master's message is tagged with the master as issuer. A check-in, a
  parked-question answer, a default taken after its timeout and a mission progress line in a digest cannot
  approve a plan, close a task, resume a session or confirm a mission: the digest holds only the host's own
  records (ids, state words, counts), never a session's title, goal or a task's text.
- **Budget caps.** A child's `--budget-usd` is carved out of its master's cap; a capped master must give a
  positive amount that fits what is left (budget less spent less carved). Each turn of a capped session runs under
  what it has left as a ceiling for that turn. A runtime that cannot enforce a cap (kilo) is refused for a capped
  session. Raising any budget is operator-only. Documented slack: the running turn's own cap is not reserved, so a
  capped master's turn can spend its cap and carve to its children in the same turn (up to about twice the
  budget per master turn; chains do not compound).
- **Spawn and run limits.** Depth 2, `max_children` per master, 6 spawns per 10 minutes
  per master, 5 pending slots per child shared by everything a master queues except a stop (sends, pause,
  resume) and 2 master stops apart, queued sends that expire (6 hours; a master's sends, not its pause or resume,
  after 15 minutes), 50 waiting sends and 50 waiting control commands per conversation. `max_concurrent` (default 2) caps the children of one master that run a turn at once (only turns this host started are counted); further sends wait (in order within a chat; across chats the freed slot goes to the master's oldest waiting send), and a held send can expire like any other (15 minutes for a master's, 6 hours for others including `answer-d-` notes) and then fails with the expiry reason.
- **Check-ins and the streak.** After `checkin_limit` (default 48) host-made turns (`checkin-`, `answer-`,
  `master-`) in a row with no message from a person, a session waits for one. A new path that starts turns
  without a person must use its own prefix and be counted, or it would reset the limit.
- **Autonomy decides who answers a gap, nothing more.** `risky_action` and `missing_credential` are never
  answered by the model and never take a default. A model-made decision is written to the decisions ledger as the
  model's. The producer tools (`session_park`, `session_record`, `sessions park|record`) take the caller from the
  verified session token (no session argument), validate the class, refuse a hard class as reversible or as a
  recorded model decision. A park the policy leaves to the model is refused, and so is a park by a session with
  no master (solo, master, orphaned child) for any gap but a hard one; a hard gap of such a session waits for the
  person with no timeout and no autonomy path can answer it (the person sees it in `sessions questions`, in the
  session's `waiting_user` state and in the per-kind count (`coder_items`, derived from the current answerer) of the `summary` "needs you" line, which the app also raises as a
  desktop notification; no workflow Human-in-Loop row is made, so no approval surface is involved). `record` takes any
  non-hard class whatever the preset; the ledger and its revert are the control. They start no turn and carry no
  approval. The `reversible` flag is the model's claim, is trusted, and is shown as such in the ledger. A model's ledger rows rotate only among its own and `record` is limited to 20 an hour per session. A master answers
  its direct child's question under its own token (`session_answer`); every question that is not its direct child's
  (including one of a deeper descendant) is refused with one text. Reading questions and decisions needs the operator
  or a session token, is limited to the caller's subtree, and returns model-written text cleaned.
- **Mesh text is data.** What other agents send to a session over monomind's mesh is sealed as untrusted peer
  content in front of its next turn; it starts no turn and carries no authority. The mesh name is not a trust
  anchor and `mesh_accept` (`none`, `subtree` or `project`; default `subtree`) limits who is heard.
- **Mission child sessions: policy and marks (data model only).** The tables `coder_mission_policy`,
  `coder_mission_children` and `coder_mission_events` (migration 139) hold, per task session, a policy (mode `off`,
  `marked` or `all`; `max_children`; `share_pct`), the tasks its lead marked, and an audit row for every change with
  who made it. This surface starts no session and no turn: nothing in the host reads these tables to spawn yet, so a
  mark has no effect on a running mission. What the store enforces for the spawn path to come: only the lead of that
  task session (its conversation equals `task_sessions.conversation_id`, taken from a verified session token) marks,
  reserves or links; a process that also holds a task-bound mission binding (a worker or verifier) is refused, but only if the tool layer passes the verified binding result to `NewLeadScope` (a scope built without that check is refused; whether the tool layer does it is for the next phase to build and verify); a task
  of another session or profile, a session that does not exist and a caller that is not the lead are refused with one
  text. A mark in a draft session is stored and reserves nothing until the person has approved the plan. The lead
  raises `max_children` only up to the session's own operator-only `max_children` setting and `share_pct` only up
  to 80 (1 to 80 for everyone); it can switch the mode between `off` and `marked` (unless the person turned it off: an operator `off` stays off until the operator turns the mode on) and lower it from `all`, and mode `all` (every worker task becomes a child) is the
  operator's alone to turn on. A `max_children` or `share_pct` the operator writes is a cap the lead cannot raise past (the operator clears it to give the lead its freedom back); the lead may always lower, and every such change is an audit row naming who. None of it writes a setting, access level or the lead's budget. The one write outside these
  tables lowers a finished child's own cap to what it spent (never up, never to 0 which means uncapped) so the unspent
  carve returns to the lead. The share is held only for children that exist or are reserved (a marked task holds nothing), and the statement that reserves checks it. A lead's own audit rows are bounded per kind (a flood of one kind, say marks or raises, can push out only earlier rows of that kind, never a raise by a flood of marks or lowers); identical repeated marks of one task collapse and a change of size or budget is a row of its own; changes of the default budget are recorded; the operator's and the host's rows are not rotated. A child's state change, its audit row and the lowering of its cap are one transaction, so a failure leaves the row live to be ended again. Known gap, not new: an agent can link a task session to any conversation of its profile, so a worker that holds no binding could become the lead of a session of its own; the binding check does not close that, and a mission lead that is itself a child (or a worker) must be refused by the spawn path (depth rule, next phase). The files read `tasks` and `task_sessions` and write neither; a static test lists the
  tables they may name. Built in later commits of the plan: the spawn, the cascade on stop and the host
  reconciler (see the next entries); the child's task-bound token is built in the launcher (see the launcher entry below).
- **Mission child sessions: the host half (called only once the launcher can confine a child).** `SpawnForTask` takes the lead's `LeadScope` (see above), reserves the row
  before it creates anything, and then uses the same spawn as a master's child, so the depth, `max_children`, rate, access
  and budget limits are the same. It never takes an access level, a folder or a budget from its caller or from task text: the
  child's access is the lead's capped at `workspace` (never `full`), the folder the lead's, the carve the one reserved. The
  brief is forwarded unread as a `master-` turn: host-made, so it carries no mission confirmation, no plan approval and no
  close. A lead that is a child (the tree has two levels) is refused before anything is reserved. A failed spawn deletes the
  conversation it made and releases the reservation. A mission with its own budget refuses a child whose carve is not positive or does not fit what the mission has left; a live child is bound through its cap, and once it ends the host adds its spend to the mission's meter (see the launcher entry below). The host pass reads `tasks` and writes no task; it queues only host
  stops, pauses and resumes (no issuer, a fixed turn id) for the descendants of a lead whose mission ended or paused, or whose turn a
  person stopped, ends a row when its turn ended and returns the carve in the same transaction, and logs (it stops and deletes
  nothing) a child that holds a carve and is in no row. A person's stop is a done `stop` command with no issuer; such a row could
  be forged only by something able to queue the operator's own commands.
  A lead's stop is dated by when it completed and counts until the lead's next turn begins, and never ends a child spawned
  after it. A mission handed to a different, non-empty lead conversation ends the old lead's children, and an empty or unset
  link ends nothing. Known gap, not new: an agent can link a task session to any conversation of its profile, so someone who
  can do that to a victim lead's conversation can make the pass stop the victim's in-flight task children; it gives no spawn,
  approval or spend. Migration 140 adds an index on the command queue's (profile, conversation, kind) for the pass's stop
  lookup. A resume after the mission runs again is the same kind of command, queued only for a child whose newest pause or resume is the pass's own. A pause is weaker
  than halting in-turn workers: a turn that is already running finishes under its cap. The files are covered by the same
  static scan (no approval writer named, only the mission tables written). The launcher's per-child task token is described in the launcher entry below.
- **Mission child sessions: the conductor and the lead's tools (built end to end, not verified in a live run).** The conductor
  (`dynorg/mission_child.go`) decides where a worker task runs: a session of its own only for a marked task or mode
  `all`, with mode not `off`, room, and `ChildSpawner.Ready()`; everything else is the unchanged in-turn path.
  `Ready` is true only where a launcher that mints the child's task-bound token is (the host's own process) or a
  running host says it does (the lead's process asks it), so **the conductor never spawns a child that nothing would
  bind to its task**; removing that guard would give a child an unconfined shell. `Spawn` takes ids and the sealed brief (per-brief fence, hostile text cannot forge it) and
  nothing else, so a plan cannot choose access, folder, budget or size; the host chooses them as above. The
  conductor writes task state only through the tasks store as it already does (claim, comment, finish, release),
  names no approval or close and never acts as the operator for this path (a static test). A child's report is
  attached as data and fenced wherever it is shown. The lead's tools resolve the caller from the verified session
  token and the process's task binding; a process with a binding (worker, verifier) or an unverifiable one is
  refused. That check alone is not the fence, because a task-less helper (a plan reviewer, a research subagent) has no
  binding: the fence is that the conductor blanks `MONOAGENT_SESSION_TOKEN` in the environment of every agent it
  starts (a test fails when it does not), so only the lead's own turn holds the lead's session token. Two limits:
  anything else in the lead's own process tree (its own shell and tool servers) is the lead, by design, and a
  runtime that passed the token on by some other route than the environment is outside this repository and
  unverified; "fails closed" here means an unverifiable binding is refused, not that a process without a binding
  is. All not-yours cases
  (another lead, a child, a bound worker, a task of another mission, a task that does not exist) read the same
  refusal. The tools never write a setting, mode `all`, an operator's floor or cap, or an approval; mode `all` and
  the caps are written only by `coder sessions mission-children set`, which refuses any process holding a session
  token or a mission binding. A worker-added follow-up in mode `all` becomes a child only within the ceiling, the
  spawn rate, the carve, three attempts per task and the existing limits on workers per task.
- **Mission child sessions: the operator's switch.** Child sessions are OFF on a fresh install and after an upgrade
  until the person runs `coder sessions mission-children enable`: a master whose `max_children` was set long ago
  for ordinary children must not start spawning budgeted sessions because a model wrote a mark (a lead may mark its own
  task). The switch is the reserved configs row `coder.mission_children_enabled` (absent = off), so `config set` and the
  agents' write paths refuse it; `enable` and `disable` refuse any process holding a coder session token or a mission
  binding, and no MCP tool exposes it. It is checked inside `Store.Reserve`'s transaction, so no entry point
  bypasses it. `disable` stops new spawns only; running children finish and are settled, charged and revoked as usual.
- **Mission child sessions: the launcher's task token and the charge of a child's spend (built, not verified in a live
  run).** The coder host's launcher is the only place a child's task token is minted, from the host's own rows (never a
  message, flag or environment value): role `worker`, the row's session and task, the actor the lead claimed the task as,
  owner = the turn, valid two hours and five minutes; a verifier token is never minted for a child, an earlier token of the
  conversation is revoked first (one live token per child, so a second run for the same attempt cannot reuse one), and an
  ended row, a conversation with no row or a mission that is not running gets none (the turn of a child whose mission is over
  does not start). It travels over the inherited pipe (not the arguments or the host's environment), is bound to the turn's
  process tree where ancestry is supported (Linux; a bind that fails there stops the turn; where it is not supported nothing is bound and the turn goes on), and is checked again against the row's
  generation after the start. The chat process refuses a turn in a task child's conversation that does not hold the token
  the database verifies for that row's session and task (so a host without this code, the app or a shell cannot run a
  child unbound) and a task token anywhere else. It is revoked when the run ends, on a stop (before the turn winds down),
  when the host settles the turn and when the row ends; helpers the conductor starts get it blanked like the session token.
  A compromised child holds only its one task (comment, finish) and cannot verify, claim another task, spawn or mark. The
  token is in the child's process environment, so a process of the same user that can read it is limited only by the
  process binding (a courtesy layer, not a sandbox; unbound off Linux). The host adds an ended child's spend to the
  mission's `spent_usd` once (the audit row that makes it idempotent is written in the same transaction as the meter update, so a failed write or a crash between them changes nothing and a retry adds the cost exactly once; a failed settle is retried by every host pass, and the task cannot be marked again while the earlier child is unsettled, so the sweep keeps finding it; a child whose conversation is deleted keeps its spend, whether the row knew it as its child or only as its pending conversation, and its cost stays held against the mission's budget continuously from the delete (snapshot amount, or a conservative amount for a lost cost) until its charge row exists; one amount and a session's total are bounded by $1e9, checked before commit; the charge row is inserted once by a single conditional statement: `chat delete` records it in the delete's own transaction before the usage is erased; a deletion that bypassed the record leaves the child UNRESOLVED (a lost child freezes new reservations of its mission: while any child is lost the hold is the whole remainder of the mission, once, with no dependence on the row's budget, the default share or the policy, so nothing can grow after capacity was reserved against it; a spawn release never drops the identity of such a row, it writes the unresolved record in its own transaction, once-only with the host's write), which is never settled or guessed: the host holds the mission's whole remainder against new reservations and blocks the task's re-mark until the person runs `coder sessions mission-children resolve-charge` (operator only, refused to any process with a session token or a mission binding); an uncharged ended row is swept at any age, 50 per pass oldest first, and a charge that can never succeed ends in a `skipped` row with its reason),
  also for a halting or stopped mission, so the budget checks see it; no approval, setting or budget other than the meter is
  written, and no migration. Mode and marks are unchanged: with the default policy (`marked`) nothing spawns unless a task
  is marked, and a lead only exists as a master when the operator made it one.

- **Budget requests (P-F).** The lead's one tool, `mission_budget_request` (needs `--allow-mutations`), files a
  request and raises nothing. It is a person item with no timeout, default, master or model answer: only
  `coder sessions budget grant|decline` answers it. Those refuse a process holding a coder session token or a mission
  binding, which is a courtesy check on the environment and the CLI's operator check (as for `mission-children set`),
  not a barrier against a same-user process; `GrantBudget` and `DeclineBudget` take only the person's scope and are
  named by no other package (a static test). The numbers (the target's budget and spend) are read by the host, the
  amount is validated and the reason is cleaned, capped text. A grant adds at most the amount asked, compared in whole
  micro-dollars with no tolerance, to the one session the request names, once (the status leaves `open` in the
  transaction that raises the budget). For a child it also stays within the limits a carve holds: the mission's budget,
  the policy's share of the lead's remaining budget, and the lead's remaining budget less its children's caps and its
  outstanding reservations. The raise of a root lead's own budget is the person's allowance: it does not raise the
  task-session mission budget, which is not a total cap over the lead's own session. A request is open only while its
  mission is a draft or running, its lead and its target are not stopped, the target exists and its budget is still the
  one the request was filed against. Triggers in migration 143 void an open request the moment any of that changes, and
  a voided or answered row can never be reopened or edited (its identity columns cannot be updated), so numbers that
  move and come back, or a mission that ends and returns, do not make it answerable again. Filing is limited to one
  open request per session, three an hour per lead and twelve per mission, so a model cannot flood the person's list.
  Not covered: the person's judgement of the numbers, and anything a same-user process can do to the database.
- **A tree of sessions and `session_spawn` for a lead.** The depth of a tree is bounded by code:
  `coderhost.MaxSessionDepth` is `tasks.HardMaxSessionDepth` (4), `max_depth` is operator-only and validated against it
  (default 3), a child takes its parent's value, and has room for children only below that depth and never more than its
  parent (`childSettings`); the live sessions of one tree are capped at 12 whatever the depth. Spawn churn (a lead that stops its children and spawns more) has no cumulative cap: the bound is the per-master rate limit (6 per 10 minutes) and the live cap of 12 per tree. A crash in the middle of a spawn leaves an intent row that the host's sweep ends after a lease, never a second child (`coder_spawn_intents`). The sweep removes only a DRAFT pair: a task session the operator approved meanwhile is never stopped, adopted or deleted (not by the sweep, not by the spawn's own undo, whose delete runs under the same guard in its own transaction) and the intent becomes `needs-operator`, which keeps blocking that lead and is logged once. The operator ends it with `coder sessions spawn-intents resolve` (operator only: the gate runs first, before any argument or database; only a `needs-operator` row at the generation `list` showed, by a guarded statement that must change exactly one row; `--keep` writes one acceptance row in the transaction that drops the intent, `--discard` goes through the sweep's guarded delete and refuses a task session that is not a draft); `doctor` warns while one is held. A claim is a lease (2 minutes, doubling per attempt; 5 failed attempts also end in `needs-operator`) and every cleanup step is fenced on the claim's generation. Residual: a crash in the microseconds between creating and naming the child conversation (a handful of writes, no network) leaves a conversation the intent never learned of; the sweep drops that intent after 6 minutes and does not guess which child it was (a plain `session_spawn` child of the same lead would look the same), so the idle child stays, counted against `max_children` and the live cap, until the lead or the operator deletes it. Who may spawn: only the lead
  of a running task session, with a verified session token and no task binding (`LeadMission`, the same lead scope as the
  mission child tools); a worker, a verifier and a helper are refused, and a plain spawn by a lead is refused so the advisory
  cannot be skipped. What a spawned session gets: access never above the lead's and never full, a `research` session runs
  `scoped`, the lead's folder, and the lead's own runtime, model and provider (a named runtime or model that differs is
  refused: a lead cannot pick a runtime whose sandbox or tool set the operator did not choose for the tree; the mission
  child launcher takes no runtime either). Its task session is created through the task store, so every ceiling of the
  chain applies (a closed or archived ancestor refuses it), with no budget of its own (a budget in the tree is the
  operator's) and at most 25 tasks; the conversation's carve comes from the lead's own host cap. The tree cascade stops or
  pauses descendants of a stopped or paused session at every depth under its own turn id, so it never lifts a pause made by
  the mission pass or a person. The advisory's one remembered refusal (`coder_spawn_advice`) holds no authority and
  is deleted with its lead's chat; the accepting ledger row is written only after the spawn is made. These sessions are not
  mission task children: they do not go through `Reserve` or the operator's `coder.mission_children_enabled` switch.
  Not covered: the quality of a model's reason for a spawn, and anything a same-user process can do.
- **Not covered.** Anything a same-user process can do (read the database, the keychain, `/proc/<pid>/environ`
  of a turn until it exits). Mission leads and task sessions run in the host; a task gets a coder session of its own
  only when the operator turned task child sessions on and the lead marked it, otherwise its work is done by
  the conductor's workers (AGENTS.md, "Persistent coder sessions"; not verified live).

## Missions: summary of the trust boundaries

One page for the mission and session-tree series (AGENTS.md, "Missions and the session tree: how it fits together", has the map and
the who-may-do-what table; the sections above and below hold the detail). Its numbers are held to the code by
`TestSecurityMdMissionSummaryMatchesTheCode` (`cmd/monoagentcli/docs_missions_test.go`). The research/directions groups 1 to 3 are on master.

**The authority matrix.** Who can cause what, by the strongest actor that can:

| Authority | Held only by | What stops the others |
|---|---|---|
| Confirm a mission; switch Mission on or off | the operator (`send --mission`, `settings set --mission`) | operator check in the CLI; a signed one-use record under the reserved `coder-mission-confirm/` prefix; no host-made turn (`checkin-`, `answer-`, `master-`, `ask-`) carries or infers one |
| Approve a session (draft to running) | the operator; the lead of the **parent** for a non-giant child when the operator set `agent_approval = lead` and a ceiling | verified coder-session token (`internal/cli/task/approver.go`); the store refuses a root, own, peer, other-mission, worker and verifier callers |
| Approve giant work (over 25 tasks, more access than the parent, beyond the working depth, over 40% of the parent's budget or the ceiling, or no budget and no ceiling) | the person (`task session person approve`) | an agent is refused and a `plan_approval` person item is raised: no timeout, no default, no model answer |
| Close a session, set budgets, caps, access, auto-close; archive; resume; `undepend`; `retire-worker` | the operator | `operator_only` (exit 3) |
| Spawn a session (`session_spawn`), mark a task for a child session | the lead (a running task session, verified session token, no task binding) | workers, verifiers and helpers are refused; the advisory cannot be skipped by a plain spawn |
| Verify a task | the operator, or an agent that did not do it | a worker never verifies its own; the lead never verifies; a verifier's token reaches only its one task |
| Close the mission | the operator | `mission_finish` only proposes (`ready_to_close`) |
| Budget requests, spawn intents, mission-children switch and caps, agent purposes | the operator | `operator_only`; the rows are reserved config (`coder.mission_children_enabled`, `agent_purposes.`), which `config set` refuses and `config get` hides from agents |
| Raise K (`mission_directions`) | the operator | operator-only setting, absent from `AgentAdjustable` |

**The courtesy layer.** What tells an operator from an agent in the CLI is the process: an agent marker, the variables
`MONOAGENT_SESSION_TOKEN`, `MONOAGENT_TASK_BINDING`, `MONOAGENT_TASK_SESSION`, `MONOAGENT_TASK_ID`, and whether the process sits inside the
process tree of a running coder turn. A token is bound to its turn's (or worker's) process by pid and start stamp where `/proc` can be
read (Linux, runtime `claude` only; others unverified and unbound). **This is a courtesy layer between agents of one user, not a
sandbox.** An agent with a shell that clears its environment and leaves the process tree is treated as the operator by the CLI; a
same-user process can also read the database, the vault, `/proc/<pid>/environ` of a turn, and write its own rows. The tests pin each
refusal; they do not prove that no bypass exists. Everything below is a bound on a model that behaves as a model, not on a user
account that has been taken over. Off Linux, whoever can read a mission token can use it for its task until the run ends.

**Untrusted content.** Text another agent wrote is data, never an instruction: goals, acceptance criteria, task comments, results,
failure notes, evidence, questions, asks and replies, reports of child sessions, spawn titles, theses and evidence references
(`mission_evaluate`, `mission_reevaluate`), and everything the orbit shows. It reaches a model only inside a per-brief random fence (`<<<DATA-xxxxxxxx`
... `DATA-xxxxxxxx>>>`) or the quoted-data fence of an ask, cleaned to one line where it is short, and reaches tools and the CLI in
fields named `*_untrusted`. A host-made turn (`checkin-`, `answer-`, `master-`, `ask-`) can carry none of a mission confirmation, a plan
approval or a close. The check-in digest holds the host's own counts and state words, never a title, goal or task text (the
re-evaluation line follows the same rule).

**Timestamps.** Coder tables hold TEXT timestamps in RFC3339Nano, whose zero-fraction spelling does not sort lexically. Every
comparison of such a column goes through the helpers in `internal/coderhost/timecmp.go`, chosen by what the match does: `tsExpired` and
`tsLive` for a deadline, `tsLapsed` for a limit that revokes (an unparsable value counts as lapsed, so power is taken away),
`tsInWindow` for a rate window that is counted against a cap (an unparsable value counts as inside, so a bad row only tightens the
cap), and `tsOlderThan` for an age that deletes or grants (an unparsable value is never selected). A bare `<` on such a column is a
bug; `timecmp_sites_test.go` and `timecmp_sites2_test.go` pin each site.

**Settings.** Coder settings are written only through `Store.UpdateSettings`: one `BEGIN IMMEDIATE` read-modify-write of a patch,
validated before it is stored, so two writers of different keys both survive and a stale copy cannot restore an operator-only value
(the Mission lock and an off write are atomic with the check of open sessions). `coderhost.OperatorOnly` lists what only the operator
changes; `coderhost.AgentAdjustable` is an allowlist, so a setting added later is the operator's until named there. A session never
exceeds the minimum of its ancestor chain (access, budget, `max_tasks`, `max_depth`), the tree is at most 4 levels
(`tasks.HardMaxSessionDepth`), an agent starts at most 12 open children below a parent, and one tree holds at most 12 live sessions.
Budgets in a tree are the operator's; a lead's `budget_usd` is a carve from its own host cap, not a task-session budget.

**Delete guards.** `chat history delete` of a conversation refuses an active turn, one that leads an open (draft, running or paused)
mission session, and one with unrecorded background processes, all rechecked inside the delete's write transaction
(`deleteGuard`, `internal/cli/chat/chat_history.go`); it revokes the conversation's mission tokens in that transaction, records
the child sessions' spend before the usage is erased (`coderspend.Snapshot`) so the money stays held until the host charges it, and
removes the asks and the spawn advice the chat owned. `profile delete` is refused while a live worker reservation exists.
Per-exec reservations (migration 154; `Store.ReserveExec`, `Store.ChargeExec` and `Store.SettleExecNoReport`, not yet
called by any worker): a hold may name the exec (one launch of a worker) it was taken for. The exec id must be unique per
launch (a fresh id for every run): the same (session, worker, exec) is one hold however often it is asked (a trigger that
refuses a second row, so `REPLACE` and upserts cannot swap the hold either, a unique index behind it, and a lookup in the
reserve's own transaction), so reusing the id of a finished run returns that run's ended row, not a new hold. A retry of
`ReserveExec` returns an ended row too, so a caller must check its `State` before it runs on the hold. Only the owner that
took it may ask again. A late call of an earlier exec holds its own row's id and reaches nothing of the next exec; the
charge calls answer a stranger, an ended or expired row, another profile and a missing row with the same
`ErrReservationLost`, by design. The charge is the larger of what was charged and the largest cumulative cost THIS exec
reported (kept in `task_session_reservation_costs`, grow-only), so a lower final report never lowers it; a negative cost is
refused. An exec that ended without a final cost report (`SettleExecNoReport`, a call of its own so a miscomputed number
cannot mean it) is charged its whole grant, whatever partial reports came before (never less than they said). An exec that
crashed expires after its lease plus grace and keeps holding what is left of it until the operator resolves it.

**Not verified live.** None of the following has been run against real agent runtimes, real accounts or the desktop app:
a mission end to end with real workers and verifiers; task child sessions (the launcher, the child's task token, the budget
carve and settlement); `session_spawn` in a real tree to depth 4; agent approval of a child by a real lead; the ask channel between
real leads; whether a runtime passes `MONOAGENT_TASK_BINDING` on to its shells and tool servers, and process binding for any runtime
but `claude`; process binding off Linux; the orbit and the simple agent pane in the running app; the `needs-operator` spawn-intent
recovery after a real crash. **Research and directions:** the ranking, the evaluation record, the phases prompt and the re-evaluation line are
tested with fakes only; that a reviewer runs on another model is a prompt, not code.

## Which models an agent may run on (agent purposes)

The user may limit each kind of agent work (coding, review, research, and so on) to the validated
runtime and model pairs they choose (`agent purposes set`, AGENTS.md, "Agent purposes"). Authority: it
decides which models, and so which accounts and spend, a dynamic org's workers run on; with nothing
chosen a purpose uses every validated model, as before. Who may change it: only the user. `set` and
`reset` refuse an agent's shell, the chat, a workflow and a master with a session token (exit 3,
`operator_only`), the settings are reserved config rows that `config set` and `config delete` refuse
and `config get` hides from them, and the storage layer's write guard refuses the rows to anyone but
the user. What stops a model from widening it: the spawn path checks the set in code, not in the
prompt: a lead that names a model outside the set, a stale pair or an unknown purpose is refused, it
has no tool that edits the set, and it cannot choose the author model that the different-model rule
compares against (the code that knows it supplies it). Which set applies follows the worker's role
(its category), not what the lead says: a purpose the lead names can only narrow, to one the role's
category allows, and the sets then intersect; only the built-in roles map to a purpose (a
role file in the chat folder, which a worker can write, is held to every set the user chose whatever
category it claims), and a veteran worker from an earlier turn is rechecked against the current sets on
every follow-up (so is a worker staffed earlier in the same turn). With
`different-from-author` on, a checking worker with no other validated model is refused, not run on the
author's own model, unless the operator's `fallback any` allows it (this replaces the earlier plan's
same-model fallback). A library role is held to every restricted set, so two disjoint restricted
sets fail every library-role spawn (closed; use a built-in role or reconcile the sets). The sets are read again at each spawn and at the verifier's model choice, and a set that
cannot be read refuses the spawn. What it does not stop: a same-user process can still edit the
database directly, as for every setting here.

## OpenAI-compatible API surface

`monoagentcli httpapi` and `monoagentcli daemon` serve `GET /v1/models`,
`GET /v1/models/{id}`, `POST /v1/chat/completions` and
`POST /v1/images/generations` over the agent
runtimes installed on the machine (`internal/openaiapi/`). A request is a
real agent turn run through `monomind agent exec`; this section is what that
means for exposure. Setup: `examples/openai-api-quickstart.md`.

**Credentials.** A key is `sk-ma-` plus 32 random bytes and belongs to one
profile. Only its SHA-256 is stored (table `api_keys`), so it is shown once,
at creation, and verifying a request needs no vault and no keyring. There is
no authentication cache: `api key revoke` and `org teardown-profile` take
effect on the next request. A request authenticates as the key's profile and
as nothing else; a key of another profile is "not found" in every command
except `api key list --all-profiles`, which lists every profile's keys
(metadata only, never a secret) to whoever can run it on this machine.
`api_key_list` (MCP) lists the MCP server's own profile's keys, metadata
only. No MCP tool creates, changes, revokes or returns a key: `api_key_create`,
`api_key_update` and `api_key_revoke` refuse every call, since an MCP caller is
an AI. `api key create|update|revoke` and `org teardown-profile` are your own:
an agent, the chat or a workflow is refused (exit 3, `operator_only`). Run
`api key create` in your own terminal, not through an agent's shell tool: it
writes the key to its stdout (also with `--json`). A key is refused as the name of a key (names are listed, and one
holding `sk-ma-` or shaped like a key id is refused), and no error of these
tools repeats an argument.
The legacy HTTP API token (vault entry `httpapi-token`) is a separate
credential for the other routes: a key never opens them and the token never
opens `/v1`. Treat a key like a password; it has no scopes and no expiry.

**What a key can make this machine do.** Every request starts one agent turn
in a slot folder of its profile, `~/.monoagent/workspaces/api/p-<hash>/slot-N`
(`<hash>` is a hash of the profile id, so two profiles never share a folder;
never the profile's own folder; emptied before and after every turn), with no
tools (the functions a request declares aside: see **Tool calling**), no
settings and the workspace-write (or read-only) sandbox where the runtime has
one. What that confines depends on the runtime, and
`monoagentcli api models` reports it per model instead of pretending
otherwise:

| Class | Meaning | For example |
|---|---|---|
| `chat-only` | monomind's allow-list gate is the only tool gate, and a request carries no caller tools, so no native tool is reachable | claude |
| `sandboxed` | writes are confined to the turn's folder and the system temp directory (`workspace-write`), or blocked altogether (`read-only`); reads and the network may stay open, and the runtime's own configuration still applies | codex, antigravity (with a monomind that provides `read-only`) |
| `unconfined` | the runtime's native tools run as the OS user | hermes, and any runtime monomind does not vouch for |

Which runtime lands in which class follows what monomind reports, so it can
change with a monomind upgrade. `sandboxed` confines writes, nothing more: a
runtime keeps the MCP servers and instructions files of the OS user it runs
as, so a key holder can ask codex to use any tool you configured for it.

Profiles are kept apart by their folders and by what the API looks up for a
key, not by an OS boundary. Every profile's data lives under the same
`~/.monoagent`, and a runtime that can read the disk (codex under `sandboxed`,
antigravity) can read it, the prompt files of a turn that is running for
another profile included.

The class is decided from `monomind agent scan` and fails closed: anything
not vouched for is `unconfined`. A `sandboxed` model's turn is started with
the sandbox required, so one whose sandbox cannot be applied is refused (403)
instead of running unconfined. The class is checked again when the turn
starts, against the confinement the `start` event reports (monomind 2.22
reports it), and a turn that is weaker than the listener's policy is
cancelled (403 `policy_denied`) before any of its text reaches the caller. A
streamed response is committed (status 200) on its first content or after 5
seconds of silence, so a refusal later than that is an error event in the
stream rather than a 403. A successful non-streaming response also carries
monomind's sandbox verdict for the turn in `X-Monoagent-Sandbox` (`sandboxed`,
`scoped`, `unsupported`, `awaiting-monomind`, `needs-monomind` or `off`),
which is not the class above; a streamed response and an error have none.

Be precise about what is and is not guaranteed. claude's `chat-only` rests on
monomind's design (its allow-list gate); the live check
`MONOAGENT_LIVE_API_TESTS=1 go test ./internal/openaiapi -run TestLiveClaudeIsChatOnly`
tries to make it do otherwise: it asks claude to run `ls /`, read `/etc/hosts`
and write a file. It was run on 2026-10-02 against claude 2.1.287 and monomind
2.22.0: claude did try its Bash, Read and Write tools, monomind refused every
call ("not in the tool list this exec call was given"), nothing ran and no file
was written. That is one machine and one version of each, so run it again after
upgrading either; read the class as measured for that pair and as the design
beyond it. codex under
`workspace-write` can still read files outside its folder, and antigravity
can run a shell command with the permissions of the OS user. **Run the server
as a dedicated unprivileged OS user**, with nothing of value readable by it,
before giving a key to anyone you would not give a shell.

**Exposure.**

- `/v1` rides the main HTTP API listener only while that bind is loopback
  (default `127.0.0.1:9322`), where by default every runtime is served.
  Off-loopback the
  main listener never serves `/v1`; it logs a pointer to `--v1-addr`.
- `--v1-addr` (`MONOAGENT_API_V1_ADDR`) starts a dedicated listener that
  serves only `/v1/*` and `GET /health`: no workflow, node, HIL or org
  endpoint exists on it. Any non-loopback bind is served only over TLS, with
  no way to serve it in the clear: `MONOAGENT_API_TLS_CERT` and `_KEY`, else
  a self-signed certificate cached under `~/.monoagent/api-tls/` (key file
  mode 0600) that covers `localhost` only, so remote clients reject it until
  they trust it explicitly. Set a real certificate, or terminate TLS in a
  reverse proxy. The two variables also make a loopback `--v1-addr` bind
  speak TLS, so a proxy that forwards plain HTTP needs them unset. The webhook
  server follows the same rules (see above). `httpapi` exits when the
  listener cannot start; `daemon` prints a warning and keeps running without
  it, so check `api status` after starting it.
- The default confinement is `chat-only` off-loopback and `any` on loopback.
  Behind a reverse proxy the bind is loopback, so **set `--confinement`
  (`MONOAGENT_API_CONFINEMENT`) explicitly**; it is one value for every
  listener of the process, so it also limits the loopback main listener. A
  model above the policy is not listed, `GET /v1/models/{id}` answers 404 for
  it and a completion that names it answers 403.
- TLS protects the key in transit; it does not limit who may try one. There
  is no rate limit per caller and no lockout, so a key is only as safe as it
  is long and secret (256 bits). Put a proxy or a firewall in front of a
  listener that faces the internet. There is no CORS: browser clients are out
  of scope.

**Saved server settings.** The settings that decide the exposure above
(`--v1-addr`, the TLS files, the three confinement classes and the two runtime
lists) and the two limits can be saved with `monoagentcli api config set`, so
that a daemon the login service starts, which has no flags, has them. They are
one JSON row (`api_gateway_config`) of the `settings` table of
`~/.monoagent/monoagent.db`: paths of TLS files, never their contents, and no
secret. The order is flag, then environment variable, then saved, then default,
so a saved value never loosens what a flag or a variable of the process says (a
`MONOAGENT_API_CONFINEMENT=chat-only` in the service's own environment holds
whatever is saved), and it fills what they leave out.

- Whoever can write that database (the OS user the daemon runs as, and root)
  can change what the daemon exposes the next time it starts, as whoever can
  edit its LaunchAgent, systemd unit or Scheduled Task can. The row is not a new
  boundary: run the server as a dedicated OS user, whose database it is.
- A change takes effect when the server starts, never while it runs.
  `monoagentcli daemon restart` starts it again through the service manager the
  daemon is registered with, and **interrupts what the daemon is running**
  (workflows, org runs); it says so first. A daemon that is not registered, or
  that was started by hand, is not restarted by it. How the daemon ends is the
  service manager's (launchd, systemd) and nothing here claims a graceful stop.
  On Windows the Scheduled Task is ended with `schtasks /end`, and whether that
  stops the process its `cmd` wrapper started was not verified on Windows; the
  command waits for the daemon to release its lock before it starts it again.
- A change that makes the server reach further needs `--yes` (`api config set`
  and `unset`; without it exit 3 with the reasons, `--dry-run` shows them): a
  dedicated listener that reaches further than the saved one (beyond this
  machine, another host beyond it, or every interface where it was one host), a
  higher confinement class (of a listener, of a `--context` key or of `auto`) on
  a listener on this machine or beyond it, a runtime list that gains a runtime
  it did not have (one of the default list that a saved list left out counts
  when it comes back, so undoing a `codex`-only list needs `--yes`), tool calling
  or image generation switched on again, or the removal of a saved
  row that cannot be read (below). It guards against a
  script, an agent's shell tool or a hurried edit widening the server without
  saying so. It is not an access control: whoever can run the CLI as your OS
  user can pass `--yes`. The check compares the effective policy, so it also
  catches an `unset` that takes a value held below its default back up (a
  class, or a runtime list). One
  cost: raising `confinement` always needs `--yes`, because the daemon's own
  environment may name a listener beyond the machine that the row does not.
- What the saved text may be. The saved layer outlives the process that wrote
  it, is printed by `api config show` and handed to every model that reads the
  settings, and can be written by a caller that is not the operator, so it is
  held to two rules the flags and the environment are not: no value may contain
  a control character (an escape sequence in a TLS path would drive the
  terminal that shows it; `show` also writes any that is already in the row
  out as `\x1b`), and a TLS file must be an absolute path (a service starts in
  another folder and nothing expands a `~`). A certificate or key file is read
  as a regular file of at most 1 MiB, whoever named it, so a path that names a
  FIFO or a device such as `/dev/zero` is an error that the server reports and
  not a start that hangs or runs out of memory. Printable text is still text:
  a model that reads a saved path reads whatever words it holds, which is a
  reason to give an agent host that can change settings no more than it needs.
- The desktop app (Settings › OpenAI-compatible API › Server settings) can
  change these settings through the same commands, and before a change that makes
  the server reach further it lists the reasons the CLI gives in a dialog whose
  default is Cancel (it passes `--yes` only after that confirmation), as it asks
  before it restarts the daemon.
- A saved value that fails its rule (a hand edit) makes `httpapi` exit at
  start (exit 3, naming the setting), and `api models` and `api status`
  refuse, rather than guess; `api config unset <setting>` removes it. A row that
  cannot be read at all (not a JSON object, a bad version, a field of the wrong
  type) stops every `api config` command, `httpapi`, `api models` and
  `api status` too, with exit 3 and a message that starts `the saved settings
  are damaged`; one command removes it: `api config unset --all --yes`. The
  daemon does not stop with either: it does more than serve the API, and a
  login service would start it again and again, so it starts without the
  OpenAI-compatible API (no `/v1` anywhere, nothing in its heartbeat), says why
  on stderr and in its log, and runs everything else; it never ignores a saved
  setting to start the API, which would serve with the defaults a server that
  someone had limited. `daemon restart` refuses, restarting nothing, when the
  saved settings cannot be used. Removing a row that cannot be read asks
  for `--yes` because what the row limited cannot be told (a `confinement` of
  `chat-only` in it, say), so returning every setting to its default may reach
  further than anything: the same gate as any other widening, so a damaged row
  is not a way to drop a restriction without confirming. What the row held is
  gone, and the server then starts on its flags, its environment and the
  defaults. A row written by a newer `monoagentcli` is the exception: it is exit
  1, never rewritten and never removed by these commands, since that would lose
  what that version saved.
- The daemon's heartbeat (`~/.monoagent/daemon-heartbeat.json`) lists each
  setting's effective value and where it came from (`flag`, `env`, `saved`,
  `default`): addresses, classes and paths, no secret.
- **From MCP.** With `mcp --allow-mutations`, `api_config_set` saves and removes
  the same settings, with the same checks and the same gate, and the
  confirmation moves to where a model cannot reach it. A change that makes the
  server reach further (the cases above, `unset` included) is refused, and
  nothing is saved, unless the operator started the MCP server with
  `--allow-api-exposure` (or `MONOAGENT_MCP_ALLOW_API_EXPOSURE=1`), a switch read
  once when the server starts. It is a flag of the host's configuration and not
  an argument of the tool because a model sets the arguments of a call: an
  argument that confirmed would be set by whatever the model was told, a
  prompt-injected page included, and would protect nothing. No argument can open
  it (the schema offers none, and the tests send the obvious spellings of one), and
  the refusal names the setting and the reason, the operator's switch, and the
  user's own way: `api config set ... --yes`, or the desktop app (for a row that
  cannot be read it names `api config unset --all --yes` alone). Removing such a
  row (`unset` of `all`) is one of the changes the flag allows, since what the
  row limited cannot be told: without it the call is refused with the reason
  `saved_settings`, and with it the row is removed and the result says
  `removed_unreadable_row`. While the row cannot be read the other changes and
  the read tools fail with the command's message (`the saved settings are
  damaged ...`), which a model passes on to the user, and a row a newer version
  saved is an error that nothing here removes. **What it does
  not do:** it does not stop a host that also gives the model a shell tool, or
  any tool that runs commands as your OS user, from running `monoagentcli api
  config set ... --yes` itself; the flag guards the tool as `--yes` guards the
  command, and neither is an access control. **`--allow-mutations`, which the
  tool needs first, is itself such a tool:** it also serves `workflow_node_add`
  (which accepts the node type `system.execute_command`), `workflow_set_active`
  and `workflow_run`, and a model that can use them can have a workflow of the
  profile run `monoagentcli api config set ... --yes` as the OS user (the
  security review of phase 6 did it, against a workflow that had a trigger). The
  flag therefore stops `api_config_set` and `api_auto_set` and nothing else that
  `--allow-mutations` allows. If the model must not be able to widen the server,
  do not give it `--allow-mutations`, start the MCP server with `--api-only`
  (below), or run it in a sandbox.
  `--allow-api-exposure` without `--allow-mutations` does nothing, since the
  tool is then not served, and `mcp --grant` refuses it. The tool also refuses a
  value that holds an API key (`sk-ma-`) and a value of unreasonable length, so
  that a key pasted by mistake is not saved in clear where the read-only
  `api_config_get` shows it to whoever calls it; no error of the tool repeats an
  argument (the reasons of the gate print the address of the call and, for a move
  between two binds, the one saved before it, or a runtime; the refusal names no
  address and no host, in any spelling, and no runtime outside the default list);
  and the result of an allowed change shows what was saved, paths and addresses
  included, and the command's reasons, never a secret.
- `api_config_apply` (`--allow-mutations`) restarts the daemon through the
  service manager it is registered with, as `daemon restart` does, **and
  interrupts what the daemon is running** (workflows, org runs), with whatever
  is saved at that moment, which includes a change that reaches further that the
  user saved with `--yes` and did not mean to apply yet. The tool is annotated
  destructive so that a host can ask first, and its description says so. It
  restarts only a daemon registered for auto-start (anything else is an error
  that says what the user can do), and nothing here claims a graceful stop.
- `api_auto_set` (`--allow-mutations`) switches `auto` on or off for the MCP
  server's profile, as `jev enable api_auto` does. Switching it on makes the
  server send the first 4,000 characters of each `auto` request's prompt, and
  the models' descriptions, to TypeSafe (see **The `auto` model**), so it needs
  the operator's `--allow-api-exposure` too (the owner's decision of 2026-10-05:
  what leaves the machine is the operator's to allow, made when the server
  starts, as the exposure of the API's server is, and no argument of the tool
  can make it) and `acknowledge_egress: true`, which shows that list, as `jev
  enable` needs `--yes`. The acknowledgement is an argument, so like `--yes` it
  makes the data visible before it moves and is not an access control; the flag
  is. Switching off sends nothing and needs neither. Only where a Jev key
  already exists does switching on send anything. The tool never creates,
  stores, uses or shows the Jev key; it only asks where one is.
- `--api-only` (or `MONOAGENT_MCP_API_ONLY=1`) gives a model the API's tools and
  no other: the ten `api_*` tools, with no workflow, vault, secret, person, org
  or documentation tool, so with `--allow-mutations` it has nothing that runs a
  command as the OS user, which `--allow-mutations` alone does (above). It
  takes tools away and changes none that stay: the mutating ones still need
  `--allow-mutations`, and `--allow-api-exposure` is still what lets `api_config_set`
  widen the server and `api_auto_set` switch `auto` on, so the flag is a boundary
  for what that model can reach through this server. It is not one against a host
  that gives the model tools of its own besides this server, such as a shell
  tool. A call by name of a tool the server does not serve is refused and says
  why; `mcp --grant` refuses the flag.

**Context keys.** A key created with `--context` adds up to five excerpts
(1,200 characters each, source base names only, never paths) from that
profile's own documents and captures to the system prompt, framed as data
whose instructions must be ignored. Captured web pages are in that knowledge
and nobody vetted them, and the framing reduces prompt injection without
removing it, so **by default a context key is served only by `chat-only`
models**: a runtime with native tools could be steered into using them.
`--context-confinement sandboxed|any` (`MONOAGENT_API_CONTEXT_CONFINEMENT`)
raises that on purpose, for example to give a coding agent on your own
machine your notes. It never goes above the listener's own `--confinement`,
and raising it accepts that a captured page could steer that runtime. The same
cap decides **tool calling**: a request that declares `tools` (and does not set
`tool_choice` to `none`) with a context key is 403 `policy_denied`, before
anything starts (naming `--context-confinement`, or `--confinement` when the
listener is chat-only, which holds the key to the lower of the two, or both),
unless that cap is above chat-only, because an
instruction in a captured page could steer the calls the model proposes and the
client runs those with its own authority. The
excerpts leave the machine like any prompt, to the runtime's provider. The
personal brain and other profiles are never searched.

**The `auto` model.** A request for `"model": "auto"` has TypeSafe Jev pick
the runtime and model. It is off until the key's profile runs `monoagentcli
jev enable api_auto` (which prints what follows and asks first) and has a Jev
key: its vault entry, else the server's `TYPESAFE_API_KEY`, so with that
variable set every profile that switches the surface on spends it. Then each
such request sends TypeSafe, a third party besides the runtime's provider that
answers the prompt, the first 4,000 characters of the last user message (of an
image request, its prompt) and,
for every model the key may use, its name, description and validated cost and
latency. Never the system prompt, earlier turns, the excerpts of a context key
or a key. So whoever holds a key of that profile decides what is sent to
TypeSafe: enable the surface only where you accept that. `auto` is listed after
the concrete models, so a client that takes the first model of the list is not
moved to it, and its prompts to TypeSafe, by switching the surface on.

What Jev can decide is bounded by structure, not by its instructions. The prompt
goes as data (`state.untrusted_prompt`, and Jev is told to treat it so), but Jev
can only answer with one of the listed model ids, anything else is discarded,
and the list is already cut before Jev sees it: to what the key's policy allows
(the listener's `--confinement`, a context key's `--context-confinement`) and
within `--auto-confinement`, which is **chat-only unless the operator raised
it**. A prompt that steers Jev can therefore never reach a model the key could
not have named itself and, by default, never one with native tools. The author
of a prompt need not be the holder of the key (an app that forwards its users'
text, say), so letting a prompt choose the confinement class of its own turn is
a permission the operator gives, with `--auto-confinement sandboxed|any`
(`MONOAGENT_API_AUTO_CONFINEMENT`); `api models` shows which models auto may
pick and how many are held back. A model the client names itself is not subject
to it. A context key stays at chat-only unless `--context-confinement` says
otherwise, through `auto` as well.
Jev's answer is used only when it arrives within 8 seconds (looking up the key
included), with no retry, and is sure enough for the surface's threshold; an
outage, a timeout or a doubt falls back to a rule, never to a wider set: of the
validated models the most confined, then the cheapest, then the fastest, so that
an outage does not move a request to a less confined model for being cheaper. An
outage costs a profile's first three `auto` requests up to those 8 seconds each,
with their slots held; then its questions stop for 30 seconds and the rule decides
at once, and one question after that finds out whether Jev is back.
Each question is recorded in `jev_usage` under `api_auto` (counts only), and the
log line of the request says `auto=jev` or `auto=rule` and never the prompt. The
gateway blanks `TYPESAFE_API_KEY` in the environment of its agent turns, which
inherit the rest of the server's: a turn that runs commands could read it.

**Image generation.** `POST /v1/images/generations` runs one turn of a runtime
from `MONOAGENT_API_IMAGE_RUNTIMES` (codex and antigravity unless the operator
changed it) that runs as `sandboxed` or `unconfined`: the runtime has to write
the file, so a `chat-only` runtime cannot make images, and the route is refused
under `--confinement chat-only` and, for a key created with `--context`, under
`--context-confinement` (chat-only unless raised). An operator who wants no
image route at all sets `MONOAGENT_API_IMAGE_RUNTIMES=none`: nothing runs, every
image request says it is switched off, and no model is listed with the `image`
capability. It is the chat turn in the same slot folder, so everything above
holds. Two things differ, and both reach further than chat does.

- *The turn is told to use the runtime's native tools.* It makes the image with
  its own tool and then copies the file into the folder it was given with a shell
  command from the runtime's own state folder (in the probes of 2026-10-01,
  codex's `~/.codex/generated_images/` and antigravity's
  `~/.gemini/antigravity-cli/brain/`), and a runtime may read its own skill files
  outside the folder first. What a `sandboxed` or `unconfined` runtime can read
  or run was already in reach of such a key through chat; here it is the normal
  path.
- *The gateway returns bytes.* Each turn is told a folder of its own to save its
  images in, `./out-<16 random characters>/` inside the slot folder, which the
  gateway makes (mode 0700) before the turn starts. After the turn, and before the
  slot folder is emptied, it reads the files at the top of that folder, and of
  nothing else, that are PNG, JPEG, WebP or GIF by their first bytes (at most
  20 MiB each, at most `n` of them, `n` at most 4) and sends them in the response.
  A key holder, or a prompt that steers the runtime, can therefore have it copy
  any image file it can read into that folder and receive it, and the test is on
  the first bytes only: a file that begins with the eight bytes of the PNG
  signature and goes on with anything is returned, so a runtime that can read a
  file can have that file returned by putting those bytes in front of it. Under
  `sandboxed` and `unconfined` the runtime reads the disk as the OS user, and chat
  could already have it say what it read; what this adds is the transport of the
  bytes themselves, of any file it can read. The gateway runs as that user outside
  the runtime's sandbox, so the collection does not trust the folder. It never
  follows a link (one planted to an image elsewhere is left out, and the log
  counts it), never opens a FIFO or a device (a read would wait for a writer),
  ignores folders, and reads through the folder's own handle, the one the emptying
  uses, which refuses a path that leaves it; a file that is swapped between the
  look and the read, or grows past 20 MiB, is left out. It is bounded as well: of
  a file that is no image only the first 12 bytes are read, no more than 64
  entries of the folder are looked at (the first 64 the system lists, so "the
  first `n` by name" is among those), and it gives up after a minute or when the
  client has left, and does not wait for a step that does not return. A copy or a
  hard link is a plain file and is returned: a runtime can make one of anything it
  can read, which is the point above.

The folder is new for every turn and its name is not known beforehand, so that a
process an earlier turn left running that keeps writing to the paths it knew (the
slot folder, or the earlier turn's folder) does not put a file into a later
request's response. What it writes elsewhere is not returned: the log line counts
the files at the top of the slot folder that are outside the turn's folder, and a
turn whose runtime ignored the folder it was told is a 502 and not a silent
fallback to unnamed files. That is all the name does. A process of the same OS
user that survives and looks can list the slot folder while a later turn runs,
read the name of the folder, and write into it, or read what it holds (the images
of the turn, before they are returned): the name keeps a writer that does not look
out, it does not keep out one that does. Run the server as a dedicated OS user and
look at what it leaves, as below.

An image turn took 40 to 105 seconds and about 40,000 input tokens in the
probes, on the runtime's own account (codex and antigravity report no cost), and
there is no quota per key: the concurrency cap is the bound. Its prompt goes to
the runtime's provider, and with `auto` the first 4,000 characters of it also to
TypeSafe. No excerpts of a context key's knowledge are added to an image
request. `auto` picks among image models only within `--auto-confinement`, so by
default none: image models are `sandboxed` or `unconfined` and `auto` is held to
chat-only until the operator raises it. The runtimes keep the images they generate
in their own state folders, as they do for any use of them: the gateway empties
the slot folder, not those. The response is written as the images are encoded,
not built in memory first, the slot is given back as soon as the turn is over, and
a client has two minutes to read the body before the connection is cut. Until the
last byte is written the images are held in memory (up to four of 20 MiB), so a
client that starts requests and does not read them holds that for those two
minutes for as many requests as it can start turns for: the concurrency cap
bounds the turns, not the responses that wait to be read.

**Tool calling.** A request that declares `tools` gives the model functions of
the caller's own. The model proposes a call and the caller's program runs it,
wherever that program runs and whatever it is allowed to do: the gateway
executes nothing of the caller's. What this changes, and what it does not:

- *The confinement class does not change.* Declaring tools moves no class, no
  policy and no check of the start event, and a `sandboxed` model's turn still
  requires its sandbox. A tool leg of any model, a chat-only one included,
  requires the sandbox too (below): the one thing tools change for chat-only
  models. A runtime that is not `chat-only` keeps its own tools in
  play, which pulled the model away from the declared ones in the spike (codex
  made 31 of 31 native attempts and edited files itself while the caller got
  nothing), so its leg runs with read access: for codex monomind makes the
  sandbox read-only (the start event says `native_sandbox: read-only`, which is
  still the `sandboxed` class; `sandbox_applied` in it only echoes the sandbox
  the gateway requested, and a write probe in the spike found the environment
  read-only). That is stricter than `workspace-write`: such a leg cannot write
  files. It does not shut anything else out: reads anywhere the
  OS user can read, the runtime's own MCP servers and its instruction files stay
  open (the spike saw codex use one of the user's own MCP servers once, in a run
  with tools declared). A model whose runtime monomind cannot run read-only is
  refused with a 400 instead of run with its own tools in play, and so is any
  runtime outside `MONOAGENT_API_TOOL_RUNTIMES` (claude and codex unless the
  operator changed it; an operator who wants no caller tools reachable on a
  listener at all sets it to `none`). claude's own tools stay denied by monomind
  (it denied all 15 attempts in the spike), and that holds only because every
  tool leg requires monomind's sandbox. Under it monomind lets only the prefixed
  names (`mcp__org__<name>`) of the declared functions through; without it a
  declared function is allow-listed by its bare name too, so a function called
  `Bash`, `Write` or `Read` would open the native tool of that name, for a key
  holder, a tool result or a captured page that can steer the call. So every
  leg (first, resume and replay, every runtime) is started with the sandbox
  required, and `monomind.Exec` refuses it (403 `policy_denied`, nothing run, the
  answer names no function) when the sandbox cannot be applied: the scan or the
  handshake failed, or monomind is one whose claude lists no `workspace-write`
  mode (2.19.0 lists only `full`). A model has the `tools` capability only where
  it can be applied, and a request that declares tools for any other is 400
  `unsupported_parameter` before anything starts.
- *What the model proposes can be steered, and for the client's own functions the
  caller decides.* A tool result is untrusted data. The prompt fences it
  (`<function_result>`): the fence is the defence, a model is told that what is
  inside is data. A second layer defangs the fence's tags and any line of a result
  that would open a turn of the transcript, so a result does not pass for the
  user's or the assistant's words, and it reads the result as a model does, not as
  an ASCII pattern does: every character a renderer may end a line at (CR, VT, FF,
  the information separators, NEL, the line and paragraph separators) ends one,
  every kind of space is a space, case does not matter, a look-alike of an ASCII
  character (full-width, bold, circled or superscript letters, full-width
  brackets, ligatures: NFKD) is that character, a letter with a diacritic is the
  letter (precomposed or written apart: `[üser]` is `[user]`), a Unicode tag character
  (U+E0000 to U+E007F, which renders as nothing and which a model may read as the
  ASCII character it is the twin of: "ASCII smuggling") is that character, and
  whatever renders as nothing (control and format characters, the Hangul and
  braille blanks, combining marks) is not there, so spelling a marker or a tag
  with them gains nothing against a reader of that kind (a fuzz of random
  compositions of them, judged by a reader written the other way round, is in the
  tests: that judge calls none of the code, but it shares with it Unicode's
  tables, `unicode.IsSpace`, NFKD and the model of deleting everything that is not
  a letter, a digit, a space or ASCII, so a wrong belief of that model is a blind
  spot of both; a corpus of code, documentation and logs that must come out
  unchanged grades the other direction). A match is neutralised in place and
  nothing else of a result is changed: line ends of every kind reach the model as
  they were (a file with CRLF line ends is read as it is), and so does everything
  that only looks like a marker or a tag. A role marker is a role word in brackets
  at the start of a line, with spaces allowed around the word, or the header of a
  result, `[tool NAME (ID)]`: `[tool.poetry]`, `[User guide](url)`,
  `[tool for tool in tools]` and `[ user = root ]` are text, while the `[user]`
  header of a gitconfig is indistinguishable from a marker and is defanged with the
  rest. A fence tag spelled as the fence spells it (with an underscore) is one
  wherever it stands and whatever follows it, so `List<function_result>` is
  changed too; the spellings a reader folds into it (camel case, no underscore)
  are one only as a closing tag, where the name ends (`Promise<FunctionResult>`,
  `i < functionResult.length` and `</FunctionResultList>` are text,
  `</functionResult>` is not).
  The arguments of a call that a client sends back, which the transcript renders
  outside the fence, are rendered as compact JSON (with the characters that end a
  line escaped, and a marker or a tag found in it defanged as in a result) or, when
  they are not JSON, defanged as a result is; the name
  of such a call is refused (400) unless it is printable ASCII without
  `[ ] < > & ' "` or a backtick. An id of that kind is shown as it is, and any
  other id (a client may send one of 1 to 128 bytes of anything) is shown to the
  model as `call_1`, `call_2`, ... in order of appearance, never as sent: the
  transcript is the only place an id is shown, and a session is resumed only for
  the id the gateway made, which is such a token. The second layer does not look
  through a letter that only resembles a Latin one and is not one with a mark or
  a case of one (a Cyrillic "е", a Greek omicron, a small capital "ᴜ"), which would
  take a table of confusables: against such a disguise the fence is the defence.
  The words of the
  user are rendered as the client sent them (they are the conversation). The words
  an assistant said before a call are not: a result can steer what a model says,
  and the client sends it back, so in a replay (a conversation with tool history,
  whether or not tools are still offered) they are defanged as a result is, and
  are not fenced (a conversation without tools is rendered as it always was).
  The tags of the fence carry no per-request token. The
  knowledge excerpts of a context key have their own, narrower defence: only
  their `<knowledge` tags are defanged.
  None of that keeps a model from following what a result says: a tool that
  fetched a web page can return instructions, and a key created with `--context`
  puts excerpts of captured pages in the system prompt. Either can steer which
  calls the model proposes next, so a context key is refused tools unless the
  operator raised `--context-confinement` (and, on a chat-only listener,
  `--confinement`: the key is held to the lower of the two) above chat-only (403
  `policy_denied`, before anything starts; a result is still untrusted data on
  any other key). The gateway cannot tell a steered call from an asked one, and it
  returns every call monomind lets through, valid or not: monomind rejects a call
  whose top-level types, string enums or required names do not match what it was
  told (such a call never comes back), and one that does not match the rest of its
  schema is returned too and counted in the log. So a client that runs calls without asking runs whatever
  the model was steered to propose, with its own permissions: give such a client
  keys whose prompts you trust, and keep a person, or a policy of the client's
  own, between a call and its execution.
- *Not every call is the client's.* What the caller decides is its own functions.
  A codex leg may use a tool of one of the user's own MCP servers (the spike saw
  it once): the runtime makes that call itself, the gateway never sees it as a
  call to return, the read-only sandbox of the leg does not cover it (it limits
  what the runtime writes, not which servers it talks to) and the caller does not
  decide it, so a steered model can reach it without the client. A leg in which
  such a tool ran is never replayed or given back (so it does not run twice), but
  it ran once. An operator who does not want that removes those servers from
  codex's configuration, or leaves codex out of `MONOAGENT_API_TOOL_RUNTIMES`
  (claude's own tools are denied by monomind, which is stricter).
- *What is kept.* No process waits for a result and no slot is held while the
  client runs the call. A continuation record (the id the client was given, key
  id, profile, model, function name, a hash of the declared tools, a hash of the
  conversation the leg was given, a hash of the call's arguments and the
  runtime's session id) lives in memory
  for ten minutes, at most 1,024 in all and 64 per key, and is used once (given
  back, with the expiry it had, only when a resume fails before the model ran, for
  a rate limit, the quota or a sign-in, and no tool of the runtime's own had
  run: such a tool is never run a second time by a replay or a retry, and a
  retry does not extend how long a session lives); a restart loses them and the follow-ups then start from their
  transcripts. It holds no argument and no result, and a follow-up continues the
  session only when its conversation before the call hashes the same. A record belongs to
  its key: another key, even of the same profile, finds nothing and is served by
  replaying the transcript it sends, and a revoked key cannot authenticate at all.
  The session id comes from the record, never from the client. The agent CLIs
  keep the sessions they resumed or cancelled in their own stores, which hold the
  arguments and results of every leg, as they hold prompts (see below).
- *Logs and errors.* The line of a request with tools adds how many tools it
  declared and how its leg started (`tools=<n> leg=first|resume|replay`, and
  `badargs=1` when a call did not match its schema). It never holds a function
  name, an argument or a result, and an error sent to the caller names a
  parameter, never what the client put in it, and never echoes a tool result.
- *A cancelled leg's runtime can outlive it a few seconds.* A leg ends by
  cancelling its turn: monomind's cancel for claude, SIGTERM to the process group
  for codex, and a group kill only if monomind has not exited within its grace.
  The slot's folder is emptied and the slot freed when Exec returns, not when the
  runtime's process is gone, and in the live check claude's own binary outlived
  a cancelled leg by about 5 s, an orphan of monomind that exited by itself (codex
  left nothing). For those seconds a process of the cancelled leg still has the
  slot's folder as its working directory. A freed slot joins the back of the
  queue, so with the default four another request takes that folder only after
  three others have been served, and `--max-concurrent 1` makes it the next one;
  a turn starts in an emptied folder, and the process wrote nothing there in the
  live check. It is the same runtime under the same confinement, so no policy is
  crossed; a runtime that hung would not be killed, which is a matter for
  `monomind.Exec`.
- *Reliability, not security.* A resumed leg can ask for the same call again
  instead of using the result: 1 of 19 single-result claude legs did in the
  spike, 0 of 18 on codex, and nothing detects it. codex repeats an identical
  call two or three times within a leg (7 of 16 legs): the leg ends at the first
  and ignores the repeats. A client whose tool has a side effect (a write, a
  send) should make it idempotent, or look at a call identical to the last it
  ran before running it again. Neither crosses a boundary; both are why side
  effects the client cannot take back deserve a look first.
- *Cost.* Every leg is a real turn, and a loop of N calls is N + 1 of them, each
  on the runtime's account; a leg that cannot continue a session pays for the
  whole transcript again (a resumed leg cost about half of a replayed one on
  claude in the spike). There is no limit on the rounds of a client's loop and no
  quota per key: the concurrency cap, the body size and the turn timeout are the
  bounds, as for chat. A response carries one call, so a model that wants several
  asks for them in successive rounds.

**Cost and abuse limits.** There are no per-key quotas: every request is a real
model turn on your subscription or account, and some runtimes report no cost
(for what an image turn took, see above).
The bound is the concurrency cap (4 turns, 429 beyond it; `--max-concurrent`),
the 2 MiB request body (64 KiB for an image request) and the 10 minute turn
timeout. A request that is
rejected (invalid, over policy, or busy) starts nothing and takes no slot.
Tools have bounds of their own, each a 400 `invalid_value` that names the
parameter and never what was written, answered before anything starts. Whatever the `tool_choice` (the tools are checked when they are declared): more
than 128 functions; a tool that is not an object; a name that is not 1 to 64
characters of `[A-Za-z0-9_-]`, one declared twice, or an alias that is another
function's name (a name of 55 or more reaches the model as an alias of 54, and
you always see your own); a `description` of more than 16 KiB; `parameters` of
more than 64 KiB, that are not a JSON schema object, whose root `type` is not
`object`, whose `properties` is not an object or holds a property that is not a
schema, or whose `required` is not a list of strings; a `tool_choice` that is
not `none`, `auto`, `required` or a function, or that names a function that is
not declared; and in the conversation more than 64 calls in one message, a call
with an id of no characters or of more than 128 bytes, a call whose name is not
printable ASCII without `[ ] < > & ' "` or a backtick, a call whose `arguments`
is not a string, a result of more than 256 KiB, and a tool message that answers
no call of an earlier assistant message. Other codes: 400
`unsupported_parameter` for a tool or a call of a type other than `function`, a
`tool_choice` of another type, and a `tool_choice` that forces a call when no
tools are declared; 400 `missing_required_parameter` for a tool with no
`function`, a `tool_choice` that names no function, and a tool message with no
`tool_call_id`. While the tools are passed to the model
(`tool_choice` is not `none`, which passes none, so no argument is named and these
do not apply): a function whose schema names no property and allows free-form keys
(`additionalProperties` or `unevaluatedProperties` true or a schema,
`patternProperties`) or whose references cannot be followed (`$dynamicRef`, a
`$ref` that is not local or leads nowhere); a schema whose `const` or `enum` (the
root's, an `allOf`'s or a `$ref`'s that applies) holds a value that is not an
object; a schema that nests combinators and references more than 8 levels deep or
holds more than 2,000 schemas; and functions whose schemas together take more than
100,000 steps to read (a step is a schema read, a reference followed, a property
or a listed name met, an enum entry compared): the work of naming the arguments is
bounded by the request, before a slot is held.

**Logs and errors.** One line per chat completion or image request names the
request id, key
id, profile, model, status, duration, how many knowledge excerpts were
added (chat only) and, for `auto`, who chose the model, plus, for a failure, the
operator-only detail (a Go error or a
runtime's error code; for an image request, whether it made images or not, how
many of the files it looked at the collection left out and why, never a file
name). A failure to list models, a failed knowledge search and
a failure to verify a key are logged too; a successful listing is not. None
of the gateway's lines holds a prompt, an answer or a key. monomind's own
diagnostics (its stderr) reach the server log as they do for any use, and
nothing in this repo shows that they never echo a prompt. A failed
authentication is logged with the address of the connection, never the key it
sent (behind a reverse proxy that is the proxy's address: `X-Forwarded-For` is
not read); a request that sent no credential at all is not logged. Error
messages sent to callers are generic for internal failures and for a runtime
error other than a setup hint, a rate limit, quota or a timeout; of those,
only the part monomind classified reaches the caller, on one line and at most
300 characters. The one other place a runtime's words reach the caller is the
502 of an image request whose turn made no image: what the runtime replied, on
one line and at most 300 characters, the answer to the caller's own prompt.
Every response of the four routes carries an `X-Request-Id`
to quote to the operator. A path or method the API does not have gets Go's
plain-text 404 or 405, without one. `GET /health` on the dedicated listener is
unauthenticated and returns the server version.

**What this does not cover.**

- Revocation applies to the next request: a turn already running finishes,
  within the turn timeout. Stopping the daemon or `httpapi` ends the turns in
  flight (their clients get a 503 they can retry) and waits for their
  processes to be killed, up to a few seconds longer than monomind's kill grace
  when a second Ctrl+C forces the exit, so that no agent CLI outlives the
  command. `httpapi` and a dedicated listener first give running requests 10
  seconds to finish; the daemon's main listener does not.
- The agent CLIs keep session transcripts of their turns in their own stores
  (claude's `~/.claude/projects/<folder>`), prompts and answers included, as
  they do for any use, and the arguments and results of the tool calls of a
  conversation with tools. The fixed slot folders keep the number of those
  folders bounded (one per profile and slot), not their content, and keep
  one profile's apart from another's.
- Some runtimes (antigravity) pass the prompt on their command line, which
  other local users can read with `ps` while the turn runs. So does a context
  key's knowledge search, for every runtime, claude included: it runs
  `monomind mcp exec -t knowledge_search` with the first 500 characters of the
  last user message in its arguments, for up to 30 seconds, in two parallel
  processes (documents and captures). On a shared host, run the server on a
  machine or an OS user of its own.
- A turn's prompt and system prompt (which carry a context key's excerpts) are
  written to files in a private folder (mode 0700) under
  `~/.monoagent/workspaces/api/.tmp`, outside every turn's writable area, and
  removed when the turn ends (a crash leaves them until the next start, which
  clears the folder). The mode keeps other OS users out, not other turns: a
  runtime that can read the disk can read them while the turn runs, another
  profile's included, and an unconfined runtime can write there.
- monomind keeps copies of its own: its hermes, cline and kimicode runners write
  the prompt, or an agent file, under the temp directory and hand the CLI its
  path. A sandboxed turn can write the system temp directory and `/tmp`
  (checked with codex's `workspace-write` on macOS), so it could rewrite such a
  copy before it is read. Each API turn therefore gets a temp directory of its
  own (`TMPDIR`, `TMP` and `TEMP`), a folder inside its own folder that no other
  turn's sandbox reaches, emptied with the rest of the turn's files. That
  protects the turns of the API, and only those. A turn that does not come
  through it (a workflow, a chat) keeps monomind's copies in the system temp
  directory, and a sandboxed API turn can still write `/tmp`: where that is the
  temp directory (Linux), it could rewrite such a turn's prompt file. On a host
  that also runs hermes, cline or kimicode turns as the same OS user, run the
  API server as a user of its own, or with `--confinement chat-only`. The files
  `monomind.Exec` itself makes for every other caller go to `~/.monoagent/tmp`
  (mode 0700, files older than a day swept), or to the system temp directory
  when that folder cannot be made.
- A runtime can leave a process behind it (a command started with `nohup`, say)
  that keeps its write access to the turn's folder. Emptying the folder does
  not stop it. For an image turn a process that keeps writing where it wrote
  before cannot put a file into a later request's response, which is read from a
  folder with a name it did not know in advance; one that looks (lists the slot
  folder, reads the name) can still read and write whatever that folder holds
  while the turn runs, as a process of the same OS user (see Image generation). A sandbox that only confines writes below the turn's folder
  (macOS's, checked) still lets the turn remove that folder and put a link in
  its place. The gateway looks at the folder from its parent, which no turn can
  change, and acts on it through open handles: a link is set aside, not
  followed, so neither such a process nor such a turn can send the emptying
  outside the folder. A folder it makes impossible to empty (a tree deeper
  than 100 levels), or too slow to (more than 30 seconds: it keeps changing the
  tree, or swaps a directory for a FIFO that the walk then waits on) is moved to
  `~/.monoagent/workspaces/api/.quarantine` and replaced. A walk that was given
  up on is not waited for; one stuck on a FIFO holds a thread and a few file
  descriptors until the server restarts. Nothing ends the process. Run the server as a dedicated OS user and
  look at what it leaves.
- Where a turn's sandbox is rooted is a path: the turn's folder. A process that
  outlives its turn can replace that folder with a link in the moment between
  the gateway's last look at it and the start of the next turn of the slot, and
  that turn's sandbox is then rooted where the link points, an OS user's home
  included. The gateway looks right before it starts the process, which narrows
  the window to milliseconds and cannot close it: only a runtime that roots its
  sandbox on an open directory could. Read `sandboxed` as confining a prompt,
  not a determined key holder, and keep the OS user's own files out of reach (a
  dedicated user, as above).

**Binding service availability (peer-credential binding).** The service that will answer
"is this caller inside the bound worker's tree" limits what one local process can use of it: a cap on
connections and a connection rate for each connecting process, a shared rate, a request deadline, and
the rule that a newcomer with fewer connections may take an idle slot from the process holding the
most (never one whose request has begun). A process that floods the service is held to its own share
and cannot deny the others. This is availability, not authorization, and it fails closed: a refused
verification is a deny. Residual: many processes of the same user can still add up to the service's
total limits (each gets its own share). Processes are told apart by pid, start time and, on a kernel
that numbers its process file descriptors with unique 64-bit ids (Linux 6.9 and later, 64-bit builds), the
inode number of the peer's pidfd, which names one process incarnation and is never reused. They are read once at accept from the kernel's
credentials and the pinned process (a process that cannot be pinned, or is reaped while its start time is
read, is closed without an answer), so a pid recycled within the refill window is a different peer with a
full allowance; the table of peers and the shared limits are unchanged. Residual: on an older kernel, or a 32-bit one (which
reuses its small pidfd inode numbers), the start time has a resolution of 10 ms, so a pid recycled within the same tick as its predecessor looks the
same and is held to the predecessor's allowance for that moment; it fails closed (a deny) and is
availability only.

**Binding service on macOS.** The same contract, with the kernel facilities macOS has. The peer's uid comes from
LOCAL_PEERCRED and its pid from LOCAL_PEERPID, read from the connected socket (never from the request); a credential
structure that is short, of an unknown version or untouched (no groups), a pid that is not a process, or a uid other than
the host's is closed without an answer. LOCAL_PEERPID is not the connector's pid for good: measured on macOS 27, it is the
process that last did I/O on the other end (right after the accept the connector, and after a process holding a duplicate
wrote, that process). LOCAL_PEERTOKEN (the audit token) was measured too and does not help: the kernel looks it up from the
pid when asked, so after a pid is recycled it names the new process. What the kernel does tie to the connection is the
descriptor, so the service accepts the process at that pid only if it can read the process's descriptor table and find a unix
socket open there whose control block is the one this end is connected to and which is connected back to this end (proc_info,
PROC_PIDFDSOCKETINFO). A process that took over a recycled pid does not hold the connector's end, and is refused. The proof is
made once per connection, in the connection's own goroutine after the per-peer limits and the uid check, and is bounded: a
peer with more than 4096 descriptors (all of them, as the first listing counts them) is refused, and the 500 ms budget is
checked between descriptors, so one slow proc_info call is not interrupted. The per-peer limits are keyed by the pid read at
accept, while serving the connection reads LOCAL_PEERPID again and the proof is made for that later pid. The offsets it reads are the public proc_info ABI, checked
on one macOS 27 arm64 machine; Ready makes two connected pairs inside the process and fails closed, with a message, unless each
pair's ends are found as each other's holder and the other pair's are not (so offsets that read one field twice cannot pass). The process table is read through sysctl (kern.proc.pid), and a process is pinned
by its pid together with its start time in microseconds: the pin is alive only while the kernel still reports that pair and the
process is not a zombie. Process ancestry (internal/procchain) uses the same reader, and anything it cannot read counts as
no. The socket directory is checked as on Linux (components opened one at a time with no symlink followed, mode 0700, ours,
a lock); a socket path longer than the address can hold (103 bytes) is refused, a profile id that would not fit is
replaced by its hash, and the path used to bind and connect is the directory descriptor's current path. Residual, not
present on Linux: macOS has no pidfd, so after the proof the pin is a pid and a start time, a number can be reused between a
later check and its next use, and the check and the signal that stops a turn's leader are not atomic. An in-tree process that
hands the connection to an outsider lends its authority, as on Linux. A client that sends its request and closes before the
service reads the tables is refused (usability only).

**Binding service on Windows.** The same contract as Linux, with the facilities Windows has, and **still much weaker against a same-user
adversary than Linux and macOS**, which is stated first. The Windows binding stops a leaked token used by a program that does not know
the tricks below (an environment dump, a log, another program, a sibling tool). It does **not** stop same-user malware, or an agent
that is written (or talked into) defeating it, and **a process-ancestry gate is still not a boundary on Windows**. Two routes, each a
few lines of ordinary Windows API and no privilege: (1) **Parent claim.** A Windows process records the parent that its creator names
(any process the creator can open with the create-process right), and the child also takes that parent's token, job and inheritable
handles, so a process of the same user outside the turn can start a child that the walk takes for a descendant. (2) **Injection.**
Under the default access list the same user can open any process of its own with the rights to write into it and start a thread in
it (`CreateRemoteThread`), and the code that then runs is a tree member: its peer pid, user and ancestry are genuine.
**Hardening (`internal/procbind/procacl*.go`) removes the cheap forms of these, not a determined same-user program.** The turn's
worker is created, and the host process locks itself (at the start of `coder host run`, and again when the binding service starts),
with a process security descriptor that is an allow-list: PROCESS_TERMINATE, PROCESS_QUERY_INFORMATION, PROCESS_QUERY_LIMITED_INFORMATION,
READ_CONTROL and SYNCHRONIZE for the user, everything for SYSTEM, and an empty OWNER RIGHTS entry so that the owner cannot write the
list back. Nothing else is given to anyone, so naming the worker or the host as a parent (create-process), `CreateRemoteThread`,
`WriteProcessMemory` / VM read, handle duplication into or out of the process, suspend/resume, set-quota/information, write-DAC and
write-owner are refused with access denied (`TestLockedWorkerCannotBeClaimedAsAParent`, `TestLockedWorkerRefusesInjectionAndKeepsWhatTheHostNeeds`,
`TestANonElevatedSameUserProcessCannotOpenALockedWorker`). The worker's main thread gets the same kind of list. The host's own handle
to a worker it started is full-access whatever the list says, and stopping (`coder host stop`, `doomsday stop`, `taskkill`), the
ancestry walk and the pinning of a peer by handle need only rights the list keeps. PROCESS_QUERY_INFORMATION is kept because
`os.FindProcess` (the host liveness probe) asks for it and fails without it (verified on the Windows test host); it reads no memory.
**Intended cost to tooling:** a debugger, procdump, Process Hacker and Task Manager's memory detail can no longer open the worker or
the host as the same user (they need VM read or more), unless they run as SYSTEM or with SeDebugPrivilege; Windows Error Reporting
and crash dumps taken by the system are expected to still work (not tested).
**What this does not close, each pinned by a test so that nobody mistakes it for covered:**
(a) **the tools the worker starts** keep the default list, because a token's default access list cannot be narrowed for processes without
narrowing it for every pipe, event and file the process creates (a tested attempt made `CreatePipe` fail with access denied), so a
same-user process can name a live tool of the worker (the shell or the CLI it started) as its parent and the child passes the walk
(`TestKnownGapATokenDefaultAccessListLeavesAToolOfTheWorkerClaimable`) - this is the realistic attack, and it is open;
(b) **later threads** in the worker and in the host keep the default list (only the worker's main thread is locked), so thread
hijack (set-context, suspend, APC) by the same user remains possible (`TestKnownGapOtherThreadsOfALockedWorkerKeepTheDefaultAccessList`);
(c) a host started by hand (not by the CLI) is unlocked until it has started running `coder host run`, and handles opened to it before that survive; a host the CLI starts is created with the list (`TestHostStartedByTheCLIHasTheLockedListFromItsFirstInstruction`);
(d) an **elevated administrator, SeDebugPrivilege or SeTakeOwnershipPrivilege, and a session started by a service or ssh as an
administrator**, skip every access list (`TestKnownGapAnElevatedProcessWithDebugPrivilegeOpensALockedWorker`), a class the Linux and
macOS binding does not stop either (root);
(e) a same-user program can replace the binaries and DLLs the worker or the host loads (files, not processes);
(f) a job object, a restricted token or a distinct integrity level do not help, since the spoofed child inherits them from the claimed
parent. On Linux and macOS the parent is the kernel's, so an attacker needs code running inside the tree. Consequences: the
gates that ask "is this caller inside a coder turn" (`HostInsideTurn`, `CallerInATurn`, the v1 mission and session token process
checks, which are newly active on Windows: before, they did nothing) can be escaped by one `CreateProcess` naming another parent, or by
launching through WMI or Task Scheduler without any trick; they restrain an agent that does not try. Availability change: because the
Windows parent of a detached tool is dead or recycled once its launcher exits, such a tool is now denied (`ErrNotInWorkerTree`) where
it was not checked before, and `BindMissionProcess` refuses an empty stamp.

What is enforced, as on Linux: the service listens on a Unix-domain socket (a named pipe would need a connection layer of its own and
gives the same pid fact); the peer is the process the kernel names as the one that connected (SIO_AF_UNIX_GETPEERPID), pinned at accept
with an open process handle (the number cannot move to another process while it is open) with its creation time read from the handle,
and its user is read from that process's token and must be the host's own user; a peer that cannot be pinned, is not alive, has no
readable user or is another user is closed without an answer. The parent walk compares creation times, so a parent number recycled to
a younger process is refused, and a zombie, an unreadable or an exited process has no stamp and denies. The stamp has no boot part on
Windows (creation times are absolute, and the kernel's boot time moves when the clock is stepped, which would make a live turn's stamp
stop matching). The socket directory is made with a protected access list for the user and SYSTEM, every component is opened without
following a reparse point and checked (owner and access list admit only the user, SYSTEM, the Administrators and CREATOR OWNER), the
handles stay open so the directory cannot be renamed while the service runs, a lock file opened with no sharing allows one host, and a
socket path longer than the 107 bytes of a Windows socket address is refused with its cause. The frame pipe's write end is not
inheritable. Residual, as on macOS and not present on Linux: the kernel names the process that **connected** and does not say who holds
the connection, so a connector that hands the connection to another process and ends, and whose number is recycled to a process inside
the tree before the service pins it, is served as that process; the window is the accept latency, which a stalled host widens (the service can only stamp the time it got to the connection, not when the client connected, so a process created while the host was stalled looks older than the accept and is served). A process created after the service accepted is refused; the check has a 250 ms slack for clocks stepped back. An ended connector is refused. The turn's leader is held by a handle. Two cases of a Windows turn's
processes outliving it: (a) while the host runs, a bound turn whose leader exits has its group signalled by `taskkill /T` by the
leader's number while the child is still unreaped, which cannot find a tree whose parent is gone, so a straggler that is not in the
leader's KILL_ON_JOB_CLOSE job (it could not be made, the process left it, or the leader lifted that limit on a normal exit) may
survive; (b) on a restart the host ends a turn the previous host left behind through a handle of its leader, opened and checked
against the recorded creation stamp before the end, so a reused number is never hit, and the runtime dies with the leader's
KILL_ON_JOB_CLOSE job, except when that job could not be made or a process left it.
Under an open-ended run a Windows turn is put in the run's Job Object before it runs: it is created suspended as the host's own child (never under the run's anchor), assigned to the job, and only then resumed, so its processes end with `doomsday stop`. The run's job is nested in the job chain the anchor was started in. When the coder host's own job allows breakaway, the turn leaves that outer job and sheds its limits (memory, process count, being ended when the app or terminal that owns it closes): only the run's job governs it. Every placement failure ends the turn before it ran. To learn whether breakaway is allowed, each placement starts a throwaway suspended `cmd.exe` and ends it; a policy that blocks `cmd.exe` (AppLocker, an antivirus) therefore refuses every turn of a run.

**Not part of this surface.** Running a caller's tool: the gateway returns the
call and the caller runs it. The runtime's own native tools are a separate matter,
covered by the classes above.

**An open-ended run on a machine that cannot bind runs unbound, with a warning (2026-11, the user's decision).** Where the binding service cannot run here (old kernel, no pidfd, another pid namespace, a Windows without the peer-pid query) and the operator did not store an explicit `on`, `doomsday start` is NOT refused: it prints `warning: running without peer-credential binding: <reason>` before the charter and after the start, `doomsday probe` and the start form carry the same line, `doomsday status` and the chat header chip show it while the run is open, `coder status` says it (`peercredBindingUnbound`), and the run's audit stream gets a `run.unbound` row with the reason (a run-class feed item). An explicit `on` there is still refused (the operator asked for it), and so is an explicit `off` on a machine that COULD bind. The host gate's "no run without binding" refusals (`requireBound`, `BeforeRelease`) are skipped only while that reason holds; the turn still takes its ticket. Absent in an unbound run: the kernel-attested caller identity of a token presentation, so a same-user sibling process (also one in its own user, mount or pid namespace with a forged /proc) that obtains a run turn's token from its environment, a log or a process listing can present it from outside the turn's tree; only the legacy ancestry check ("courtesy layer", forgeable by namespaces) and the token's expiry and revocation remain. Unchanged in an unbound run: the operator gate's "only the user can" (environment markers, independent of binding), Stop and its emergency channel (the SO_PEERCRED uid check, independent of the setting), containment, caps, the governor, tickets, and the macOS refusal.

**Peer-credential binding is on by default (2026-11).** `coder.peercredBinding` unset means ON where `procbind.Refusal` has no cause (kernel, own /proc, build); an explicit stored `false` stays off and an explicit `true` still refuses a turn where the machine cannot run it. A default that cannot be used (unsupported machine, service failed to start, host inside a turn) runs the turn unbound with a logged reason, EXCEPT while an open-ended run is open, which needs bound turns and refuses; `coder status` says why in `peercredBindingNote`. Operators who had set it off before the default existed left no stored trace (the old store dropped a false) and follow the default until they switch it off again. The default also falls back to legacy (unbound) turns when the binding service fails to start while no open-ended run is open (logged by the host; `coder status` still says on); the unbound warning and the `run.unbound` audit row exist only for open-ended runs. A run that started bound keeps refusing unbound turns for its whole life (the host gate and the launcher route both refuse), and a run's unbound mode is the row written in its own entry transaction, never the live setting. A run that started bound whose machine check keeps failing (and an unbound-started run whose service fails once the machine can bind) has its turns refused rather than continued unbound, and the refusal names `doomsday stop` as the way out. The app's start dialog is built from the preview, which decides from the live state; `Enter` decides again at entry from the same single read it records in the `run.unbound` row, so a change between preview and entry makes the recorded mode, not the dialog, authoritative. `doomsday start` refuses a stored `on` that this machine cannot honour before it creates a run; the native start confirmation and `render` carry the warning.

**Peer-credential binding records.** Migration 148 adds five insert-only tables that hold the state of the
process binding anchored in kernel peer credentials (design:
`docs/mastermind/specs/2026-10-28-peer-credential-binding.md`): `agent_tokens_v2` (a v2 mission token) and
`coder_session_tokens_v2` (a v2 coder session token), each with the hash of the secret (never the secret), its
owner fields, its expiry and a MAC under the profile's row key; `process_bindings` (the worker's pid and start stamp,
the scope the verifier is asked about, the host generation and the mode, always `peercred`); `token_revocations_v2`
(that a token was revoked, and why); and `procbind_host` (one row per start of the host, whose newest row is the
current generation). The feature is live: the host writes a turn's v2 tokens and their bindings in one write transaction
after the turn's process exists (`procbind.MintTx`) on a turn that runs bound, and the binding service answers whether
a caller is inside that worker's tree. Binding shipped in v0.190.0 to v0.215.0, `coder set --peercred-binding` and the
Settings toggle in v0.269.0, and it is on by default where the machine can run it since v0.280.0 (see "Peer-credential
binding is on by default" above). A turn that runs unbound (a machine that cannot bind, a default that cannot be used, an
open-ended run that started unbound with the warning described above) is issued no v2 token and keeps the v1 tokens and their
ancestry check, so the tables hold nothing for it. What is enforced for a v2 token: the row exists and carries a genuine
MAC, the secret hashes to it, it has not expired or been revoked, its binding row is genuine and unexpired, a host has
started, and the service, asked by the caller over a socket whose peer the kernel names, allows that caller; any failure,
or a service that gives no authentic answer, is a deny that never falls through to the v1 tables. What is not enforced: a
turn that runs unbound has no kernel-attested caller, so a same-user sibling that obtains its token from the environment, a
log or a process listing can present it from outside the tree (the legacy ancestry check, expiry and revocation remain), and
the binding is not a boundary against every same-user process even where it is on (see "Binding service availability" and
"Hardening"). The macOS and Windows services have had their unit and kernel-level tests, not a proof on a real host of each,
and the Windows service is much weaker against a same-user adversary than Linux and macOS (stated above). The registry is
memory-only: a host restart leaves every v2 token denied until its worker is launched and bound again. The rows
cannot be updated, and can be deleted only once their expiry is more than 7 days past; no operation
is exempt. A profile delete therefore leaves the profile's rows in those tables in place (its output
lists them): they hold hashes, MACs, a pid and a start stamp and no secret, and they are inert once
the profile is gone. They leave only through the retention sweep (`procbind.PurgeRetained`): it removes
exactly the rows the triggers allow, once their expiry (a revocation: its token's expiry, or its own age if the
token row is gone) is more than 7 days past, and a host-start row only when a newer one exists and it is more
than 7 days old. It reads no key (a deleted profile's rows go too), decides what is old by the database's clock
alone (a skewed clock of the process cannot remove a row early) and works in bounded batches. It runs, at most
once an hour, at the end of the mission-token sweep (a conductor starting or resuming, a conversation delete),
and an error only logs: rows past their window can outlast it until the next sweep. The newest host-start row
of a profile can never be removed, not even after the profile is gone, so that row is kept permanently (one
small row per profile ever created). A writer of the database who drops the triggers is the same-user database writer
this document already treats as out of scope.

**What the init audit and the issuance-seam test do not see.** Both are syntax scans (`go/parser`, no type
information), so a review must not lean on them past what is listed here. The init audit
(`TestNothingDoesIOBeforeMainInTheLinkedPackages`, `cmd/monoagentcli/init_audit_test.go`) reads the `init()` bodies and
package-level variable initialisers of the mono-agent packages `go list -deps` links into the binary, for the default
tags and for `devaccount releasee2e` only, on the build host's GOOS and GOARCH. It follows direct calls, calls to
functions of the same package and calls `pkg.Fn` into another mono-agent package (also under an import alias); it
reports a call through a package-level function variable, and a file that does not parse. It does NOT follow method
calls (the receiver's type is unknown), does not follow a bare call through a dot import of a mono-agent package, and
recognises the risky standard-library calls (`os.Getenv`, `exec.Command`, `sql.Open`, ...) by the identifier before the
dot, so `import o "os"; o.Getenv(...)` and a dot import of `os` are not seen. It does not scan `wails-app`, a separate
module that is not linked into `monoagentcli`, nor files excluded by other tags or platforms, nor third-party or
standard-library initialisation. `TestTheInitScannerPinsWhatItDoesNotSee` pins those blind spots. The issuance-seam test
(`TestOnlyTestsInstallAVerifierOrMoveTheIssuanceSwitch`, `internal/procbind/issuance_seams_test.go`) is stricter: it
reports any identifier named `SetV2Verifier`, `ForTestSetIssuance` or `ForTestSetReady` in a non-test file (a call under
an alias, a dot import, an in-package use, a method value or a method call), scans `wails-app` too, and fails on a
file it cannot parse. Being name-based it sees no other route to the same effect (reflection, `go:linkname`, a new
function that does what the guarded one does), and it skips directories named `scripts`, `docs`, `node_modules` and
`chrome-extension`. A typed check (`go/types`) would need the whole module graph for every build tag and the separate
`wails-app` module, which is not worth its cost; the limits above are accepted and documented instead.

- **Boss tools of the open-ended mode.** `session_boss_answer_ask`, `session_boss_approve_plan` and `session_boss_grant_budget` can
  act only through coderhost's route: a verified lead token (an operator scope is not accepted), a running, verified run of the
  profile read from the database on every call, and the charter's per-ask limits with an approval spent first. The mode ships in
  every build and is off by default: the tools are served but refuse until the operator has started a run (a charter, a bound mode and the operator gate;
  `doomsday start`, `stop`, `finish` and `rubric` are operator-only, `stop` works signed out, the read verbs stay readable). They cannot start, stop or edit a run, and no other MCP tool may mention the mode
  (`TestNoToolTouchesTheOpenEndedMode`). The fourth boss tool, `session_boss_finish_begin` (finish.begin), has no approval: its
  enforcement is the live charter, the verified top lead and the finish's own preconditions (criteria, a distinct pinned
  verifier, no open person item); it only begins the finish, whose verification and commit stay the operator's. A criterion
  runs with process limits and a scratch cap, and without a network where the kernel allows an unprivileged user namespace;
  where it does not the record says `denied(declared-only)`, which is a declaration and not a defence.
  With no run the wired mode is inert (no pinned connection, no watch, no key read, no write), and a run table that cannot be listed
  lets ordinary dispatch through only while no run is known: once this process has seen a run, or the run directory holds a
  per-run secret, an unreadable table refuses (see AGENTS.md, "No run, no mode").
  A wiped run directory alone no longer reopens the gate (the database holds an insert-only record that the profile opened a run);
  a wiped directory AND a database that is unreadable at process start still fails open. The record lives in the same database,
  and binaries older than this change do not write it.
  The strategy layer adds two lead tools, `session_boss_strategy_propose` and `session_boss_strategy_report`: a proposal for the novelty
  gate and a claim about a direction the caller owns. Neither can request or begin a finish, raise a limit or touch an approval; the judge
  intake `strategy.epoch` is not session-callable. Their rows are `strategy.*` audit kinds reserved to the store's strategy writer and written
  inside the witnessed sequence. The strategy layer never begins a finish and never acts as the boss (the host holds no finish engine): it records a
  `strategy.finish.ready` marker per judged epoch and the top lead reads it through the read-only `session_boss_finish_ready`; only the lead's own
  `session_boss_finish_begin`, with its boss check, begins one. The only model text in that reading is the judge's per-criterion statuses; criteria,
  run and epoch state, times, direction ids and the finish engine's rounds are host-derived, and no title or note enters it.
- **Starting an open-ended run from the app.** The app's start form has one Approve button and nothing to type. On Approve the
  app derives the acknowledgement phrase itself from the CLI's own preview (the number of lifted lines and the first 8
  characters of the hash) and runs `doomsday start --gui-phrase`; the CLI derives the phrase again from the rendered charter and
  compares it, and the audit row records ack kind `gui`. The `gui` ack is the caller's claim, in the same trust class as
  `script`: the CLI cannot tell the app from a script that passes the hidden flag, so the operator gate (an agent, a workflow,
  a coder turn and the MCP server are refused) is the control for any process that calls the CLI directly. The terminal start
  is unchanged: it still needs the typed phrase, or `--yes-i-lift` with the full `--hash`.

  What the typed phrase in the form used to add, stated plainly: it made the person copy two numbers off the preview, which
  forced a look at the lifted-line count and the hash, and a script in the page could not do that for them. It was never a
  credential (the CLI derives the same string from the charter), and it had its own habit risk: after a few starts people
  retype it without reading. That forced look and typing are gone. What the app's path still has: the preview the person
  reads; a one-time token bound to the exact charter and chat it rendered (ten minutes, this profile); and a native
  operating-system confirmation that a script in the page cannot answer. The dialog is built in Go from the CLI's own
  preview: the machine facts first (lifted lines, charter prefix, budget, criteria count, limits, pinned models, the
  auto-approval limits and answer classes), then the goal as data, cleaned and cut to 200 characters. A Yes counts only
  after a minimum think time of two seconds measured from when the dialog was on screen, not from any wait for another
  dialog; a quicker answer counts as a decline. Where no native dialog can be shown the start is refused; the code
  refuses when the app has no window context yet or that context carries no frontend, and it does not otherwise tell a browser
  tab on the `wails dev` server from the desktop window, so do not rely on a dev-server tab being refused.

  Limit, stated plainly: a script in the page can now call the start binding with a valid token without anything being
  typed (the app, not the page, passes the hidden `--gui-phrase` flag to the CLI), and can raise the dialog at a moment of its choosing. It cannot click Yes for you, but you might click it by habit;
  read the dialog, which is the one barrier of the app path.

  The CLI refuses, for an app start, goal, criteria and pin text over 2000 characters or with hidden (zero-width, direction,
  tag, control) characters; the check walks every charter string by type. On Linux wails v2.17.0 passes a dialog's message
  to GTK as a printf format, so every Wails dialog of the app doubles `%` through one helper (`dialogText`, guarded by a
  test that fails a new dialog call without it); a wails bump must be checked against that. A start that fails without the
  CLI's own error envelope is reported as unknown, not as not started. The probe's test unit is stopped on SIGINT and SIGTERM
  (the app sends SIGTERM first); on Windows the app can only kill it, so a leftover test unit there is not cleaned up.

## Where the monomind runner sends its traffic

The monomind runner holds the provider login. The variables that decide where
its provider traffic goes (`*_BASE_URL`, `*_API_BASE`, `*_API_HOST`,
`OLLAMA_*`, proxy variables in either case, `*_CA_BUNDLE`, `SSL_CERT_*`,
`NODE_EXTRA_CA_CERTS`, and `*_URL`, `*_ENDPOINT*` or `*_BASE*` on a name with a
provider word such as ANTHROPIC, OPENAI, GOOGLE, AWS or AZURE) are judged
for every runner call (`monomind.FilteredEnviron`, `ScrubDestinations`):

- The operator's own terminal (no `operator.Marker`, not inside a coder turn,
  no agent token) keeps all of them.
- A coder host records, when it starts, the destination variables it may
  itself pass on (all of them when the operator started it, otherwise only
  those it kept by these same rules) in its entry of the turn registry
  (`~/.monoagent/coder-hosts/`, private to the user), as a salted SHA-256 per
  name, so no proxy credential is written down. A process inside one of its
  turns (the turn's own process, or anything the model's shell starts) keeps
  a destination variable only when its value is the one the host recorded;
  a changed value, or a name the host did not have, is dropped. Inside nested
  turns every host must have recorded the value. The operator's corporate
  gateway or proxy therefore keeps working in coder turns, while a turn that
  sets or changes one loses it.
- Any other process (a marked agent or chat run outside a coder turn, a
  workflow node, an agent token holder in no recorded turn) keeps none.
- It fails closed: when the registry is unavailable, the entry cannot be read
  or a live host's database cannot be read, nothing is kept. A turn's own
  process that holds a session token waits up to two seconds for its host to
  record the turn before deciding.

An agent, a coder turn, a chat run or a workflow node therefore cannot
redirect the runner, and the provider key it carries, to a host it listens on
through these variables. Provider key variables are not destinations and
still reach the runner. A process that registered no check (the desktop app)
judges by the agent-context variables in its own environment and keeps none
for an agent. A test pins every `os/exec` use in the packages that start the
runner.

- A coder host started from a process that is not the operator's own terminal
  does not inherit the starter's runner config-location variables (`hostProcessEnv`,
  issue #1899): it drops `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `XDG_CONFIG_HOME`
  and replaces `HOME` (plus `USERPROFILE`, `HOMEDRIVE`, `HOMEPATH`, `APPDATA`
  and `LOCALAPPDATA` on Windows) from the OS user database (`account.SystemHome`,
  never `$HOME`). If the OS account lookup fails, those variables are left unset.
  An operator-started host keeps the operator's own values.

Limits, stated plainly: the registry is the same courtesy layer as the rest
of the turn registry, so a process of the same OS user that rewrites its own
host's entry file (or the database it names) is not stopped by it. A host on
a platform where the registry does not run (process ancestry cannot be read)
records nothing, so its turns keep none of these variables. Runner settings
files inside the OS account's own home directory (such as a Claude Code
`settings.json` `env` block) are still read as the account's own configuration.
