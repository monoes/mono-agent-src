package mcp

// docsTopics is a compact, curated mirror of the facts the CLI's `ref`
// command covers. It is deliberately hardcoded here so internal/mcp never
// imports the cmd package.
var docsTopics = map[string]string{
	"browser": `BROWSER AUTOMATION (full text: monoagentcli ref browser)

Drive the user's live browser through the MonoAgent Bridge extension.
Every browser call is profile-scoped: pass the required "profile" argument
(id or name) on MCP tools, or --profile <id|name> on CLI commands, to route
to the browser bound to that profile and scope its approvals and allowlist.

MCP tools (mutating tools require --allow-mutations):
  browser_browsers     List attached browsers and mark the one bound to profile
  browser_tabs         List visible tabs in the profile's browser (optional browser)
  browser_open         Open a URL in a new tab (url; optional browser, group, background)
  browser_a11y         Read the tab's accessibility tree (optional browser, tab, selector, depth)
  browser_click        Click by selector or ref (optional browser, tab)
  browser_type         Type text by selector or ref (text; optional append, browser, tab)
  browser_screenshot   Capture viewport, full page or element PNG (optional browser, tab, full, element, width, height, media, out)

CLI equivalents (prefix --json for JSON output):
  monoagentcli --profile <p> browser browsers | tabs | open <url> | a11y | click <sel> | type <sel> <text> | screenshot
  Additional CLI verbs: navigate, reload, back, forward, close, press, select,
  hover, scroll, wait, upload, fill, dialog, observe, text, html, attr, count,
  console, network, styles, tokens, source, diff, sweep, pick, eval, submit.
  Tab hygiene: close any tab you opened (browser close --tab <id>) once you no
  longer need it, unless intentionally leaving it open for a human step.

Permissions & origin allowlist (Settings -> Agent browser permissions):
  Levels per agent kind (coder, apply, org, chat, other):
    off                No browser access at all (browser_off)
    dev                Local/dev pages (localhost, 127.0.0.0/8, ::1, *.local, *.test, RFC 1918)
                       plus sites with an allow rule
    ask                Like dev, but a new site asks the user for approval (site_needs_approval)
    full               Any non-blocked site; submits on real sites wait for approval
    full-no-approvals  Any non-blocked site; submits go through without approval
  Block rules win over every level; file: and chrome: pages are never drivable.

Submit & typing HIL approval gates (on non-local pages when gated):
  Clicking a submit-like control, typing text with a line break, or choosing a
  submit/send/publish dropdown option does not execute: it creates a pending
  Human-in-Loop item (visible in hil_list). Only the user can approve it
  (monoagentcli --profile <p> hil approve <id> or the Human in Loop page); once
  approved, finish with monoagentcli --profile <p> browser submit|type|select --hil <id>.`,
	"publication": `PUBLICATION HISTORY

A profile's local history of successful posts, comments, replies,
articles, videos and shared channel posts. Built-in publishing operations register
success automatically from workflows, direct node runs and agent automations.
Reads, likes, follows, drafts and private messages are excluded.

Read: publication_list (search/platform/kind/workflow_id/agent_id/since/until/limit/offset),
publication_get (id), publication_stats. Registration requires --allow-mutations:
publication_register (platform, kind, title/body/url/media, remote_id, parent_url,
account, published_at, workflow_id/execution_id/node_id, agent_id/org_id/role_id,
idempotency_key). It records already-published content; it never publishes.

Agents using external tools must register each successful publication, with exact
published content and returned identity. Custom workflow publishers can attach a
publication.register node downstream. Stable idempotency keys prevent repeated
registration; a genuinely new publication needs a new key. Do not include secrets.

CLI: monoagentcli --json publication list|get|stats;
monoagentcli --json publication register --stdin-json < publication.json.
History starts when installed; external publishing bypassing mono-agent requires
explicit registration. Tracking failures must not trigger another remote publish.`,
	"commands": `KEY COMMANDS (binary: monoagentcli; add --json for machine-readable output)

Discovery:
  workflow search [query]     Search bundled templates + saved workflows
  workflow templates list     Bundled ready-to-run templates
  workflow templates show <id> Inputs, nodes, and the exact run command
  workflow templates run <id> --input '{...}'   Run a template once, nothing saved
  ref                         Offline manual (commands/nodes/expressions/...)

Workflows:
  workflow list | get <id> | create <name> | delete <id>
  workflow import --file <f> | export <id>
  workflow node add|set|remove <wf-id> ; workflow connect <wf-id> --from n1 --to n2
  workflow validate <id> | --file <f>     Structure + activation + cycle check (exit 3 invalid)
  workflow run <id> [--input '{...}'] [--dry-run] [--no-wait] [--timeout 30m]
  workflow activate <id>     Register triggers (daemon must run for them to fire)

Nodes:
  node list [--filter s]     All registered node types
  node schema <type>         Embedded JSON schema for a node type (exit 2 unknown)
  node run <type> --config '{...}' [--input '[...]'|--stdin]

Publication history:
  publication list | get <id> | stats
  publication register --stdin-json < publication.json (already published content)

Human-in-the-loop:
  hil list | hil approve <id> [--data '{...}'] | hil reject <id>

Credentials & profiles:
  connect <platform>         OAuth/API-key connection setup
  secret add --kind secret --name x   (pipe value via stdin; never argv)
  profile list                        Everything is scoped to a profile; pass --profile <id|name>

Exit codes: 0 ok, 1 general, 2 not-found, 3 invalid-input/validation, 4 auth/connection.`,

	"nodes": `NODE TYPES (category.type; full schemas via the node_schema tool)

Core/control: core.set, core.if, core.switch, core.filter, core.sort,
  core.limit, core.aggregate, core.merge, core.code, core.noop,
  core.wait (duration, or resume timeInterval/specificTime),
  core.remove_duplicates (within a run or across earlier runs),
  core.split_in_batches (loop: outputs "loop" per batch and "done" at the
    end; an edge from the loop body back into it continues the loop),
  core.execute_workflow (run another workflow as a sub-workflow),
  core.respond_chat (message into a trigger.chat session; sendAndWait),
  core.respond_webhook (answer a responseNode webhook),
  core.form (next page or ending of a trigger.form's form),
  core.human_in_loop (pauses for approval — pair with hil_list/hil_approve;
    optional "rejected" output)
Triggers: trigger.schedule (6-field cron: sec min hour day month weekday;
  overlap, catch_up), trigger.webhook (path config; POST to the daemon's
  webhook port; response_mode onReceived|lastNode|responseNode),
  trigger.execute_workflow (called by core.execute_workflow),
  trigger.evaluation (one run per dataset row in monoagentcli workflow
    evaluate; core.evaluation records metrics),
  trigger.error (runs when a workflow naming this one as its error
  workflow fails), trigger.local_file (path; events add|change|unlink;
  one run per change while the daemon runs)
HTTP: http.request (method/url/headers/body; auth modes incl. OAuth2)
System: system.execute_command, system.rss_read
Data: data.datetime, data.crypto, data.html, data.xml, data.markdown,
  data.spreadsheet, data.compression, data.read_write_file, data.write_binary_file
DB: db.postgres, db.mysql, db.mongodb, db.redis (query/execute operations)
Comms: comm.email_send, comm.email_read (experimental/stub), comm.slack,
  comm.discord, comm.telegram, comm.twilio
Services (OAuth via 'connect <platform>'): service.google_sheets,
  service.gmail, service.google_drive, service.github, service.notion,
  service.outlook_mail, service.stripe, service.linear, ...
People/CRM: people.save, people.sync_outlook_message,
  people.import_gmail_contacts, ...
AI/agent: agent.ask (local agent), image.* processing, crawl.* extraction
Browser/social (instagram./linkedin./x./tiktok.): in the default build (left
  out only of -tags nosocial builds), but their web automation packages must be
  installed via 'monoagentcli --profile <name> library install automation <id>'
  and need a saved login session.

Every node takes a config object shaped by its schema; fetch it with
node_schema before building configs by hand. Credentials resolve
automatically from stored connections when credential_id is set (or by
platform name derived from the node type).`,

	"expressions": `EXPRESSIONS (Go template syntax inside node config string values)

Delimiters: {{ ... }} — plain strings without {{ }} pass through as-is.

Built-in variables:
  $json                 current item's data map
  $json.field           field on the current item
  $node["NodeName"].json.f   first output item of a previous node (by name)
  $node["NodeName"].all      every output item of that node (.items: same)
  $items["NodeName"]    same list as $node["NodeName"].all
  $now / $today         current time / midnight today; UTC unless
                        settings.timezone (or MONOAGENT_TIMEZONE) names a zone
  $trigger.field        the execution's trigger data
  $vars.name            workflow variables (settings.variables)
  $runIndex             loop iteration number, 0 outside a loop
  $prevNode             name of the node that fed this one, when known
  $workflow.id / $execution.id   current run IDs
  $env.MY_VAR           OS environment variable (empty unless
                        MONOAGENT_ALLOW_ENV_TEMPLATES=1)

Encoding:     json <v> | jsonParse <s>
Conversions:  toString / toInt / toFloat / toBool
String:       upper, lower, trim, replace, split, join, default, truncate,
              contains / startsWith / endsWith / matches <arg> <s>
              (string last; matches takes a Go regex)
Math:         add, sub, mul, div, mod
Logic:        eq, ne, lt, le, gt, ge, and, or, not, len, index
Time:         now, unix, formatDate

Example: filter condition  {{ eq $json.status "open" }}
Example: URL templating    https://api.example.com/{{ $json.id }}
Example: nested access     {{ $node["Fetch"].json.items }}`,

	"workflow": `WORKFLOW JSON FORMAT (file store: ~/.monoagent/workflows/<id>.json; create new workflows with workflow import or the workflow tools: a new file dropped into the folder is not picked up)

{
  "id":   "my-workflow-v1",       // must match the filename
  "name": "My Workflow",
  "is_active": false,
  "nodes": [
    { "id": "n1", "type": "trigger.schedule", "name": "Daily",
      "position": {"x":100,"y":100},
      "config": {"cron": "0 0 9 * * *"} }
  ],
  "connections": [
    { "id": "c1", "source": "n1", "source_handle": "main",
      "target": "n2", "target_handle": "main" }
  ]
}

Rules enforced by validation (workflow_validate / workflow validate):
  - non-empty name; 1-200 nodes; 0-500 connections
  - unique node IDs; every connection references existing nodes
  - no cycles, except a loop: an edge from a core.split_in_batches
    node's loop body back into it; non-empty source_handle
  - activation additionally requires >=1 trigger.* node, and
    trigger.schedule needs "cron", trigger.webhook needs "path"

Parallel branches: one source -> several targets run concurrently;
rejoin with core.merge. Prefer instantiating a bundled template
(workflow templates use <id>) over hand-building JSON.`,

	"templates": `BUNDLED TEMPLATES (ready-to-run workflows shipped with the binary)

  workflow templates list                    Browse IDs + input keys
  workflow templates show <id>               Description, nodes, run command
  workflow templates run <id> --input '{...}'  One-off run, nothing saved
  workflow templates use <id>                Save an editable copy (inactive)
  workflow search [query]                    Search templates + saved workflows

Each template declares its trigger-data inputs ("INPUT KEYS"); pass them as
a JSON object via --input (MCP: the workflow_run tool's "input" arg after
saving, or run the CLI command directly). Templates start inactive so
credentials can be filled in before activation. Runs are isolated: each
templates-run invocation gets fresh node IDs, so concurrent runs never
collide.`,

	"connections": `CONNECTIONS, CREDENTIALS & PROFILES

Profiles scope everything (workflows, connections, people, HIL queue,
secrets). Every command that acts on a profile takes --profile <id|name>; there
is no active profile. This server holds no profile either: every tool that acts
on a profile takes a required "profile" argument (id or name) on each call, and
a call without it is refused with the list of profiles. A workflow saved under
one profile cannot run under another, and another profile's records are not found.

Connections ('monoagentcli connect <platform>') store OAuth tokens /
API keys in an encrypted vault (keyring-wrapped key, AES-256-GCM). Nodes
resolve credentials by:
  1. explicit config field credential_id (connection ID or platform name)
  2. platform name derived from the node type (service.google_sheets ->
     google_sheets), scoped to the profile
OAuth tokens refresh automatically before expiry.

Secrets for config values: prefer the vault (secret add, value via stdin) —
never paste tokens into workflow JSON. Browser-based nodes (gemini.*, and
social platforms) need a saved login session
('monoagentcli login <platform>') instead of API keys.`,
	"org": `ORGS, AUTOMATIONS & AUTONOMY (full text: monoagentcli ref org)

An org is a team of agent roles run by monomind; config at
<profile folder>/.monomind/orgs/<name>.json. Needs 'monoagentcli org serve'
(org daemon) and 'monoagentcli daemon' (runs automations, endpoint, decisions).

Automations: 'org automation add <org> --workflow <id> --alias <alias>'.
Grants: 'org grant add <org> --role <id> --automation <alias>' gives the role
the tool monoagent__automation_<alias>; outbound workflows need a decision per
call by default. Automation roles: 'org automation-role add <org> --alias <a>
--reports-to <role>' — messages to the role run the workflow, and its output
is the reply. Grants and endpoints are enforced from the database; edits to
the org file cannot create them.

Nodes: org.run (wait, exclusive), org.send, org.ask, trigger.org (event or
endpoint mode). Crossings carry [trace chn_… hop=N]; max_hops 8.

Autonomy: 'org autonomy set <org> --level manual|mid|full --decider
model|boss|parent|jev [--decider-threshold 0.8] [--decider-provider P]'. jev:
Jev picks the verdict when its top probability reaches the threshold
(TypeSafe, which needs a TypeSafe key, or decision provider P); questions and
anything below it go to the model decider. mid: rules approve routine, the decider handles
consequential, a person irreversible. full: the decider handles everything
above routine. 'org autonomy pause <org> --for 30m' drops to manual.
Holding orgs: kind "holding", children[]; 'org group init <holding>'.`,
}
