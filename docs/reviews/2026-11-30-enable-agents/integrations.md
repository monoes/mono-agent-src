# Integrations: what would enable agents more

Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). All paths below are relative to it.

## Summary

- The catalog is wide (281 `app.*` API packages, about 63 with app-webhook registration, an OpenAPI importer), but an agent that works through MCP or the HTTP API cannot see connections, cannot search the catalog and cannot import an API. Those exist only as CLI commands.
- Anything that needs the internet to call back (app webhooks, reply links) depends on one environment variable of the daemon that no agent can set or read, and no command reports a webhook's URL.
- MCP servers the user adds are not a first-class object: a server is a JSON string inside a vault secret, with no add, list or test command, and agents are not told which exist.

## Findings, ranked by value

### 1. No connection tools over MCP or the HTTP API
- **Today:** an MCP or HTTP agent builds a workflow with `credential_id` blind. It cannot list saved connections, ask which fit a node, test one, or list a connection's spreadsheets and channels. It learns the id is wrong only when the run fails.
- **Evidence:** the full MCP tool list has `secret_*`, `node_*`, `workflow_*` but nothing for connections (`internal/mcp/tools.go:140-264`, `internal/mcp/monoagent_tools.go:162-210`). The HTTP routes have none either (`internal/httpapi/server.go:193-227`). The CLI has them all: `connect list|test|for-node|resources|show` (`internal/cli/connect/connect.go:195,270`, `direct.go:194`, `resources.go:20`, `show.go:121`).
- **Change:** add read tools `connection_list`, `connection_for_node`, `connection_test`, `connection_resources`, `connection_platform_show` (fields a platform needs), over the same functions, plus matching `GET /profiles/{p}/connections...` routes. Output is already redacted (`conn.Redact()`).
- **Effort:** M. **Verified in code.** No existing issue.

### 2. Public webhook URL is an environment variable only, and nothing reports a webhook's URL
- **Today:** every app webhook registration fails at activation unless `MONOAGENT_PUBLIC_URL` is set in the daemon's environment or the agent hard-codes `public_url` on each trigger. An agent cannot set the variable for a running daemon, cannot read whether it is set, and has no tunnel to start. After activating a `trigger.webhook` it also has no call that returns the URL to hand to a third party: it must compose it from docs.
- **Evidence:** `internal/workflow/public_url.go:11-39` (environment only); `internal/workflow/webhook_appactivate.go:132-147` (activation error); no code under `internal/mcp`, `internal/cli` or `internal/httpapi` builds a `/webhook/` URL outside the reference text (`internal/cli/ref/catalog/nodes_more.go:40-41`).
- **Change:** (a) a saved setting for the public base URL that the daemon reads, settable by CLI and MCP; (b) return `webhook_urls` (local and public) from `workflow_set_active`, `workflow_get` and `workflow activate --json`; (c) a `doctor` line saying whether a public URL is set and reachable; (d) optionally a `tunnel` command that starts a tunnel and stores its URL.
- **Effort:** S for (a) to (c), M for (d). **Verified in code** (that a tunnel would be reachable is inferred).

### 3. `node_list` over MCP has no search, and 281 app nodes fall into "other"
- **Today:** to find the Pipedrive node, an MCP agent must fetch the whole node list (several hundred rows) because the tool takes only `category`, and every `app.*` type is categorised as `other`. The CLI has `--filter`.
- **Evidence:** `internal/mcp/tools.go:199-207` (only `category`); `internal/mcp/tools_nodes_hil.go:20-61` (no `app.` case, default `other`); CLI filter at `internal/cli/node/node.go:203`.
- **Change:** add `query` (substring over type, title, description) and `limit` to `node_list`; add an `app` category; include `credential_platform` in each row. Same for `GET /nodes`.
- **Effort:** S. **Verified in code.**

### 4. `connect for-node` gives a wrong or empty answer for `app.*` nodes
- **Today:** the credential picker maps a node type to a platform by a hard-coded list of 27 service names matched by substring. For `app.pipedrive` it finds nothing and returns every connection of the profile. A substring hit can also pick the wrong platform (any type containing `outlook`, `github`, `slack` and so on). The package already knows its platform.
- **Evidence:** `internal/cli/connect/direct.go:156-188` (the lists and matching); the right answer exists at `internal/apipkg/package_extra.go:59` (`PrimaryPlatform`) and is already in the node schema (`internal/apipkg/schema.go:63-72`).
- **Change:** resolve the platform from the node schema's `credential_platform` first, and fall back to the name lists only for native nodes.
- **Effort:** S. **Verified in code** (the wrong-platform case is inferred from the matching rule, not reproduced).

