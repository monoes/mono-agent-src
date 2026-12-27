# MCP server — mono-agent

Moved unchanged from `AGENTS.md` to keep the top-level agent entry point compact.

## MCP server

```bash
monoagentcli mcp                     # stdio JSON-RPC MCP server, read-only tools only
monoagentcli mcp --allow-mutations   # also serve mutating tools
monoagentcli mcp --allow-mutations --allow-api-exposure   # also let api_config_set widen what the API's server exposes, and api_auto_set switch the auto model on
monoagentcli mcp --api-only --allow-mutations --allow-api-exposure   # the same, serving the OpenAI-compatible API's tools (api_*) and no other
monoagentcli mcp --tasks-only --allow-mutations   # the user's task board's tools (task_*) and no other
monoagentcli mcp --allow-mutations --workflow-tools   # also each active workflow, of every profile, as a tool wf_<slug>
monoagentcli mcp --allow-mutations --workflow-tools="Daily digest,wf-123"   # only those workflows (id or name)
monoagentcli mcp --grant <id>   # grant mode: the one server that is bound to a profile
```

**One server serves every profile, and holds none.** `mcp` is a machine-wide
command: it takes no `--profile` (except with `--grant`, which needs
one) and falls back to no `default`. Every tool that acts on a profile takes a **required** string
argument `profile`, the profile's id or name, on each call, and resolves it
per call as the CLI's `--profile` does (an id, else a name without regard to
case). A call with no `profile`, an unknown one, or a name that two profiles
share is an `invalid_input` error that names the argument and lists the
profiles (`Work (a1), Home (b2)`); the server never picks one. What a call of
profile A asks for in profile B (a workflow, execution, person, secret, task,
HIL item, publication) is not found. Only the **global** tools take no profile,
because they read and write no profile data: `node_list`, `node_schema`, `docs`,
`workflow_template_list`, `workflow_template_show`, `template_list` (message
templates are machine-wide), `api_config_get`, `api_config_set` and
`api_config_apply`. `api_status`, `api_models_list`, `api_key_*` and
`api_auto_set` are scoped: they read the profile's key count and auto-model
state. The requirement is added to a tool's input schema by `scoped()` in
`internal/mcp/profile_arg.go`, which every tool list passes through, so a new
tool is scoped unless it sets `global: true`.

Register it with any MCP client (stdio transport). Prefer MCP when the
host supports it; the CLI covers the same surface. `doctor fix
integrations.mcp_monoagent.register` (or `setup --mcp`) registers it as
`monoagent` running `monoagentcli mcp --allow-mutations` with every installed
runtime: Claude Code (`claude mcp add --scope user`), Codex (`codex mcp add`),
Gemini CLI (`mcpServers` in `~/.gemini/settings.json`) and opencode (`mcp` in
`~/.config/opencode/opencode.json`; both JSON edits keep a `.bak`). A
registration without `--allow-mutations` is reported as outdated and the fix
replaces it. Tools carry
`readOnly`/`destructive` annotations where applicable, so hosts can gate
dangerous calls.

**Read-only, always exposed:**

- `workflow_list`, `workflow_get`, `workflow_validate` (the report of
  `workflow validate --json`, with `issues[]`), `workflow_status` (`node`,
  `failed_only`, `no_items`, `wait_seconds`), `workflow_output` (one item
  whole, a page at a time; it arms the injection gate)
- `workflow_search` (templates and saved workflows by id, name, description or
  node type), `workflow_inputs` (the trigger fields a workflow reads, with an
  input skeleton for `workflow_run`), `workflow_executions` (recent runs of one
  workflow or all), `workflow_template_list`, `workflow_template_show` (bundled
  workflow templates; `template_list` below is message templates)
- `connection_list`, `connection_for_node` (the profile's connections, no
  credentials; `connection_test` and `connection_resources` use one at its
  service and need mutations allowed)
