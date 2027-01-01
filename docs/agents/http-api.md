# HTTP API — mono-agent

Moved unchanged from `AGENTS.md` to keep the top-level agent entry point compact.

## HTTP API

```bash
monoagentcli httpapi    # REST/JSON server for every profile (default 127.0.0.1:9322)
```

For agents that can't speak stdio JSON-RPC. Same surface as the MCP tools
(`internal/httpapi/` mirrors `internal/mcp/`'s conventions), plus
`GET /profiles/{profile}/workflows/{id}/executions` and
`POST /profiles/{profile}/workflows/{id}/activate` / `deactivate`. The server
picks no profile: workflows and HIL items live under `/profiles/{profile}/...`
(`{profile}` is a profile's id or name; the old unprefixed `/workflows*` and
`/hil*` routes are gone and answer 404 with a hint). Read-only by default; mutating endpoints
(`run`/`activate`/`deactivate`/`hil approve`/`hil reject`) are only
registered when started with `--allow-mutations` or
`MONOAGENT_HTTPAPI_ALLOW_MUTATIONS=1` — otherwise those paths 404 rather
than 403, so a probe can't distinguish "opted out" from "doesn't exist".
Requests whose `Host` header is not a loopback spelling of the bound port (`127.0.0.1`, `localhost`, `[::1]`) get 421 before routing or any token check (this also applies to a loopback-bound dedicated `/v1` listener via `LoopbackHostGuard`, which logs its accepted `Host` values at startup; off-loopback `/v1` binds and the webhook listener do not filter `Host`). Other names are served only when listed in `MONOAGENT_HTTPAPI_ALLOWED_HOSTS` (comma-separated exact `Host` header values, `host[:port]`, case-insensitive): behind an nginx or other TLS reverse proxy on `:443` or `:80`, clients omit the default port so `Host` is bare `example.com` — list `example.com` (or `example.com,example.com:443` if clients may send either), or configure the proxy to send `Host: 127.0.0.1:<port>`.
Every request needs `Authorization: Bearer <token>` except `GET /health`;
each profile has its own token, created when the server starts and stored in
that profile's secrets vault (`--profile <p> secret list`, name
`httpapi-token`). A token authorizes only the profile in the request path:
another profile's token, an unknown profile and a missing token all get the
same 401, so a caller cannot learn which profiles exist (`/nodes*` takes any
profile's token). `POST .../run` waits as MCP `workflow_run` does; add
`?wait_through_subworkflows=true` to wait through a pause for the run's own
sub-workflows. Every run started through `POST .../run`, like MCP `workflow_run`, is
marked as an agent's run (`_ai_caller`: the caller's agent kind, else `other`;
a planted mark is overwritten), as `workflow run` marks an agent's: a key
holder is not the operator's terminal, so `ai.task` refuses, `people.save` does
not approve outreach, browser steps run at the agent level and hilsend sends
wait for approval, also for the user's own script. Webhook, form, chat and
trigger-source runs of active workflows and the daemon's scheduler are not
marked (third-party-triggered by design; a documented known gap in SECURITY.md, #1475). Output items go
through the same redaction as `workflow run --json` — pass
`X-Full-Outputs: 1` to opt out per request, mirroring
`workflow run --full-outputs` (the CLI flag is the operator's only; the
header isn't gated). Workflow reads and mutations are scoped to
the profile in the path in both standalone and daemon-hosted mode: another
profile's workflow ID returns 404. A workflow with no profile ID belongs
to nobody (404 for every profile); legacy rows and files are stamped by
migration 099 and the file stamp. The daemon still serves every profile's triggers
internally. A standalone `httpapi` serves the webhook triggers of one
profile at most: it starts a profile's engine on that profile's first run or
activate request (read-only mode starts none), and the first engine to find
the webhook port (`MONOAGENT_WEBHOOK_ADDR`, default `127.0.0.1:9321`) free takes
it, never while a daemon or another monoagent process holds it. Other
profiles' webhook triggers are not served; `daemon` serves them all, and this
same API (`--api`, on by default). The server prints a warning saying so at
start. Full endpoint list:
`internal/httpapi/openapi.yaml` (OpenAPI 3, validated in CI); curl
walkthrough: `examples/httpapi-quickstart.md`; offline copy of this
section: `monoagentcli ref api`.

**Status-code mapping** (mirrors the CLI [exit codes](#exit-codes) below,
via `cmd/monoagentcli/exitcodes.go`'s error classes):

| HTTP status | CLI exit code equivalent | Cause |
|---|---|---|
| 200 | 0 | success |
| 400 | 3 | invalid input / validation failure (bad JSON body, `ErrNoTriggerNode`, `ErrCycleDetected`, `ErrNodeTypeUnknown`, `ErrInvalidConfig`, `ErrWorkflowInactive`) |
| 401 | 4 (auth/connection) | missing or invalid bearer token |
| 404 | 2 | workflow, node type, or HIL item not found (includes cross-profile lookups) |
| 500 | 1 | unclassified engine/store error |

No endpoint ever returns a generic 500 for a condition the CLI classifies
more specifically — this repo prefers honest, mapped statuses (see the
README's Feature Highlights on `SUCCESS_WITH_ERRORS` runs) over collapsing
everything to 200/500.

### Agent mode: a scoped token instead of the CLI

A coding agent that should not run `monoagentcli` as the user runs in the OS sandbox
(`agent-mode sandbox --runtime bwrap|seatbelt|claude-code`) and calls this API with a scoped token
(`agent-mode token create --scope read|write|run`, `agent-mode env`, `token audit`; SECURITY.md
"Agent mode" has the full model). A token (`mat-…`, 24h by default, SHA-256 at rest, bound to one
profile) is classed per route; the class is declared where the route is registered
(`registrar.scoped` in `internal/httpapi/server.go`: there is no way to register a route without
one, and `TestEveryRouteIsClassified` fails for one that is missing from the scope matrix
`scopeRoutes`, is a GET above `read`, is a write at `read`, or bypasses the registrar). Every call
made with a token is audited before the handler runs, refused ones too.

Data routes for agent mode (`internal/httpapi/handlers_agent_data.go`; the profile is the token's):

| Route | Scope | Notes |
|---|---|---|
| `GET /profiles/{p}/documents`, `/documents/{id}`, `/documents/{id}/tags` | read | no file path, capture dir or index error; `?tag=` (≤5), `?limit=` ≤200, `?offset=` |
| `GET /profiles/{p}/people`, `/people/{id}` | read | `chat.ListPeople` / `chat.GetPerson`, the code behind `person_list` / `person_get`; each text ≤4,096 characters, an answer ≤~64 K |
| `GET /profiles/{p}/tasks`, `/tasks/{id}`, `/tasks/next` | read | `internal/tasks` read as `agent:httpapi` (Inbox hidden, also by `?status=inbox` or number, unless `AgentAccess.View`); views from `internal/taskview`, shared with the MCP task tools |
| `POST /profiles/{p}/documents/{id}/tags`, `DELETE …/tags/{tag}` | write | registered only with `--allow-mutations`; name ≤64 characters, ≤10 tags per document, no new tag past 500 per profile (`doctags.AddLimited`, one `BEGIN IMMEDIATE` transaction) |

Rules for a new data route: reuse the CLI/MCP read function (export it; do not copy its query);
take the profile from `profileOf(r)` only; page it (`pageParams`) and cap the output; refuse unknown
query parameters (`paramsOnly`) and validate ids (`validID`); never return a path or a credential
column (add a canary to `TestResponsesHoldNoPathAndNoSecret`); add it to `openapi.yaml` (checked by
`TestOpenAPIHasEveryRoute` and the "Validate HTTP API OpenAPI spec" job, which runs
`npx @redocly/cli@2.49.0 lint internal/httpapi/openapi.yaml`) and to `scopeRoutes`.

### OpenAI-compatible API (`/v1`)

The same `httpapi` and `daemon` processes also serve standard OpenAI-style
endpoints over the agent runtimes installed on the machine (claude, codex,
antigravity, …), so any OpenAI SDK or tool works with just a `base_url` and
a key. It lives in `internal/openaiapi/`; the spec is
`docs/mastermind/specs/2026-10-01-openai-compatible-api-design.md`.

- **Endpoints.** `GET /v1/models`, `GET /v1/models/{id}`,
  `POST /v1/chat/completions` (JSON, or `"stream": true` for server-sent
  events) and `POST /v1/images/generations` (see **Images** below). Model ids
  are `<runtime>/<model>` (`claude/sonnet`,
  `codex/gpt-6-astra`; each runtime's own list decides, so read
  `GET /v1/models`); a bare runtime (`codex`) is its default model and
  `agy` is accepted for `antigravity`. Sampling parameters are accepted and
  ignored, because `agent exec` has none. These are rejected with 400
  `unsupported_parameter`: `n` above 1, `logprobs: true`, an `audio` object, a
  non-empty `functions`, a `function_call` other than `"none"` and `function`
  messages (declare functions with `tools`, see **Tool calling** below),
  content parts that are neither text nor a picture (audio, files) and a
  `response_format` other than `text` or `json_object`.
- **Pictures in.** A user message may carry `image_url` parts with a
  `data:image/(png|jpeg|gif|webp);base64,…` URL (or `image` parts with base64
  `data` and `media_type`) for `claude/*`, `codex/*` and `antigravity/*`
  models, and for the `pi/openrouter/*`, `pi-rpc/openrouter/*` and
  `opencode/openrouter/*` models: at most 4 of 1.5 MiB each, nothing is downloaded, and the files are
  removed with the turn. A claude turn gains no tool or file access from it
  (the picture is part of the message), and takes at most 8000 pixels a side.
  The OpenRouter ones need a monomind with `agent-exec-attach-images`, which
  puts the picture in the message and adds no tool or access; a model without
  image input answers 400.
  A confined (read-only) antigravity model, every other runtime or model, `auto`
  and a request with tools answer 400. `GET /v1/models` does not list picture input:
  the `image` capability means image generation.
- **The `auto` model.** `"model": "auto"` lets [Jev](#decision-models-jev)
  pick, per request, among the models the listener serves (a `--context` key:
  among those its own cap allows). It is the `api_auto` Jev surface: off until
  `monoagentcli --profile <id> jev enable api_auto` on the key's profile, which also needs
  a decision provider for that surface that can be used: for TypeSafe (the
  default) the machine-wide Jev key (`jev key set`, or `TYPESAFE_API_KEY` in the server's
  environment, which the gateway blanks in its agent turns); for another
  provider its own vault key, or none for a keyless one (a server on this
  computer). Without them
  `auto` is not listed and answers 404 `model_not_found` naming what is
  missing (`api models` and `api status` say it too, and that a key from the
  environment is that shell's). It is listed after the concrete models, so a
  client that takes the first model is not moved to it. What is sent to the
  `api_auto` surface's decision provider (TypeSafe by default): the first 4,000 characters of the last user message (of an image
  request, its prompt) and each
  candidate's name, description and validated cost and latency, never the
  system prompt, earlier turns, the profile's knowledge or a key. Jev only
  picks among options the code lists: the models the policy allows within
  `--auto-confinement` (`MONOAGENT_API_AUTO_CONFINEMENT`), which is `chat-only`
  unless the operator raised it, because a prompt can steer which model Jev
  picks and its author need not hold the key. It never goes above the
  listener's policy or a context key's cap, and a model the client names itself
  is not affected; `api models` shows what auto may pick (`auto_allowed` per
  model, `auto.candidates`, `auto.held_back`). A failure, a timeout
  (8 seconds, key lookup included), an answer that is not an option, an
  answer with no probability (`none`: Jev did not decide, which does not
  count toward the pause below) or a
  probability under the surface's threshold (default 0, set it with `jev
  enable api_auto --threshold`; for a sampled answer lowered to what a
  unanimous one reads) uses a rule instead: of the validated models
  the most confined, then the cheapest, then the fastest, and with none
  validated a runtime's default model, claude first. Three questions in a row
  with no answer stop a profile's questions for 30 seconds (then one question
  probes whether Jev is back), so an outage does not cost every request its 8
  seconds: the rule decides meanwhile, and the log says when. The response names the
  pick in `model` and `X-Monoagent-Model`, and who chose in
  `X-Monoagent-Auto` (`jev` or `rule`; `rule` also when there was only one
  model to pick and Jev was not asked). A question to Jev is recorded under
  `api_auto` in `jev usage`, and the server's log line has `auto=jev|rule` and
  never the prompt.
- **Auth is a per-profile API key** (`sk-ma-…`), never the legacy token above.
  `monoagentcli --profile <id> api key create --name <n> [--context]` prints the key once and
  stores only its SHA-256, so it needs no vault and no keyring and works on a
  headless server. A key belongs to one profile: its requests run as that
  profile, in that profile's folder, and nothing of another profile's is
  looked up for them (what a runtime can read on the machine is set by its
  confinement class, below). `--context` adds excerpts of that profile's own
  knowledge (documents and captures) to the prompt, otherwise the key reaches
  a plain model. A
  context key is served only by chat-only models unless the operator raises
  `--context-confinement` (`MONOAGENT_API_CONTEXT_CONFINEMENT`), because the
  excerpts include captured web pages nobody vetted.
  `api key list|show|update|revoke`, `api models` and `api status` complete
  the group (all take `--json`; exit 2 not found, 3 invalid input).
  `api key list --all-profiles` is the one command that spans profiles
  (metadata only). `api models` evaluates this shell's flags, environment and
  saved settings (see **Server settings**), not a running server; `api status`
  reports what a running daemon applies.
  `monoagentcli mcp` serves the same key management, the model list, the status
  and the server's settings as tools for its own profile, with no
  `--all-profiles`: `api_key_list`, `api_models_list`, `api_status` and
  `api_config_get`, and with `--allow-mutations` `api_config_set`,
  `api_config_apply` and `api_auto_set`, plus `api_key_create`,
  `api_key_update` and `api_key_revoke`, which refuse every call (see
  [MCP server](#mcp-server): only the user manages keys; a change of the
  settings that makes the server reach further, or the auto model switched on, needs the operator's
  `--allow-api-exposure`; `--api-only` serves a model these tools and no other).
  `org teardown-profile` revokes a profile's keys. A key never opens the
  legacy routes, and the legacy token never opens `/v1`. Revoking applies to
  the next request: a turn already running finishes, within its timeout.
- **Isolation.** Every request is one `monomind agent exec` turn in a slot
  folder of its profile, `~/.monoagent/workspaces/api/p-<hash>/slot-N`
  (`<hash>` is a hash of the profile id; never the profile's own folder;
  emptied before and after every turn), with no tools (but the functions a
  request declares, see **Tool calling**), no settings and the
  workspace-write (or read-only) sandbox where the runtime has one. The folders are fixed
  because agent CLIs keep per-folder session state that a folder per request
  would pile up, and per profile so that state is never shared between
  profiles. Requests are stateless. A folder that cannot be emptied (a tree
  deeper than 100 levels, or one that takes more than 30 seconds to empty,
  say), or that a turn replaced with a link, is moved
  to `~/.monoagent/workspaces/api/.quarantine` and replaced by an empty one, and
  the log says where: delete it when you like. A turn's prompt files live in a
  private (mode 0700) folder under `~/.monoagent/workspaces/api/.tmp` until it
  ends, and its own temp directory (`TMPDIR`, `TMP`, `TEMP`) is a folder inside
  its working folder, emptied with it. Only one process per home serves `/v1` at a time, because the slot
  folders are emptied around every turn. A second `httpapi` serves its other
  routes without `/v1` and says why (`httpapi --v1-addr` exits), a second
  `daemon` is refused outright (one daemon per home), and a process that
  cannot build the API at all (its folders are not writable) does what one
  that finds them taken does. A listener that cannot bind never keeps the
  folders.
- **Confinement.** A runtime's class is `chat-only` (claude: monomind's
  allow-list gate is the only tool gate), `sandboxed` (codex under
  `workspace-write`: writes confined to the turn's folder and the system temp
  directory, reads and the runtime's own MCP tools open; or a runtime such as
  antigravity under `read-only` when monomind advertises a non-rule-based
  `read-only` mode) or `unconfined` (hermes, or any runtime whose sandbox
  monomind cannot vouch for: its native tools run as the OS user). `api models`
  shows each model's class, and a successful non-streaming response's
  `X-Monoagent-Sandbox` header how monomind sandboxed the turn (`sandboxed`,
  `scoped`, `unsupported`, `awaiting-monomind`, `needs-monomind` or `off`; a
  stream has none).
  `--confinement chat-only|sandboxed|any` (`MONOAGENT_API_CONFINEMENT`) is the
  strongest class the process serves, one value for all its listeners (unset,
  a loopback listener allows `any` and a network one `chat-only`); a model
  above it is unlisted, `GET /v1/models/{id}` answers 404 for it and a
  completion that names it gets 403 `policy_denied`.
  `--context-confinement chat-only|sandboxed|any`
  (`MONOAGENT_API_CONTEXT_CONFINEMENT`, default `chat-only`) is the strongest
  class a key created with `--context` may use, never above the listener's.
  `--auto-confinement chat-only|sandboxed|any` (`MONOAGENT_API_AUTO_CONFINEMENT`,
  default `chat-only`) is the strongest class the `auto` model may pick, never
  above the listener's or a context key's. A request that declares tools changes
  none of this, except that a key created with `--context` is refused tools (403
  `policy_denied`, before anything starts, naming `--context-confinement`, or
  `--confinement` when the listener is chat-only, since the key is held to the
  lower of the two, or both when both are) unless that cap is above chat-only; its
  codex leg runs read-only (**Tool calling**).
- **Images.** `POST /v1/images/generations` takes `{model, prompt, n, size,
  response_format}` and answers `{"created":…,"data":[{"b64_json":…}]}`: base64
  only, so `response_format: "url"` is 400 `unsupported_parameter`, as is
  `stream: true`. `n` is 1 to 4 (default 1; a runtime that saves fewer still
  answers with what it saved, at least one), `size` is `auto` or `WxH` with each
  side from 64 to 8192 and reaches the prompt only in that form, `quality`,
  `style`, `output_format`, `background` and `user` are accepted and ignored, and
  the body is capped at 64 KiB. Which runtimes make images is configuration, not
  knowledge of any CLI, because monomind does not report image output:
  `MONOAGENT_API_IMAGE_RUNTIMES`, default `codex,antigravity`; `none` switches
  image generation off (no model has the capability, and a request without a
  model or for `auto` is 404 `model_not_found` and one naming a model 400
  `invalid_value`, each saying it is switched off). `model` is
  `<runtime>/<model>`, a runtime of that list, `auto`, or missing, which means
  the first installed runtime of the list that the policy allows. A model that
  cannot make images is 400 `invalid_value` (a runtime of the list that runs as
  chat-only cannot, so it is not one; the message names the runtimes whose models
  the key may use that can, or says that none can) and an unknown one 404. When
  no runtime of the list can make images a request without a model is a 404 that
  says why for each: not installed, or installed but chat-only; the server logs the
  same once, with the first list of models it loads. `GET /v1/models`
  gives `"capabilities":["text","image"]` to the models that can, and
  `api models --json` (and the MCP tool `api_models_list`, which is its document)
  the same per model, `api models` also as an IMAGES column of its table, read
  from this shell's `MONOAGENT_API_IMAGE_RUNTIMES`, else the saved
  `image_runtimes` (the tool reads its own server's, and then the saved one).
  The runtime has to write the file, so
  the model must run as `sandboxed` or `unconfined`: under `--confinement
  chat-only`, or for a `--context` key held to chat-only, a request without a
  model is 403 `policy_denied` saying to raise `--confinement` (and
  `--context-confinement` for such a key), and one naming a model above the
  policy is 403 as for chat. No knowledge excerpts are added to an image
  request, only the cap applies. The turn is a chat turn (slot folder, private
  temp directory, no tools, no settings, the sandbox required for a `sandboxed`
  model) with a fixed system prompt: generate each image with your own built-in
  image capability, do not draw it programmatically, save each file in the
  folder `./out-<16 random characters>/`, which exists already in the working
  folder and is new for every turn (copy it there if your tool saves elsewhere,
  save nothing anywhere else), reply with the file names, reply `NO_IMAGE_TOOL`
  on a line of its own if you cannot. The prompt is the request's
  `prompt` plus "Create N distinct images." (n above 1) and "Preferred size:
  WxH.". After the turn, and before the slot folder is emptied, the gateway
  reads the files at the top of that output folder, and of nothing else, that
  are PNG, JPEG, WebP or GIF by their first bytes, at most 20 MiB each, the first
  `n` by name. A file the runtime saved anywhere else in its working folder is not
  returned, however it is named: a process an earlier turn left running keeps
  writing where it wrote, and only the folder the next turn was told is read. The
  log counts such files as outside the turn's folder, and a turn whose
  runtime ignored the folder is a 502. The gateway runs as the OS user outside
  the runtime's sandbox, so it never follows a link (a runtime could plant one to
  any image on the disk), never opens a FIFO or a device, ignores folders and goes
  through the folder's own handle, like the emptying. It reads only the first 12
  bytes of a file that is no image, looks at no more than 64 entries (the first 64
  the system lists, so "the first `n` by name" is among those) and gives up
  after a minute or when the client has left. `NO_IMAGE_TOOL` as a line of its
  own in the reply, with no image in the folder, is 400
  `image_generation_unsupported` (a reply that only mentions it is not, and an
  image wins over it); no image is 502 `image_generation_failed` with the
  runtime's reply (300 characters, one line) in the message, and the log says what
  was left out by reason and count, never by name, for a success too. The
  response is written as the images are encoded, the slot is given back as soon
  as the turn is over, and a client has two minutes to read the body. In the
  probes and live checks of 2026-10-01 and 2026-10-02 a turn took 40 to 105 s
  (codex 105 s, antigravity 75 s) and about 40,000 input tokens, on the
  runtime's account (codex and antigravity report no cost). `"model": "auto"` has Jev pick among the image models `auto` may pick:
  image runtimes are `sandboxed` or `unconfined`, so with `--auto-confinement`
  at its default `chat-only` there are none and it answers 404 `model_not_found`
  saying what to raise (`--auto-confinement`, or the confinement flags when the
  key could not use an image model at all); raised to `sandboxed` at least, it
  picks among them (`X-Monoagent-Auto` as for chat), and sends the `api_auto`
  surface's decision provider (TypeSafe by default) the first 4,000
  characters of the image prompt. The `auto` model object lists `image` among its
  capabilities only when it has image candidates.
- **Tool calling.** `tools`, `tool_choice`, `tool_calls` and `tool` messages
  work on `POST /v1/chat/completions`, streaming and not, so a client that runs
  its own tools (a coding assistant, an SDK tool loop) can use the runtimes.
  They are served on `claude` and `codex` (`MONOAGENT_API_TOOL_RUNTIMES`,
  default `claude,codex`: antigravity called its own tools instead of the
  declared one in the spike, so any other runtime, and a model of a listed one
  that monomind cannot run read-only (see below), is 400 `unsupported_parameter`
  on `tools` before anything starts; `GET /v1/models` gives `"tools"` among the
  capabilities of the models that serve them (not to a key created with
  `--context` while `--context-confinement` is chat-only, which a request with
  tools is refused for), and `api models --json` the same,
  per model, with `api models` also as a TOOLS column of its table and the MCP
  tool `api_models_list`, which is that document, from its own server's
  `MONOAGENT_API_TOOL_RUNTIMES`, else the saved `tool_runtimes` (the shell's
  likewise); `none` switches tool calling off: no model has
  the capability, a request that declares tools is 400 `unsupported_parameter`
  saying it is switched off, `auto` has nothing to pick for one, and the server
  logs it once at start).
  A request declares up to 128 `tools` of type `function` (a name of 1 to 64
  characters of `[A-Za-z0-9_-]`, unique, where a name of 55 or more is known to
  monomind and to the model by an alias of 54 characters (its first 45, an
  underscore and 8 hex digits of its SHA-256) and the client sees its own name
  everywhere, an alias that collides with another name being a 400; a `description` of at most 16 KiB;
  `parameters`, a JSON schema object of at most 64 KiB whose `type` is `object`,
  whose `properties` is an object of schemas and whose `required` is a list of
  strings; `strict` is accepted and ignored),
  a `tool_choice` (`none` passes no tools, `auto`, `required`, or a named
  function: the last two are a best-effort instruction in the system prompt)
  and `parallel_tool_calls` (accepted and treated as false). monomind keeps only
  the top-level properties of a schema, and of a property only its type and an
  enum of strings (any other enum there rejects every call), so the arguments of
  a root `anyOf`, `oneOf` or `allOf`, of a local `$ref`, of an `if`, `then` or
  `else`, of what `dependentSchemas`, `dependencies` and `dependentRequired` ask
  for and of a `const` or an `enum` of objects are named at the top level too
  (optional where the schema lets a call do without them, and as any value where only a branch that may not apply defines
  them: monomind rejects a call that does not match the type or the enum it was
  told of, so they come only from what holds for every call; without naming them
  monomind drops every one and the client gets `{}`),
  the whole schema is also folded into the tool's description, and an enum that
  is not a list of strings is left out of what monomind gets, not refused. A
  schema that names no property and allows free-form keys
  (`additionalProperties` or `unevaluatedProperties` true or a schema,
  `patternProperties`), or whose references cannot be followed (`$dynamicRef`, a
  `$ref` that is not local or leads nowhere), or whose `const` or
  `enum` (the root's, an `allOf`'s or a `$ref`'s that applies) holds a value that
  is not an object (the arguments of a call are one), or that nests more
  than 8 levels deep or holds more than 2000 schemas, or functions whose schemas
  together take more than 100,000 steps to read (a step is a schema read, a reference followed, a property or a listed name met, an enum entry compared,
  each time it is done; a reference is read once however it is spelled, so the
  cost is bounded by the request), is 400
  `invalid_value` on `tools[i].function.parameters`, while the tools are passed
  (`internal/openaiapi/tools_hoist.go`). `tool_choice` `none` passes no tools, so
  no argument is named and none of those naming refusals applies; the declaration
  is checked whatever the choice (`validateTools`, `inspectParams` and
  `validateToolMessages`, 400 `invalid_value` on the parameter: more than 128 functions; a tool that is not an object; a name that is not 1 to
  64 characters of `[A-Za-z0-9_-]`, one declared twice, or an alias that is
  another function's name (a name of 55 or more reaches the model as an alias of
  54, and you always see your own); a `description` of more than 16 KiB;
  `parameters` of more than 64 KiB, that are not a JSON schema object, whose
  root `type` is not `object`, whose `properties` is not an object or holds a
  property that is not a schema, or whose `required` is not a list of strings; a
  `tool_choice` that is not `none`, `auto`, `required` or a function, or that
  names a function that is not declared; and in the conversation more than 64
  calls in one message, a call with an id of no characters or of more than 128
  bytes, a call whose name is not printable ASCII without `[ ] < > & ' "` or a
  backtick, a call whose `arguments` is not a string, a result of more than 256
  KiB, and a tool message that answers no call of an earlier assistant message;
  with other codes, 400 `unsupported_parameter` for a tool or a call of a type
  other than `function`, a `tool_choice` of another type, and a `tool_choice`
  that forces a call when no tools are declared; 400
  `missing_required_parameter` for a tool with no `function`, a `tool_choice`
  that names no function, and a tool message with no `tool_call_id`). **A
  response carries one call.** The turn (a leg) ends at the model's first call:
  it is cancelled there (monomind's cancel frame; for codex also SIGTERM to the
  process group; a group kill only if monomind has not exited within its grace,
  and none once it has), and the answer is a message with one
  `tool_calls` entry (`id` `call_<random>`, `type` `function`, `function`
  `{name, arguments}` with `arguments` a string of JSON) and
  `finish_reason: "tool_calls"`, `content` null or what the model said before the
  call, and no `usage`; streamed, a chunk with the call's `index`, `id`, `type`
  and `name` and empty `arguments`, a chunk with the arguments, a chunk that
  finishes with `tool_calls`, then `[DONE]`. The model asks for the other calls
  of a batch in the next round, which costs a round (two calls in one leg
  resumed with both results worked once in three on claude). The client runs the
  call and sends the conversation again with an assistant message carrying the
  `tool_calls` (its `content` may be null) and a `role: "tool"` message with the
  `tool_call_id` (it must answer a call of an earlier assistant message) and the
  result (text, at most 256 KiB), and the next leg answers or calls again. A
  leg that calls nothing is an ordinary answer. No process waits for the
  result and no slot is held meanwhile; a leg is a turn like any other (slot,
  timeout, cleanup). The follow-up **resumes** the runtime's own session when
  the leg that made the call left a record that fits: single-use, in memory (a
  restart loses them), ten minutes, 1,024 in all and 64 per key, holding ids
  and names and hashes, never the arguments or the result. It must be the same
  key and profile, model, function (with the arguments the model gave the call,
  compared as a hash of a canonical form of what the JSON says: the keys of every
  object in order, each string written one way (a character as itself or as an
  escape, `<` as itself or as its JSON escape, `/` as itself or as `\/`), no
  spacing, and each number as it was written; so a client that stores its history
  and writes the arguments again, with the keys in another order or other
  escapes, still resumes, while one that changed a value, a number (`1.0` is not
  `1`), the order of an array or the normalisation of a string gets a replay;
  text that is not JSON is compared as it is, trimmed; the arguments of the
  earlier calls of the conversation are compared the same way) and declared
  tools, the conversation before
  the call must be the one the session saw (a hash of the messages, and for
  codex also the system prompt among them, the tool choice and the response
  format: a client that edits or compacts its history gets a replay, and one that
  changes its system prompt gets one on codex, whose resumed thread keeps the
  first leg's; claude's resumed leg is given the system prompt, the tool choice
  and the response format again, so for claude only the user, assistant and tool
  messages count),
  the result must answer that one call, and nothing but user messages may follow
  it; otherwise, and when the runtime cannot continue the session (an error of
  its own before it said or called anything or ran a tool of its own: claude's
  `No conversation found` and codex's `no rollout found` both end that way
  within a few seconds, and no wording is matched), the transcript is
  **replayed** in a new turn with the tools declared again, which always works.
  A resume that fails before the model ran (nothing said or called, and no tool
  of the runtime's own that monomind did not deny) for a rate limit, the quota,
  a budget or a sign-in gives its record back with the expiry it had, so the retry
  resumes while the ten minutes of the leg last. A tool of
  the runtime's own that ran (codex using one of the user's own MCP servers) is
  never run again by either: its leg is neither replayed nor given back. The system prompt of a resumed claude leg says that the
  caller ran the call and that its result is real: cancelling a leg at its call
  makes the claude CLI write a rejected result and an interrupt marker into the
  session, and a model that read them distrusted the result (0 of 3 with the
  note in the user message, 3 of 3 in the system prompt). codex's runner passes
  no system prompt on a resumed thread, so codex is not told; it did not need
  it (it distrusted 0 of 18 results). For the same reason the conversation hash
  of a codex leg includes the system prompt and the tool choice: a client that
  sends `required` or a named function in one round and `auto` in the next gets a
  replay each round (on claude it does not: the resumed leg is told the new
  choice). A result is fenced in
  the prompt (`<function_result>`), with the fence's tags and any line that
  would open a turn of the transcript defanged, reading the text as a model does
  (every kind of line break ends a line, whatever renders as nothing is not
  there, look-alikes of ASCII are ASCII by NFKD, a letter with a diacritic is the
  letter and Unicode tag characters (U+E0000 to U+E007F) are their ASCII twins,
  case does not matter; a match is neutralised in place and nothing else changes,
  CRLF included. A marker is a role word in brackets at the start of a line or
  `[tool NAME (ID)]`, so `[tool.poetry]`, `[User guide](url)` and
  `[tool for tool in tools]` are text; the fence's tag spelled with an underscore
  is a tag anywhere, the spellings without one only as a closing tag where the
  name ends: `internal/openaiapi/tools_defang.go`; the fence is the defence, this
  a second layer). The arguments of a call that the client
  sends back are rendered as compact JSON, or defanged like a result when they
  are not JSON, and the name of such a call must be printable ASCII without
  `[ ] < > & ' "` or a backtick (400 `invalid_value`, naming the parameter, never
  the value), while an id that is not (1 to 128 bytes of anything) is shown as
  `call_1`, `call_2`, ... in order of appearance (`labelCalls`; the follow-up
  replays, only the gateway's own id resumes). monomind rejects a call whose top-level
  types, string enums or required names do not match what it was told of the
  schema: it never comes back (the model retries, and after monomind's round cap
  of 10 the client gets 200 with the cap's text and `finish_reason: "length"`);
  what monomind cannot see (nested properties, items, patterns, formats, ranges,
  lengths) is returned as the model wrote it and counted in the log when it does
  not match, and the client decides. A
  resumed leg can ask for the same call again instead of using the result (1 of
  19 single-result claude legs in the spike, 0 of 18 on codex), and codex repeats
  an identical call two or three times within a leg (the leg ends at the first
  and ignores the repeats): nothing detects either, so a client whose tools have
  side effects should make them idempotent. That is reliability, not security.
  With `tool_choice: "none"`, or tool history and
  no `tools`, the turn is a plain one and earlier rounds are text in its
  transcript. Declaring tools changes no confinement field or policy check, and
  no tool leg runs without monomind's sandbox: every leg, a chat-only claude's
  too, is started with the sandbox required, because under it monomind lets only
  the prefixed names (`mcp__org__<name>`) of the declared functions through,
  while without it a function called `Bash` would open claude's own Bash. A leg
  whose sandbox cannot be applied is 403 `policy_denied` with nothing run, and a
  model has the `tools` capability only where it can be (monomind's
  `agent-exec-sandbox` and the `workspace-write` mode in the runtime's scan
  entry; otherwise a request with tools is 400 `unsupported_parameter`). claude's
  own tools stay denied by monomind. codex's would stay in play and
  pull the model away from the declared ones (31 of 31 native attempts in the
  spike, and the declared tool used 0 of 4 times), so a codex leg runs with
  `--access read`, which monomind turns into a read-only sandbox (its start
  event says `native_sandbox: read-only`, still `sandboxed`; `sandbox_applied`
  in it only echoes the sandbox the gateway requested, and a write probe found
  the environment read-only): it cannot write files, reads and the runtime's own
  MCP servers stay open. A runtime that
  monomind cannot run read-only is not served. `auto` with tools picks among the
  models that serve them within `--auto-confinement`; none is a 404
  `model_not_found` that says what to raise. The log line adds
  `tools=<n> leg=first|resume|replay` (and `badargs=1`), never a name, an
  argument or a result. Tool results are untrusted data (fenced in the prompt,
  but a model can still follow what is in them), and the agent CLIs' own session
  stores keep the arguments and results of a leg: see
  [SECURITY.md](SECURITY.md#openai-compatible-api-surface).
- **Exposure.** `/v1` is mounted on the main HTTP API listener only while it
  is loopback (default `127.0.0.1:9322`, where every runtime is allowed
  unless `--confinement` says otherwise). To serve it
  beyond the machine, give it its own listener with `--v1-addr`
  (`MONOAGENT_API_V1_ADDR`) on `httpapi` or `daemon`: it serves only `/v1` and
  `/health`, is TLS only off-loopback (`MONOAGENT_API_TLS_CERT`/`_KEY`, else a
  self-signed certificate cached under `~/.monoagent/api-tls/` that remote
  clients must trust explicitly) and defaults to `--confinement chat-only`.
  With the two certificate variables set, the listener speaks TLS on a
  loopback bind too: unset them for a proxy that forwards plain HTTP. Behind
  a reverse proxy the bind is loopback, so set `--confinement` explicitly.
  `httpapi` exits when the dedicated listener cannot start (a bad
  certificate, a port in use); `daemon` only prints a warning and keeps
  running without it, so check `api status`, which says when the daemon
  reports no dedicated listener, and which scheme each listener that answers
  speaks (`scheme`, `http` or `https`, in `--json`, absent for one that does not
  answer; `serves /v1 over https` in the text): the address does not tell a
  dedicated loopback listener that has a certificate from one that has not. Read
  [SECURITY.md](SECURITY.md#openai-compatible-api-surface) before exposing it.
- **When the answer is sent.** A chat turn that ends well is answered when
  monomind reports it done, without waiting for its process to exit. The turn
  keeps its slot and folders until the process is gone (one still there 15
  seconds later is stopped), and a request that only lacks such a slot waits for
  it instead of getting the 429. A failure after the answer is in the server log,
  under the request's id. Failed, cancelled and timed-out turns, a leg that ends
  at a tool call and image requests are answered after the process has exited.
- **Limits.** 2 MiB request body (64 KiB for an image request), 4 concurrent turns (`--max-concurrent`,
  `MONOAGENT_API_MAX_CONCURRENT`; a full server answers 429 with
  `Retry-After: 2`), a 10 minute turn timeout (`MONOAGENT_API_TURN_TIMEOUT`)
  and no CORS. The errors of the four routes use the OpenAI shape
  `{"error":{"message","type","param","code"}}` and carry an `X-Request-Id`;
  a path or method the API does not have gets Go's plain-text 404 or 405.
  The server logs one line per chat completion, per image request and per failed authentication
  (and per failure to list models or to search a context key's knowledge,
  among others), and never a prompt, an answer, a tool name, argument or
  result, or a key. Stopping the server
  answers a turn in flight with a 503 the client can retry.
- **Server settings.** The settings a server reads at start can be saved in the
  database, so that a daemon the login service starts (which has no flags and
  not this shell's environment) has them: `monoagentcli api config
  show|set|unset`. There are ten, named by the keys of `api config show --json`:
  `v1_addr`, `tls_cert_file`, `tls_key_file`, `confinement`,
  `context_confinement`, `auto_confinement`, `max_concurrent`, `turn_timeout`,
  `image_runtimes` and `tool_runtimes`. `set` takes the flags the server has
  (`--v1-addr`, `--confinement`, `--context-confinement`, `--auto-confinement`,
  `--max-concurrent`) and `--tls-cert-file`, `--tls-key-file`, `--turn-timeout`,
  `--image-runtimes` and `--tool-runtimes`, which `httpapi` and `daemon` do not
  have (the environment is the only way to give those at a start); it changes
  only the settings it is given, and `unset` takes keys (or a flag's spelling,
  `v1-addr`) or `--all`. A value has the syntax of its environment variable and
  is refused where the flag or the variable would be (exit 3, naming the
  setting; `internal/openaiapi` owns the rules, `internal/apiconfig` the
  document), and an empty one is refused (use `unset`). The saved layer is
  stricter than the flags and the environment in two ways, because it outlives
  the process that wrote it and is shown to people and to models: no value may
  contain a control character, and a TLS file is an absolute path (a service
  starts in another folder, and nothing expands a `~`). What is accepted is
  stored in a canonical spelling (`900s` as `15m`, `agy, Codex` as
  `antigravity,codex`). Per setting the order is **flag, then environment
  variable, then saved, then default**; the two TLS files are one setting (if
  either variable is set, both come from the environment, and one without the
  other is an error there, as before). `newAPIRuntime`, `api models` and
  `api status` read all of it through `internal/apiconfig`, so what they say is
  what a server started now would do. The saved settings are one JSON row
  (`{"v":1, ...}`, key `api_gateway_config`) of the existing `settings` table,
  machine-wide like the daemon and not per profile, so a `--db-path` other than
  the default edits a database that the login service's daemon does not read.
  Every change is one `BEGIN IMMEDIATE` read-modify-write, so two writers never
  lose each other's change; a
  field this binary does not know is kept when the row is written, and a row in
  a higher format (`v`) is refused and never rewritten.
- **Applying a change, and where a setting stands.** A server reads the saved
  settings when it starts and never while it runs (the policy is bound to each
  listener when it is mounted). `monoagentcli daemon restart` restarts the
  daemon through the auto-start service it is registered as (`launchctl
  kickstart -k`, `systemctl --user restart`, the Windows Scheduled Task's end and
  run; see `daemon install`), and says first, on stderr, that this interrupts
  what the daemon is running (workflows, org runs). A daemon that is not
  registered cannot be restarted by it (exit 3: stop it and start it again, or
  `daemon install`); one started by hand while the service is registered has to
  be stopped first. `--json` prints `{"restarted":true,"via":"launchd"}` (`via`
  is `launchd`, `systemd` or `schtasks`). The running daemon records the
  effective value and the source (`flag`, `env`, `saved` or `default`) of every
  setting in its heartbeat (`api_settings`), and `api config show` gives each
  setting a `state` from it: `applied` (the daemon runs the saved value, or the
  default where none is saved, and a start now would resolve that),
  `pending_restart` (a start now would resolve something else), `overridden`
  (the daemon was given a flag or a variable of its own, so a saved value has no
  effect until that is removed, whether or not one is saved), `not_serving`
  (only for `v1_addr` and the two TLS files: the daemon took the value, and it
  is what a start now would resolve, but the dedicated listener they describe is
  not up, because it could not bind the address or load the certificate: its log
  says which, and a restart does not cure it until the setting is corrected),
  `not_running` or `unknown` (a daemon that predates the report). The state ignores this shell's
  environment, which a login service does not read; `effective` and `source`
  are what a server started from this shell would use. `restart_needed` is true
  when a setting is `pending_restart`, and `daemon.autostart` says whether
  `daemon restart` can restart the daemon.
- **The exposure gate.** A change that makes the server reach further than it
  did needs `--yes`: without it `set` and `unset` exit 3 with the reasons, on a
  terminal too (there is no prompt), and `--dry-run` says what a change would do,
  the reasons included, and saves nothing. With `--json` they print the
  `show` document of the state after the change plus `applied`, `changed` (keys)
  and `widening` (a list of `{key, reason}`). The gate compares the effective
  policy of the two saved documents (`apiconfig.Widens`): a dedicated listener
  (`v1_addr`) whose bind reaches further than the saved one (the order is no
  listener or loopback, then one host beyond this machine, then every interface:
  so beyond this machine from none or loopback, another host, or every interface
  from one host; an empty host, `0.0.0.0` and `[::]` are every interface, and any
  host name other than `localhost` is a host, a name and its address being two;
  the port alone changes nothing); a higher class for
  `confinement`, `context_confinement` or `auto_confinement`, on the loopback
  kind of listener or on the kind beyond this machine (both are judged whether or
  not a `v1_addr` is saved, because the daemon's own environment may supply one:
  so raising `confinement` to `sandboxed` or `any` always needs `--yes`, and
  `chat-only` never does); a runtime list that gains a runtime the old effective
  list did not have (a runtime of the default list that a saved list left out
  counts when it comes back, as a class that rises back to its default does), or
  leaves `none`; and the removal of a saved row that cannot
  be read (below), which has a key of its own, `saved_settings`. Unsetting is
  judged the same way: removing
  a `confinement` of `chat-only`, an `image_runtimes` of `none` or of `codex`
  (which leaves antigravity out) gives the
  server more reach. Narrowing, `max_concurrent`, `turn_timeout` and the TLS
  files never need it, and a value that equals the default is not a change of
  the policy. A row that cannot be read (not a JSON object, a `v` that is not a
  whole number, a field of the wrong type) is invalid saved data the user can
  fix: `show`, `set`, `unset <setting>`, the server, `api models` and
  `api status` stop at it with exit 3 and one message that starts `the saved
  settings are damaged` (`apiconfig.DamagedMessage`) and names the repair, so a
  caller that has only the exit code and the last line of stderr (the app) can
  offer it: `api config unset --all --yes` removes the row and says so
  (`removed_unreadable_row` in `--json`, a note on stderr). It needs `--yes`, in
  the CLI and through `apiconfig.Apply` (`Change.Confirm`), because what the row
  limited cannot be told, so removing it may reach further than anything: the
  widening `saved_settings`, which a dry run reports and which is exit 3 without
  `--yes`. A row a newer `monoagentcli` wrote is exit 1, is not offered a reset
  and is never removed, by `unset --all --yes` either, because that would lose
  what it saved: use that version, or remove the row by hand
  (`apiconfig.RemoveRowSQL`, in the database the command opened). A failing
  database is never taken for damage. A value that fails its
  rule in a row somebody edited is listed under `problems` by `show`, stops the
  server, `api models` and `api status` (exit 3, naming the setting), is not
  looked at by a `set` that does not touch it, and is removed by `unset`. The
  daemon is the exception to "stops the server": it does more than serve the
  API, and a login service would start it again and again, so it does not stop
  with settings it cannot use. It starts without the OpenAI-compatible API (no
  `/v1` on its HTTP API listener, no dedicated listener, no settings in its
  heartbeat), says why on stderr and in its log with the way out, and runs
  everything else; a saved setting is never ignored to make the API start, since
  that would serve with the defaults a server that someone had limited, and a
  bad flag or variable of that start is still an error. `daemon restart` reads
  the saved settings (and opens the database) first and refuses, restarting
  nothing, with exit 3 and the same message when they cannot be used (exit 1 for
  a row in a newer format), since a restart would replace a daemon that serves
  the API with one that does not.
- **One surface each, as far as it goes today.** The aim of this phase is that
  every setting and action of the API can be done in the CLI (a headless
  server has nothing else), in MCP and in the desktop app, with the same
  behaviour, the same checks and the same words (the documents are built in
  `internal/apiconfig`, which the CLI only prints). Where each stands:

  | | CLI | MCP | Desktop |
  |---|---|---|---|
  | keys: create, list, revoke, context on/off | `api key` | `api_key_*` | yes |
  | key: rename | `api key update --name` | `api_key_update` | yes (Settings › the keys table) |
  | models, capabilities, what `auto` may pick | `api models` | `api_models_list` | yes (read-only) |
  | status: listeners, base URLs, scheme, confinement | `api status` | `api_status` | yes (read-only) |
  | `auto` on/off for the profile (Jev surface `api_auto`) | `jev enable api_auto` | `api_auto_set` (switching on needs the operator's `--allow-api-exposure` and `acknowledge_egress`) | yes (Settings › Jev) |
  | server settings: show | `api config show` | `api_config_get` | yes (Settings › Server settings) |
  | server settings: change and keep | `api config set`, `unset` | `api_config_set` (a change that reaches further needs the operator's `--allow-api-exposure`) | yes (Settings › Server settings) |
  | apply a change (restart the daemon) | `daemon restart` | `api_config_apply` | yes (Settings › Server settings) |
- **The exposure gate from MCP.** `api_config_set` calls the same
  `apiconfig.Apply`, with `Change.Confirm` set to the MCP server's
  `--allow-api-exposure` (or `MONOAGENT_MCP_ALLOW_API_EXPOSURE=1`), read when the
  server starts and never from an argument of the call: where the CLI has
  `--yes`, MCP has a switch that the operator sets and the model cannot, and a
  refused change saves nothing. The repair of a row that cannot be read stands
  behind it too: `api_config_set` with `unset: "all"` is refused without the
  flag (the reason `saved_settings`) and removes the row with it. Of the
  mutating tools `api_config_set` and, to switch the auto model on,
  `api_auto_set` have it (what leaves the machine is the operator's decision
  too); `api_config_apply` is held back by `--allow-mutations` alone, and
  `api_auto_set` also needs `acknowledge_egress`, which the
  caller sets: it makes what leaves the machine visible, and is not an access
  control. `api_models_list` reads the saved settings under the environment, as
  `api models` does.
- **Desktop app.** Settings › "OpenAI-compatible API" (after the Jev section,
  folded until opened, read again when Settings is shown again) runs the
  commands above through `wails-app/app_api.go`. It shows every listener that
  serves `/v1`, a network one never left out for a loopback one that answers:
  its base URL with a copy button (the scheme is the one `api status` saw
  answer, derived only for a listener that did not or a CLI that predates it;
  an address that is not a host name or IP address and a port gets no URL),
  whether it runs, "bound to loopback" or "network" (a proxy, tunnel or port
  forward on the machine can still expose a loopback one) and the confinement
  the running daemon reports, or that is assumed from the app's environment.
  The header says Network when any listener that serves `/v1` is bound beyond
  loopback. The selected profile's keys: create with a show-once panel (Escape
  does not close it, only Done: the key is not shown again), a context switch
  (turning it on asks first, since excerpts of the profile's documents reach the
  model's provider) and revoke after a confirmation. The models: their class,
  whether the policy of the first listener that answers `/v1` (the first listed
  when none does) serves them, and whether a context key and `auto` may use them. `auto` says what it picks among
  (with one model the rule uses it and Jev is not asked) and how many served
  models `--auto-confinement` holds back, or what it is missing, with a link to
  the Jev settings when that is where it is switched on (the `api_auto` surface,
  a Jev key or the surface's decision provider). A key is renamed in the keys table (`api key update --name`: the
  name and nothing else, never the context switch; Enter saves, Escape
  cancels).
  The folded "Server settings" block below the status (`wails-app/app_api_config.go`
  and `api/ApiConfigBlock.jsx`) has nine rows for the ten settings of `api config`
  (the two TLS files are one row, saved and removed together), each with its
  saved value (editable), what the running daemon
  started with and its source, and its state from `api config show` (applied,
  restart needed, overridden by the daemon's own flag or variable, daemon not
  running, unknown). Save and "Use the default" are `api config set` and
  `unset`, each in two calls: a dry run (`--dry-run`) that says what the change
  would do and whether it makes the server reach further, then the change
  itself, unconfirmed. When the CLI says it widens, a dialog lists its reasons as
  it worded them (Cancel is where the focus starts) and only its confirmation
  makes the second call with `--yes`. The app judges nothing itself: a value,
  what widens and each state are the CLI's to say, shown in the page's language
  for the rules the page knows and as the CLI said it, marked English,
  otherwise. It only trims the spaces around what is typed. A saved row the
  CLI cannot read (exit 3, "the saved settings are damaged") is shown as the
  CLI worded it with a "Reset the saved settings" button, a change that widens
  like the others (`unset --all --dry-run`, the dialog, then `--yes`), after
  which the status and the models are read again; a row in a newer format
  (exit 1) gets its message and no reset. A banner says when
  a restart is needed. When the daemon is registered for auto-start (`daemon.autostart`
  of the document) a button restarts it after a dialog (`daemon restart`: it
  interrupts workflows and org runs; nothing here claims a graceful stop), and
  the settings are read again after a moment, a few times, until the daemon
  runs what is saved; otherwise the banner shows the commands to run
  (`monoagentcli daemon` after stopping it, and `monoagentcli daemon install`)
  with a copy button. A setting whose dedicated listener the daemon could not
  bring up (`not_serving`, for `v1_addr` and the two TLS files only: the daemon
  took the saved value and its log says why) says "Listener not up" in its row
  and in the banner, which names the settings and says to correct them and
  restart (with the same button, or the same commands, as the restart banner),
  and a restart that ends with the daemon back and such a listener not up says so
  instead of that it runs the saved settings. A restart the CLI refuses for the
  saved settings (exit 3: a damaged row, a value that fails its rule) is shown
  as the CLI said it, and the settings are read again, which brings the reset for
  a damaged row; only the refusal that starts "the daemon is not registered for
  auto-start" shows the commands.

Walkthrough (curl, the Python and JavaScript SDKs, a headless Linux setup):
`examples/openai-api-quickstart.md`; paths and schemas:
`internal/httpapi/openapi.yaml`.