### 5. MCP servers are a JSON string in a secret, with no management or discovery
- **Today:** to use an MCP server in a workflow an agent must know the convention: create a secret whose value is the server definition as JSON text, then name it in `mcp.call`. `secret_list` returns names only, so the agent cannot tell which secrets are servers, what transport they use or what tools they offer, without running `list_tools` on each guess. There is no test command and no OAuth for remote servers (static headers only).
- **Evidence:** `internal/nodes/mcp/node.go:49-60,190-206` (server read from a vault entry as JSON); `internal/secrets/resolve.go:58-63` (one value per entry); no `mcp server` subcommand in `internal/cli/integrations/mcp.go:21` (that command is mono-agent's own server).
- **Change:** a small `mcp-server add|list|show|test` command and matching MCP tools that store the same vault entry but mark its kind, return `{name, transport, url or command, tool_count}` without secrets, and cache the tool list from the last test.
- **Effort:** M. **Verified in code.**

### 6. The user's MCP servers do not reach org roles or coder agents from one place
- **Today:** a coder turn gets whatever the runtime's own config holds (Claude's settings, Codex's config). A server saved for `mcp.call` in mono-agent is invisible to coder and org agents, and the reverse. An org role can take extra `tool_providers`, but only by hand-editing the org JSON, and only stdio.
- **Evidence:** `internal/orgdesign/unification.go:60-75` and `internal/orgdesign/validate_unification.go:279-294` (kind must be `mcp-stdio`); `internal/orggrant/reconcile.go:346-374` (other providers are kept, so the path works); AGENTS.md lines 2827-2830 (workers see the lead's runtime setting sources).
- **Change:** let a saved MCP server (finding 5) be attached to an org role or a coder session by name: `org role update --mcp-server <name>` writes the `tool_providers` entry; for coder turns pass it to the runner. Runner part **belongs to monomind** (per-turn MCP server list, HTTP transport for tool providers).
- **Effort:** M here, M in monomind. **Inferred** for the runner side (monomind was not read in depth).

### 7. The OpenAPI importer and package catalog are CLI only
- **Today:** an agent can turn any OpenAPI document into a working `app.<id>` node in one command, which is the strongest "missing integration" escape hatch in the product, but only from a shell. MCP and HTTP agents cannot call it, nor `integration list|show|validate`.
- **Evidence:** `internal/cli/integrations/integration.go:195-257`; absent from the MCP tool list (`internal/mcp/tools.go:140-264`).
- **Change:** MCP tools `integration_list` (with `query`), `integration_show`, `integration_import_openapi` (mutating), `integration_validate`. Also make the importer report what it could not infer (pagination, output path) as structured `warnings` in its JSON, not only on stderr (`integration.go:220-222`).
- **Effort:** S. **Verified in code.**

### 8. `connect oauth` prints progress on stdout and opens the browser with a macOS command
- **Today:** the flow prints "Opening browser" and "Waiting for authorization" lines to stdout before the JSON result, so a caller that parses `--json` stdout gets mixed output. The browser is opened with `open`, which is the macOS command; on Linux and Windows it normally fails and the flow falls back to printing the URL. The authorization URL is never sent as a progress event, so the app or an agent relaying the step to the user cannot show a clickable link.
- **Evidence:** `internal/connections/oauth.go:145-150` (stdout prints), `oauth.go:401-404` (`exec.Command("open", u)`); the cross-platform opener exists at `internal/cli/clicore/browser.go:20`; JSON result on stdout at `internal/cli/connect/direct.go:362-364`.
- **Change:** send those lines through `progress` (stderr), add a progress event of kind `url` carrying the authorization URL, and use the shared opener.
- **Effort:** S. **Verified in code**; the effect on the desktop app was not checked.

### 9. The HTTP API is far behind the MCP surface it is documented to mirror
- **Today:** an agent that can only speak HTTP can list, read, validate, run and activate workflows, but cannot create or edit one, run a single node, read node or connection data beyond the schema, or use templates. AGENTS.md describes it as "the same surface as the MCP tools".
- **Evidence:** all routes at `internal/httpapi/server.go:191-227` against the MCP list (`workflow_create`, `workflow_save`, `workflow_node_add|update|delete`, `workflow_connect`, `node_run`, `workflow_template_*`, `workflow_generate` in `internal/mcp/authoring.go:29-136`, `internal/mcp/node_run.go:27`).
- **Change:** add the authoring and `node_run` routes over the same handlers, or correct the documentation. Lower value than the MCP items because most agents here use MCP or the CLI.
- **Effort:** M. **Verified in code.**

### 10. A missing connection is discovered at run time, with a CLI-only hint
- **Today:** `workflow_validate` flags an empty `credential_id` as a warning, but does not check that the id exists or fits the node's platform. The run then fails with "set credential_id to a X connection (monoagentcli connect X)", which an MCP agent cannot act on and which names an interactive command.
- **Evidence:** `internal/workflow/validator_schema.go:283,322-325` (field presence only); `internal/apipkg/execute.go:107-110` (the run-time message).
- **Change:** in `workflow_validate`, resolve each `credential_id` against the profile and report `{node_id, needs_platform, methods, candidates:[ids]}`; make the run-time error carry the same structured fields so an agent can pick a candidate or ask the person for exactly one connection.
- **Effort:** M. **Verified in code** for the validator rule; that the id is never resolved elsewhere in validation is inferred.

## Blocked by a deliberate limit

- An agent may not start an OAuth browser flow (`internal/connections/browser_gate.go:12-22`) and may not reveal secrets or OAuth client secrets.
- In agent mode (client mode) `connect`, `integration`, `secret` and `library` are operator-only, including their read-only verbs; `node` and `workflow` are refused as "no agent API route yet" (`cmd/monoagentcli/client_mode_table.go:54-103`).
- A stdio `mcp.call` server and other local programs are refused in a run the user has not approved (`internal/nodes/mcp/node.go:129-133`).
- `connect save` and OAuth need the user's own OAuth client per platform; the relay question is still open with the owner.

## What I did not check

- Nothing was run: no build, no CLI, no tests. Every "verified" item is from reading code.
- The desktop app's connection pages and how it consumes `connect oauth` output.
- monomind beyond a single search: how the runner passes MCP servers to each runtime, and whether tool providers support HTTP.
- Quality of individual `app.*` packages (pagination, outputs) and of native service nodes; only counts and structure.
- Whether the n8n import warning "webhooks do not answer that check yet" (`internal/n8nimport/map_app_trigger.go:135`) is stale given `internal/workflow/webhook_handshake.go`.
- The `/v1` OpenAI-compatible API, the extension bridge and browser nodes (other areas).
- PR #1841 and the issues under #1838 were not compared line by line; none of the open issue titles covers the findings above.