- `doctor` (this binary's `doctor --json`; never applies a fix)
- `node_list` (optional `category` filter — see the tool's own
  description for values — and `search`, words found in the type or title),
  `node_schema`
- `hil_list` (pending items; a send's item adds `kind` and who it goes to),
  `hil_get` (one item in any state), `hil_sends` (send items by `state` or
  `prepared_by`, newest first): what became of a send, without deciding it.
  Reading items (and a session task's artifacts in `task_get`) counts as
  untrusted content for the session
- `vault_item_list`, `vault_item_get_path`, `profile_document_search` (`limit`,
  `tags`, `source`; each passage names its document id), `document_list`,
  `document_get` (text in sections; a capture's parts), `memory_search` (the
  knowledge graph). Reading documents or the graph counts as untrusted content
  for the session; reply tokens and secrets are hidden
- `secret_list` (metadata only — no tool returns a secret; `api_key_create`,
  `api_key_update` and `api_key_revoke` change no key, below).
  Printing a decrypted secret is the operator's only
  (`internal/cli/revealgate`; otherwise exit 3, code `operator_only`):
  `secret reveal`, `secret export`, `connect get-oauth-client --reveal`,
  `profile info get --reveal`, `node run vault.secret_get` and `workflow run
  --full-outputs`. So are `api key create|update|revoke` and `org
  teardown-profile` (`--dry-run` stays open), which mint, widen or revoke a
  key, and `api config set|unset` (not `--dry-run`), `jev enable`, `jev
  key set|remove|adopt` and `jev provider add|remove|use`, which widen what the API server reaches or where
  the profile's data goes. The decrypted-secret commands except `secret reveal` and
  `node run vault.secret_get`, `secret agent-access`, `secret rebind`, `api key
  create|update|revoke`, `api config set|unset`, `agent purposes set|reset`,
  `agent-mode env|token create|token revoke`, `extension assign|bind|unbind|autopair|approve|deny|reset|
  browsers allow|browsers revoke|pair --open|install --zip`, `jev enable|key set|adopt|remove|provider add|provider remove|provider use`,
  `automation trust` with a flag, `automation rerecord`, `automation doctor accept-repair`,
  `record verify|replay|save` (`replay --dry-run` stays open), `browser allow add|remove`,
  `browser permissions set|site`, `coder queue add|start`, `coder projects map|unmap`,
  `profile update|delete|move|backups purge`, `profile create --root-dir`,
  `profile documents remove --delete-file`, `people review approve|reject`,
  `people messages send-draft|reject-draft`, `org role set-access ... full` and
  `org teardown-profile` (not `--dry-run`) also refuse a
  process inside a coder session's turn and one that holds an agent token
  (`internal/cli/opgate`, SECURITY.md; the rest are tracked in issue 1333). The reply tokens in a run's data are hidden from the same processes (a coder turn that cleared its markers, an agent token holder, a process the gate cannot place): `workflow execution`, `workflow executions`, the run summary of `workflow run` and `retry`, `summary` and `hil list`. `org approve`, `org gate-approve`, `org chat approve` (an approval or a `gate-` ref), `org autonomy set|resume` and `org grant add` (every approval mode) are operator-only: refused to a marked agent, the chat, a workflow, an agent token holder and a process inside a coder session's turn; `org grant remove` and `org autonomy pause` stay open, and the chat's `set_org_grant` (a grant, or with `revoke:true` a `grant.remove` proposal) and `set_org_autonomy` tools only propose, running nothing (the user confirms on the card with `org proposal confirm`). A write such a process makes to a signed org lands but leaves it unsigned until the operator signs it (`orgsign.Before` asks the gate through `orgsign.SetTurnVerdict`; fails closed, so an unreadable turn registry also withholds the operator's own re-signs). `people import` and `publication register` keep the limits a marked agent has (an import may not approve anyone for outreach, nor lift a suppression or a withdrawn consent; a registration needs an approved send, `--approval`) and now apply them to a process inside a coder session's turn that cleared its markers and to an agent token holder; `node run` decides once with the same gate and hands every node the verdict in its context: a process inside a turn that cleared its markers gets a marked agent's limits there (no destination host of its own for a connection's secret, an unapproved step, no non-builtin browser package). `login <package>`, `login confirm` and `login names` stay open to the chat and to agents for a built-in package; a non-built-in package (`local`, `recorded`, an installed one) is refused to a marked agent, and now equally to a process inside a coder session's turn or holding an agent token. Decided for #1475: `account logout`, `library logout`, `logout`, `release keygen`, `daemon install|uninstall|restart`, `update` (everything but `--check`), `setup` and `library publish` are operator-only (refused to a marked agent, the chat, a workflow, an agent token holder and a process inside a coder session's turn); `db`, `init`, `httpapi`, `mcp`, the foreground `daemon`, `release verify`, `account status`, `account login`, `library install|update` and `integration import-openapi` stay open on purpose, and `login delete` stays with the open `login` family. `httpapi-token` is a reserved vault entry: only
  the server and the user's own `secret add|update|rm|import` write it
  (`secrets.ErrReservedEntry` otherwise, checked in the secrets package;
  an agent's import skips it; a process inside a coder session's turn, one
  holding an agent token and one the gate cannot place get the same refusal as
  a marked agent, and `secret update`'s dropped-field warning gives them the
  count, not the names: a terminal started inside a turn can no longer write
  the entry, run it from your own terminal), and its bearer is the field `token`; tools
  and workflows read secrets' metadata and write other entries as before.
  The `--help` of each of these says so ("The user's own: an agent, the
  chat or a workflow is refused"), and a nil operator check refuses
  (`clicore.OperatorRefusal`). So are `extension bind|unbind|assign|reset|autopair|approve|deny`, `extension browsers allow|revoke`,
  `extension pair --open` and `extension install --zip`, which change which
  profile a browser acts as, which bridge it pairs with, or the extension
  code it loads; `extension pair` printing the token stays open (an agent can
  read the token file), as do `extension install` of the extension built into the CLI and
  `extension serve` for a private bridge,
  (`clicore.OperatorRefusal`; for CLI authors, every `Deps.RequireOperator`, `NotOperator` and `Refusal` goes through `clicore.RequireOperator` / `clicore.OperatorRefusal`, which refuse when the check is nil). `extension pair` stays open (an agent can
  read the token file),
  and so does `image.vault_get` taking its id from data, by design. Names, masked
  values and metadata stay open. No secret reference resolves in a run of
  a definition the user hasn't approved: `secrets.Resolve` refuses under
  `secrets.RefuseResolving`, which `workflow.WithAIAuthored` and
  `WithUnapproved` set. That covers `@secret:` refs in any config,
  `{{secret:…}}` lookups, `mcp.call`, `browser.jev`, `vault.secret_get` and
  `trigger.sse` headers; the step fails naming the reference, never the
  value. CLI `node run` from a marked process runs as an unapproved step
  (`WithUnapprovedStep`), like MCP `node_run`, so the program and hidden-home
  gates apply to it too; `record verify|replay|save` from one is refused (exit
  3, `operator_only`), except `record replay --dry-run`, which runs nothing,
  and so is a browser action of a package that isn't built-in (recorded,
  local, imported) run by one, by the chat or by an unapproved workflow
  (`nodes.BrowserNode.RunRefusal`, `nodes.ErrUserOnlyBrowserRun`), and its
  `login <package>` / `login confirm <package>` from one (exit 3), as are
  `automation rerecord`, `automation doctor accept-repair`, `automation
  trust` with a flag, and a `login names` that would open such a package's
  site.
  Put the step in a workflow and have the user save or activate it. Even in
  an approved workflow a reference resolves only where the stored config
  holds it as written (`secrets.ResolveConfig` gets the stored config): one
  that the run's data or an expression produced (its input, a webhook body,
  an earlier step, a parent workflow, `@sec{{…}}`) fails the step with
  `ErrDataReference`, naming the field, never the value, when it would be
  read as one: it starts with `@secret:` (after spaces). Elsewhere such
  text is inert, except in a field whose node expands references inside
  text (`mcp.call` headers and env), where any `@secret:` from data is
  refused. An `@img` ref, a `credential_id`, a browser node's `username`
  and a field naming a vault entry (`mcp.call` server, `vault.secret_get`
  name) must be written in the workflow too; one an expression produced refuses the step. Node authors:
  a node that resolves references inside a field's text implements
  `workflow.SecretTextResolver`; one with a field that names a vault entry
  or a saved session implements `workflow.LiteralConfigResolver`; one whose
  config fields decide where a saved connection's secret goes (a relay, an
  instance, a base URL, brokers) implements `workflow.CredentialDestinations`.
  A step nobody approved also takes only a connection of its node's service
  (`workflow.CheckCredentialPlatform`; a node that decides it from its config
  implements `workflow.CredentialPlatforms`), and `connect resources`, a
  Sheets dataset, an app webhook and `people messages compose` refuse another
  platform's connection whoever asks (`Connection.CheckPlatform`). A new
  function that takes hold of a saved credential fails
  `internal/connections/credential_use_lint_test.go` until it is listed with
  its guard.
  Such a field comes from the connection when the connection names it.
  Otherwise it must be written in an approved workflow
  (`internal/noderegistry/credential_hosts_test.go` fails for a host-like
  field that is neither declared nor listed with a reason). A request that
  carries a credential goes out through `credhttp.Client` (or
  `credhttp.CheckRedirect` with `credhttp.Mark`):
  `internal/credhttp/lint_test.go` fails on a new direct `http.Client`,
  `http.DefaultClient` or `http.Get`/`Post` outside its allowlist. Still open:
  - an approved workflow resolves its secrets whoever runs it, and a value
    a step outputs under a field name the redaction doesn't know shows in
    its `--json` output;
  - the HTTP API's `X-Full-Outputs: 1` gives whoever holds an API key
    unredacted outputs;
  - `http.request` and `http.graphql` resolve their address per item, so in
    a run nobody approved every request keeps a saved connection to the
    connection's own hosts over a verified certificate
    (`workflow.CredentialSendGuard`; a new node with
    a per-item destination fails
    `internal/noderegistry/credential_hosts_test.go` without it). An
    approved workflow's address is checked as written;
  - a workflow the user approved may name a host for a connection that
    names none, and the secret goes there whoever runs it.

  The app reveals by running these commands as the user, and the CLI can't
  tell it from an agent that runs the same command from an unmarked
  process. Like every operator check, this stops mistakes and planted
  instructions; it is not a barrier against an agent with full access to the
  computer (see the markers under coding agents).
- `person_list`, `person_get`
- `message_list`, `message_get` (results carry an untrusted-content
  provenance fence)
- `social_list_list`, `template_list`
- `org_list`, `org_get`, `org_validate`
- `api_key_list` (the server profile's API keys for the
  [OpenAI-compatible API](#openai-compatible-api-v1): metadata only, never a
  key), `api_models_list` (the document of `api models --json`: the models
  `/v1` would serve with each one's confinement class and capabilities, `image`
  among them for the models of `MONOAGENT_API_IMAGE_RUNTIMES` and `tools` for
  those of `MONOAGENT_API_TOOL_RUNTIMES` that can call them. It takes the flags of
  that command as `for`, `confinement`, `context_confinement` and
  `auto_confinement`, otherwise reads this MCP server's own environment and
  then the settings saved with `api config` (the layer below the environment,
  so it says what a server started now would apply, as `api models` does; a
  saved setting that fails its rule stops it, naming the setting), and
  asks the installed runtimes for their model lists: the first call takes a
  few seconds, calls at once share that load, the list is reused for a minute,
  and after that the previous one is served at once while a new one loads in
  the background, as `/v1/models` does. The load a call waits for ends with
  the call or the server; the background reload is detached, as the gateway's
  is, and takes at most 90 seconds)
- `api_status` (the document of `api status --json`: where the API listens,
  whether it answers, the profile's key count and whether the `auto` model
  works; it probes each listener over HTTP, which takes a few seconds when
  nothing answers) and `api_config_get` (the document of `api config show
  --json`: the ten saved server settings, what a server started from this MCP
  server's environment would use, what the running daemon started with and where
  each setting stands, `applied`, `pending_restart`, `overridden`, `not_serving`
  (the dedicated listener is not up), `not_running` or `unknown`). Both are built
  by `internal/apiconfig`, the code the commands
  run, with this MCP server's own environment (`api_config_get` says
  `"environment":"mcp"` where the command says `"shell"`), the call's profile
  and the daemon's heartbeat. A saved row that cannot be read stops both, and
  `api_models_list`, with the command's message passed on as it is (it starts
  `the saved settings are damaged` and names `api config unset --all --yes`): a
  model tells the user, who runs that command, or the operator allows
  `api_config_set` with `unset: "all"` to remove the row (the gate below). A row
  a newer version saved is an error that nothing here removes.
