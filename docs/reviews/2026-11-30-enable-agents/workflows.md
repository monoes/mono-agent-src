# Workflows and nodes: what would enable agents more

Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). All paths below are relative to it. Read only; nothing was built or run.

## Summary

1. Authoring is in good shape (schema-aware `validate` with hints, `workflow save`, MCP authoring tools, a very wide n8n converter). The weak half is **test and debug**: an agent cannot run the workflow it just built, and the single-node test does not behave like the engine.
2. The MCP server covers building but not the debugging loop (no cancel, retry, evaluate, versions, convert, or filtered execution read), and several tool descriptions and both skills send agents into refusals.
3. Smaller wins: cheaper execution reads, an expression tester, library discovery in the "find first" step, and a leaner `workflow generate` prompt.

## Findings (ranked)

### 1. An agent cannot test-run a workflow it built (inactive = not runnable)
- **Today:** a manual run requires `is_active`. An agent-written definition cannot be activated (needs the operator's approval). So build → validate → run stops at "run" for every new workflow, and for every template copy (`templates use` creates it inactive).
- **Evidence:** `internal/workflow/engine_run.go:332` (manual run refuses inactive); `internal/workflow/publish.go:31,780` and `internal/mcp/activate_gate_test.go:10-28` (agent activation refused); `internal/cli/workflowtemplates/templates.go:153` (copies start inactive); `internal/cli/workflowrun/run.go:338` (hint says "activate it first", which the agent cannot do).
- **Not a security check in itself:** the org-tool path already runs inactive workflows (`internal/mcp/grant.go:364`, `AllowInactive: true`), and the engine already has a restricted mode for steps the user has not approved (`workflow.WithUnapprovedStep`, used at `internal/mcp/node_run.go:97`).
- **Proposal:** let `workflow run` / `workflow_run` do a manual test run of an inactive workflow without arming triggers, under the existing unapproved-run restrictions. Activation and its approval stay exactly as they are. Owner's call, because it sits next to the approval gate.
- **Effort:** M. **Verified in code** (the dead end); the proposal's fit with the approval design is my reading.

### 2. `node run` / `node_run` does not behave like the node inside a workflow
- **Today:** both call `Execute` with the raw config. The engine's pre-step (expression resolution, `@secret:` and `@img-` references, per-item planning, AI sub-nodes) is skipped. About 40 node types resolve their own fields; all others receive literal `{{ ... }}` text. `$node["X"]` can never resolve (`NodeOutputs` is empty). A node that passes alone can fail in the workflow, and the reverse.
- **Evidence:** `internal/cli/node/run.go:351-388` and `internal/mcp/node_run.go:104-113` (no `ResolveConfig`) versus `internal/workflow/execution_node.go:213-262`. `data/skills/monoagent-build.md:126-134` tells agents the output "is what the next node gets".
- **Proposal:** add `workflow node test <wf-id> <node-id> [--input items | --from-execution <id>]` (and an MCP twin) that runs one node through the engine's own node path, with upstream outputs taken from a past execution. This is n8n's "execute step" with pinned data. Also route plain `node run` through `ResolveConfig`.
- **Effort:** M. **Verified in code.**

### 3. No partial re-run: every fix costs a full run
- **Today:** `workflow retry` re-runs the whole workflow from the trigger. There is no start-from-node, stop-at-node or reuse of earlier node outputs. For a workflow with a slow or side-effecting early step (browser, AI, send), each one-line fix repeats everything.
- **Evidence:** `internal/cli/workflowrun/retry.go:23-30,65`; `workflow run` flags are only `--input --no-wait --timeout --dry-run` (`internal/cli/workflowrun/run.go:388-391`); no pin/from-node code found by search in `internal/`.
- **Proposal:** `workflow retry <exec> --from <node-id>` that seeds outputs of the nodes before it from the old execution, and `workflow run --until <node-id>`.
- **Effort:** L. **Verified in code** (absence).

### 4. MCP tool text and both skills point agents at steps that refuse
- **Today:** `workflow_template_instantiate` says "run it with workflow_run", but the copy is inactive. `workflow_generate` saves an inactive draft with no next step. MCP `workflow_run` on an inactive workflow returns the bare `trigger workflow: engine: workflow: workflow is not active`. `templates run` creates and activates a temporary workflow, which is refused for a process that cannot approve, yet `monoagent-workflows` presents it as the main way to run things. `monoagent-build` step 6 says "run" with no mention of activation or approval.
- **Evidence:** `internal/mcp/authoring.go:137`; `internal/mcp/generate_tool.go:33`; `internal/mcp/tools_workflow.go:240-242`; `internal/cli/workflowrun/run.go:197-199`; `internal/operator/operator.go:294-298`; `data/skills/monoagent-workflows.md:56-75`; `data/skills/monoagent-build.md:136-143`.
- **Proposal:** if finding 1 is taken, most of this disappears. Otherwise: one shared error with the exact next step ("ask the user to run `workflow activate <id>`", plus the review hash), the same text in the three tool descriptions, and a short "what you can and cannot run" section in both skills.
- **Effort:** S. **Verified in code**; which processes count as "cannot approve" is **inferred** (I did not trace `askVerdict`).

### 5. MCP has no debugging half
- **Today:** over MCP an agent can build and run, but cannot cancel a run, retry one, run or read evaluations, list or restore versions, convert an n8n export, export a workflow, or dry-run. `workflow_run` waits at most 600 s and then leaves a run the agent cannot stop.
- **Evidence:** full tool list in `internal/mcp/tools.go:140-272`, `internal/mcp/authoring.go:27-145`, `internal/mcp/monoagent_tools.go:88-120`, `internal/mcp/generate_tool.go:30`; CLI has them in `cmd/monoagentcli/workflow.go:158-187`.
- **Proposal:** add `workflow_cancel`, `workflow_retry`, `workflow_evaluate` / `workflow_evaluations`, `workflow_versions` (list, show, restore), `workflow_convert` (n8n JSON in, workflow + report out), and a `dry_run` flag on `workflow_run`.
- **Effort:** M (thin wrappers over existing engine calls). **Verified in code.**

### 6. Authoring tools do not report problems when they write
- **Today:** `workflow_save`, `workflow_node_add`, `workflow_node_update` and `workflow_connect` store whatever they get. The agent learns about a typo'd field or a bad handle only on a separate `workflow_validate` call. Also, the `workflow_validate` output schema declares only `valid` and `errors`, hiding the structured `issues[]` (node, field, code, hint) from hosts that read the schema.
- **Evidence:** `internal/mcp/authoring.go:284-340,391-443` (no validation call); `internal/mcp/tools.go:277-280`; issues exist in `internal/workflow/validator_schema.go:23-40`.
- **Proposal:** return `issues[]` for the touched node (or whole document) in every authoring result, and add `warnings` and `issues` to the output schema.
- **Effort:** S. **Verified in code.**

### 7. Reading a run is all-or-nothing
- **Today:** `workflow execution <id>` and `workflow_status` return every node's input and output items. There is no node filter, failed-only view or item limit, and `workflow executions` has no status filter. On a 30-node workflow, finding one failure costs the whole record in tokens each time.
- **Evidence:** `internal/cli/workflowrun/execution.go:59-66,148-169` (no flags); `internal/mcp/tools.go:189-196` (only `execution_id`); `internal/cli/workflowmanage/manage.go:442-445`.
- **Proposal:** `--node <id|name>`, `--failed`, `--no-items` / `--items N` on `execution` and matching arguments on `workflow_status`; `--status` on `executions`. Default MCP view: statuses and errors for all nodes, items only for the failed node and the one before it.
- **Effort:** S. **Verified in code.**

### 8. No way to test an expression
- **Today:** expressions are Go templates with custom helpers, not n8n's JavaScript (`$('Name')` is rejected). Validation checks syntax and node names, but not what an expression evaluates to. The only way to see a value is to run a node (and see finding 2).
- **Evidence:** `internal/workflow/validator_schema_expr.go:78-79,104-122`; no `expr`/`eval` workflow command exists (searched `Use:` across `cmd/` and `internal/cli/`).
- **Proposal:** `monoagentcli expr '<template>' --json '{...}' [--from-execution <id> --node <name>]` and an MCP `expression_eval`, both using `ExpressionEngine` directly. Pure and read-only.
- **Effort:** S. **Verified in code** (absence).

### 9. The library is missing from "find before you build"
- **Today:** `workflow search` and `workflow_search` look at bundled templates and saved workflows only. The monoes.me library (the main source since v0.86.0) has no MCP tool and is not mentioned in `monoagent-build`'s find step, so agents rebuild what already exists there.
- **Evidence:** `internal/cli/workflowtemplates/templates.go:74-112`; `internal/mcp/authoring.go:90-96`; no `library` match in `data/skills/monoagent-build.md` or `monoagent-workflows.md`; CLI exists at `internal/cli/librarycli/browse.go:149,224`.
- **Proposal:** add library hits (kind workflow) to `workflow search` when signed in, add `library_list` / `library_show` MCP tools, and name `library list --kind workflow --search` in the skill. Installing a workflow-kind item is already open to agents (`internal/cli/librarycli/install.go:129`).
- **Effort:** S-M. **Verified in code.**

### 10. `workflow generate` sends the whole node catalog every attempt and knows nothing about the user's setup
- **Today:** the system prompt lists every registered node type, one line each (the bundled API catalog alone has 59 packages for letters a-c), on each of up to 10 attempts. The MCP path passes no output descriptions. The generator is not told which accounts are connected, and it cannot start from a template.
- **Evidence:** `internal/ai/generate/prompt.go:54-88,213-219`; `internal/mcp/generate_tool.go:102` (`outputs` is nil); rule 6-8 at `internal/ai/generate/prompt.go:207-209` fall back to `REPLACE_ME`.
- **Proposal:** pre-select nodes by keyword from the description (core nodes always, app nodes by match), include full field lists for the selected ones only, pass connected platforms and matching template ids, and pass output descriptions on the MCP path as the CLI does.
- **Effort:** M. **Verified in code** for the prompt shape; the cost impact is **inferred** (not measured).

### 11. Small CLI/MCP mismatches that cost a turn
- `workflow node set --config` replaces the config; only MCP has `merge` (`internal/cli/workflowedit/node.go:242-245` vs `internal/mcp/authoring.go:59`). Add `--merge`.
- MCP `node_run` cannot run browser nodes and says so only after the call (`internal/mcp/node_run.go:30`); `node_list` could carry a `runnable_here` flag.
- The build skill says "Newer builds add `workflow_connect`, `workflow_save` and `node_run`" (`data/skills/monoagent-build.md:188-190`); they ship now, and `workflow_node_update`, `workflow_node_delete`, `workflow_disconnect`, `workflow_search`, `workflow_inputs`, `workflow_executions`, `workflow_generate` are not listed at all.
- **Effort:** S. **Verified in code.**

## Blocked by a deliberate limit

- Activating an agent-written workflow needs the operator's approval (`internal/workflow/publish.go:29-31`). Finding 1 asks only for an inactive test run, not for a way around this.
- `library install` of automation and API packages, `library publish`, and `--full-outputs` are operator-only (`internal/cli/librarycli/install.go:129-131`, `publish.go:48`, `internal/cli/workflowrun/run.go:279-282`).
- `node_run` never runs a program on the computer for an AI caller (`internal/mcp/node_run.go:120-122`).

## What I did not check

- n8n node parity in detail. The converter is large (`internal/n8nimport/`, about 100 files) and reports unmapped nodes as failing placeholders; I did not count which n8n nodes are still unmapped.
- How many node schemas declare outputs (this decides how useful the `unknown_upstream_field` check and finding 10's output hints are).
- Webhook and schedule trigger testing from an agent (simulating a webhook payload shape).
- The in-app chat's own workflow tools (`internal/ai/chat/tools*.go`) and the GUI editor.
- monomind's side: none of these findings belongs there as far as I saw, but I did not read the runner.
- PR #1841 and the issues under #1838 were not opened; none of the findings above concerns missions or open-ended mode. No open issue in the list matches these findings.