- `task_list`, `task_get`, `task_next`: the user's task board (see
  [Task board](#task-board)), on the server's profile. Every text a person, an
  agent or a capture wrote comes back in a field ending in `_untrusted`, and
  every result names the profile and carries a note to weigh that text
- `docs` (browse `ref` topics)

**Mutating — require `--allow-mutations` or
`MONOAGENT_MCP_ALLOW_MUTATIONS=1`:** omitted from `tools/list` and refused
with an explanatory error if called by name otherwise. This includes
`workflow_run`, `hil_approve`, and `hil_reject`, which were exposed
unconditionally before this flag existed — add `--allow-mutations` to an
existing MCP client config that relies on them.

- `workflow_run`, `workflow_create`, `workflow_delete`,
  `workflow_set_active`, `workflow_node_add`. `workflow_run` waits until the
  run ends or pauses; any WAITING returns, a pause for the run's own
  sub-workflows (`core.execute_workflow`) included. With
  `wait_through_subworkflows: true` it waits through that pause, as the server
  runs the children and resumes the run (`timed_out` if it is still paused
  for them at the limit); a pause for a person still returns at once.
  `workflow_cancel` (stops no process; refused while the run holds a review
  only the user decides; `workflow cancel` from an agent is refused the same
  way) and `workflow_retry` (active workflows only, an agent's run) control a
  run.
  `dry_run: true` runs nothing and returns `{valid, errors, issues, plan}`,
  inactive drafts included. `detach: true` leaves the run QUEUED for the daemon
  (`daemon_running` in the result), so it outlives the server; such a run uses
  no browser (a browser step is refused, its sub-workflows and error workflow
  included). `notifications/cancelled` ends a call's wait, not the run, and
  does not stop any other call that changes something.
- authoring, each the same steps as its command: `workflow_connect` /
  `workflow_disconnect` (`workflow connect|disconnect`), `workflow_node_update`
  (config replace, or `merge: true`) / `workflow_node_delete` (`workflow node
  set|remove`), `workflow_save` (create or replace a whole workflow document,
  `workflow save`), `workflow_template_instantiate` (a new inactive workflow
  from a template, `workflow templates use`)
  Each authoring tool answers with `issues[]` for what it wrote.
  An agent changes or deletes no active workflow, here or on the command line:
  the workflow store refuses a change without the user's approval
  (`workflow.ErrActiveWorkflow`, `internal/workflow/active_guard.go`), and a
  delete or version prune of any workflow the user approved
  (`workflow.ErrApprovedWorkflow`, `approved_delete.go`). A file edit outside
  the store that changes what an active workflow runs switches it off
  (`file_switch_off.go`; `notice` in `workflow list` and `get`).
- `node_run` (one node with config and input, as `node run`; an AI wrote its
  config, so it runs as in a workflow the user hasn't approved: an outbound
  send is always queued for approval, and it runs no program and touches
  no hidden file of the home). Both resolve the config as a workflow step
  does (`workflow.ResolveStep`): expressions (`$json` is the first input
  item; `$node[...]` is empty), `execute_once[_per_item]`, `@img-` and
  `@secret:` references under the rules above
- `workflow_generate`, the MCP side of `monoagentcli workflow generate
  "<description>" [--runtime auto|claude|codex|...] [--model M] [--name N]
  [--max-attempts N] [--no-save]`: a local AI agent (monomind) writes the
  workflow, its validation problems go back to it until it passes or the
  attempts run out (default 3, max 10), and it is saved as an INACTIVE draft
  (`save: false` / `--no-save` returns the JSON only)
- with `--workflow-tools` (or `MONOAGENT_MCP_WORKFLOW_TOOLS=1`, or a list), one
  tool `wf_<slug>` per saved workflow of the profile (a-z, 0-9 and `_`, at most
  64 characters; a name clash gets a short id suffix), or per listed id or
  name. Its arguments are the workflow's trigger input (what `workflow inputs`
  lists) plus `_timeout_seconds`; a call runs the workflow and waits, as
  `workflow_run` does. Workflows are re-read at every `tools/list`. It cannot
  be combined with `--api-only`, `--tasks-only` or `--grant`
- `hil_approve`, `hil_reject`
- `secret_add`, `secret_update`, `secret_delete`
- `person_upsert` (changes only the fields passed; takes contact fields: emails, phones, website, address, city, country, company, external_id, custom_fields, source, consent, consent_at, suppressed, kind; `match_on` email|phone|external_id; never lifts suppression or records consent granted), `person_delete`
- `document_save` (a new text file in the profile's `docs/`, indexed for search)
- `org_create`, `org_role_add`, `org_role_update`,
  `org_role_set_reports_to`, `org_role_remove`, `org_reload`
- `org_automation_add`, `org_grant_set`, `org_autonomy_set` (the last two only
  propose: `applied:false`, "proposal: confirm in the org screen", nothing runs;
  `org_grant_set` with `revoke:true` proposes too, as a `grant.remove` proposal,
  and has no `confirm` argument; a proposal's `conversation_id` is a label,
  never ownership)
- `task_claim`, `task_comment`, `task_finish`, `task_release`, `task_add`: an
  agent's verbs on the task board, acting as the agent the server names after
  its client (`agent:<client>#<4 hex>`); no tool approves, edits, moves or
  archives a task
- `api_key_create`, `api_key_update`, `api_key_revoke` — listed under
  `--allow-mutations`, and every call is refused: an MCP caller is an AI,
  and only the user creates, changes or revokes an API key. The refusal names
  the command the user runs (`monoagentcli --profile <id> api key
  create|update|revoke` in their own terminal, or the app), which refuses an
  agent, the chat and a workflow too (exit 3, `operator_only`). No error of
  any `api_*` tool repeats an argument, since a caller may paste a key
  anywhere. `api key create` writes the key to its stdout (also with
  `--json`), so run it in your own terminal, not through an agent's shell
  tool. The `api_*` tools are MCP only (the chat assistant has none), and a
  grant-mode server serves none of them.
- `api_config_set` — saves or removes settings of the API's server (`set`: an
  object of setting keys to values, `max_concurrent` also a number; `unset`: a
  list of keys, or the word `all`), under the rules of `api config set|unset`
  (the same code, `apiconfig.Apply`: the same checks, canonical spellings and
  document, and the same transaction, so two calls at once both land). **A change
  that makes the server reach further than it did is refused, and nothing is
  saved, unless the operator started this MCP server with `--allow-api-exposure`
  (or `MONOAGENT_MCP_ALLOW_API_EXPOSURE=1`)**: a dedicated listener beyond this
  machine, moved to another host beyond it or to every interface, a higher
  confinement class, a runtime list that gains a runtime it did not have (one of
  the default list that a saved list left out counts when it comes back), a
  runtime list that leaves `none`; removing a `confinement` of `chat-only` or an
  `image_runtimes` of `none` or of `codex` counts, and so does removing a saved row that cannot be read (`unset`
  of `all`: the widening `saved_settings`, since what the row limited cannot be
  told; with the flag the result says `removed_unreadable_row`)
  (`apiconfig.Widens` and `Apply` decide, in the transaction that replaces the
  row). That is the operator's switch, read once when the server starts: no
  argument of the tool is one, since a model sets the arguments and an argument
  would protect nothing, and the schema offers none. The refusal says which
  setting and why, that the user can make the change with
  `api config set ... --yes` (or `unset`) or in the desktop app (for a row that
  cannot be read it names `api config unset --all --yes` alone), and what the
  operator can do; with the flag, the reasons are in the result's `widening`,
  as the command prints them. While the row cannot be read every other change
  fails with the command's message (`the saved settings are damaged ...`), and a
  row a newer version saved is an error for all of them.
  `--allow-api-exposure` adds nothing to `--allow-mutations`, which the tool
  needs first, and grant mode refuses it. It guards that tool and `api_auto_set`
  (below) and nothing else:
  `--allow-mutations` also serves `workflow_node_add` (which accepts the node type
  `system.execute_command`), `workflow_set_active` and `workflow_run`, so a model
  that has them can have a workflow of the profile run `monoagentcli api config set
  ... --yes` as the OS user; if a model must not be able to widen the server, do
  not give it `--allow-mutations`, or start the server with `--api-only`
  (SECURITY.md). A value that holds an API key
  (`sk-ma-`) is refused, because what is saved is shown to whoever reads
  `api_config_get`; a value over 4096 characters (an address over 260) is
  refused; and no error repeats an argument: the reasons of the gate print the
  address of the call and, for a move between two binds, the one saved before
  it, and the refusal names no address and no host, in any spelling, and no
  runtime outside the default list. A saved setting takes effect when the
  server starts: the tool restarts nothing.
- `api_config_apply` — restarts the daemon through the auto-start service it is
  registered as (`daemon restart`, through the same `autostart.RestartRegistered`
  over `autostart.Installer`), so that it reads the saved settings; the result
  is the command's `{"restarted":true,"via":"launchd"}` (`via` is `launchd`,
  `systemd` or `schtasks`). Annotated destructive: **it interrupts what the
  daemon is running** (workflows, org runs), and nothing here promises that the
  daemon finishes first, since how it ends is the service manager's. It reads the
  saved settings first, as the command does, and restarts nothing when they
  cannot be used (the message of every tool that reads them, byte for byte the
  command's), since a daemon that cannot use them starts without the API. A
  daemon that is not registered for auto-start is an error with the command's
  words: stop it and start `monoagentcli daemon` again, or `daemon install`.
- `api_auto_set` — switches the Jev surface `api_auto` (the `auto` model) on or
  off for the call's profile, as `jev enable|disable api_auto` does, and
  answers that command's `--json` document plus `auto`, what `api_status` says of
  the auto model after the change (`available`, or what it is `missing`: the
  surface, a Jev key, or a usable decision provider and its key when the
  surface's provider is not TypeSafe). Switching on needs two things, because the
  first 4,000 characters of the last user message of a request for `auto` (of an
  image request, its prompt) and the names, descriptions and validated cost and
  latency of the models the API serves then go to the surface's decision
  provider (TypeSafe by default): the operator must have
  started the MCP server with `--allow-api-exposure` (what leaves the machine is
  the operator's decision, made when the server starts, and no argument can make
  it: the owner's decision of 2026-10-05, after the security review of phase 6
  found `acknowledge_egress` to be a speed bump), and the caller sets
  `acknowledge_egress: true`. Without the first the error shows what would be
  sent, why no argument can allow it and what the user can do (`jev enable
  api_auto`, the desktop app) and nothing changes; without the second it shows
  that list and nothing changes, and the result of switching on carries it
  as `egress`. Switching off needs neither. It never creates, stores, uses or shows the Jev key (it only asks
  where one is: `TYPESAFE_API_KEY`, or the vault entry the user stored with `jev
  key set`, or another provider's vault entry, whose value it does not decrypt), so with no key the surface is on
  and `auto` stays unavailable, which `auto` says.
- **`--api-only`** (or `MONOAGENT_MCP_API_ONLY=1`) serves the OpenAI-compatible
  API's tools (the ten `api_*` tools, `apiToolNames`) and no other: no workflow,
  vault, secret, person, org or documentation tool, and a call by name of one
  that exists is refused ("is not served ... `--api-only`"), an unknown name
  still unknown. It is for a model that is to manage the API and nothing else,
  because `--allow-mutations`, which the API's mutating tools need, also serves
  the workflow tools that can run a command as the OS user (the owner asked for
  it on 2026-10-05, after the security review of phase 6 found that). It takes
  tools away and changes none that stay: the mutating ones still need
  `--allow-mutations`, the gates of `api_config_set` and `api_auto_set` are still
  `--allow-api-exposure`, and with it that flag guards what the model reaches
  through this server. A host that has tools of its own, such as a shell tool, is
  not stopped by it. Grant mode refuses it. A test keeps the family and the
  filter in step: every tool called `api_*` is one of the API's and the other way
  round.
- **`--tasks-only`** (or `MONOAGENT_MCP_TASKS_ONLY=1`) serves the task board's
  thirteen `task_*` tools (`taskToolNames`) and no other, for an agent that is to
  work the user's board and nothing else: `--allow-mutations`, which the five
  verbs need, also serves the workflow tools that can run a command as the OS
  user. A call by name of another tool is refused ("is not served ...
  `--tasks-only`"). One server serves every profile; the agent passes `profile`
  on each call:
  `claude mcp add monoagent-tasks -- monoagentcli mcp --tasks-only --allow-mutations`.
  `task_approve` is listed while any profile has delegated approval; each call is
  still checked against the profile it names.
  It cannot be combined with `--api-only` (refused at start, the environment
  variables included) or `--grant`. A host that has tools of its own, such as a
  shell tool, is not stopped by it. Nothing registers it for you.

**Workflows as tools.** `monoagentcli mcp --allow-mutations --workflow-tools`
(or `MONOAGENT_MCP_WORKFLOW_TOOLS=1`) also serves every active workflow, of
every profile, as a tool `wf_<slug>`; `--workflow-tools=<id|name>,...` serves
only those. A workflow tool is bound to its workflow's own profile: it takes the
required `profile` argument too (not part of the trigger input), and a call that
names another profile does not find the workflow. A second workflow with the
same slug, in any profile, gets an id suffix. A tool's input schema comes from the workflow's trigger fields
(`workflow inputs`), and a call runs it as `workflow_run` does (same wait,
result and redaction; `_timeout_seconds` sets the wait). Workflows are re-read
on every `tools/list`. It cannot be combined with `--api-only`, `--tasks-only`
or `--grant`.

**Protocol.** Besides tools the server answers `resources/list`,
`resources/templates/list` and `resources/read`: `monoagent://ref/<topic>`
(the `ref` topics, `api-tools` among them for the long descriptions of the
`api_*` tools) and `monoagent://node/<type>` (a node's schema). Grant mode and
`--tasks-only` serve no resources, `--api-only` only `api-tools`. A
`workflow_run` call that carries `_meta.progressToken` gets
`notifications/progress`; JSON results also come back as `structuredContent`,
and `workflow_run`, `workflow_status` and
`workflow_validate` declare an `outputSchema`.

**Grant mode.** `monoagentcli mcp --grant <id> --profile <id>` is the tool
provider monomind spawns for an org role; `--profile` is required there and
must name the grant's profile (the one server that is bound to a profile). Its
tools accept the `profile` argument as optional: it must equal the grant's
profile (id or name), else the call is `refused_grant`, and it is not passed on
to the workflow as input. It serves only that role's
granted automations (`automation_<alias>`, `automation_status`,
`automation_output`, plus Initiator and decision tools when granted), runs
calls in `monoagentcli daemon`, and refuses a grant used by another org or
role. Plain `mcp` refuses to start inside an org role's process.

Most of this surface (vault, secrets, people, orgs; not the `api_*` or `task_*` tools) is
the same implementation the chat feature already uses natively — see
"Assistant chat & tools" below for the safety properties (metadata-only secrets,
pre-delete backups, `confirm:true` previews on destructive/cascading
actions, untrusted-content fencing on messages), which apply unchanged
here; MCP is just a second transport onto the same tool implementations.

